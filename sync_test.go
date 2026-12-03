package nexpdf

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Unit tests of the sync client against scripted servers and a stub engine (no native library
// calls; merge rules are tested in Rust, the real engine in sync_e2e_test.go).

type stubEngine struct {
	mu        sync.Mutex
	clientID  string
	pending   []map[string]any
	clock     uint64
	applied   []map[string]any
	failApply bool
}

func (e *stubEngine) SyncSetClientId(id string) (int32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.clientID = id
	return 1, nil
}

func (e *stubEngine) SyncExportLocalJSON(since uint64) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []map[string]any{}
	for _, c := range e.pending {
		if c["version"].(map[string]any)["lamport"].(uint64) > since {
			out = append(out, c)
		}
	}
	b, err := json.Marshal(map[string]any{"format": "nexpdf-sync/2", "client": e.clientID, "clock": e.clock, "changes": out})
	return string(b), err
}

func (e *stubEngine) SyncApplyJSON(js string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.failApply {
		return "", &Error{Message: "apply failed"}
	}
	var set map[string]any
	if err := json.Unmarshal([]byte(js), &set); err != nil {
		return "", err
	}
	e.applied = append(e.applied, set)
	ids := []any{}
	conflicts := []any{}
	for _, c := range set["changes"].([]any) {
		m := c.(map[string]any)
		ids = append(ids, m["id"])
		if d, _ := m["data"].(map[string]any); d != nil && d["conflict"] == true {
			conflicts = append(conflicts, map[string]any{"id": m["id"], "winner": "remote"})
		}
	}
	b, _ := json.Marshal(map[string]any{"ok": true, "clock": 0, "applied": ids, "ignored": []any{}, "conflicts": conflicts, "errors": []any{}})
	return string(b), nil
}

func (e *stubEngine) edit(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.clock++
	e.pending = append(e.pending, map[string]any{"id": id, "type": "annotation",
		"version": map[string]any{"lamport": e.clock, "client": e.clientID}, "deleted": false, "data": map[string]any{}})
}

func (e *stubEngine) appliedIDs() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var ids []string
	for _, set := range e.applied {
		for _, c := range set["changes"].([]any) {
			ids = append(ids, c.(map[string]any)["id"].(string))
		}
	}
	return ids
}

func change(id, client string, lamport int, extra string) string {
	if extra == "" {
		extra = "{}"
	}
	return fmt.Sprintf(`{"id":%q,"type":"annotation","version":{"lamport":%d,"client":%q},"deleted":false,"data":%s}`, id, lamport, client, extra)
}

func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSSEParser(t *testing.T) {
	var got []string
	p := &SSEParser{OnEvent: func(ev, data string) { got = append(got, ev+"="+data) }}
	for _, chunk := range []string{"event: hel", "lo\r", "\ndata: {\"a\":1}\r\n\r", "\n: ping\n\n", "data: x\ndata:y\n\n", "event: e\rdata\r\r", "\n"} {
		p.Push(chunk)
	}
	want := []string{`hello={"a":1}`, "message=x\ny", "e="}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("events = %q", got)
	}
}

func TestSyncApplyRemoteSkipsEchoesAndAdvancesSeq(t *testing.T) {
	eng := &stubEngine{}
	var remotes, conflicts int
	s, err := NewSync(eng, SyncOptions{URL: "http://127.0.0.1:1/", ClientID: "me",
		OnRemote:   func(r SyncApplyReport, cs SyncChangeSet) { remotes++ },
		OnConflict: func(c []SyncConflict) { conflicts += len(c) }})
	must(t, err)
	if eng.clientID != "me" || s.ClientID() != "me" {
		t.Fatal("client id not set on the engine")
	}
	set := `{"format":"nexpdf-sync/2","clock":3,"seq":7,"changes":[` + change("a", "me", 1, "") + "," + change("b", "bob", 2, `{"conflict":true}`) + `]}`
	must(t, s.ApplyRemote([]byte(set)))
	if ids := eng.appliedIDs(); len(ids) != 1 || ids[0] != "b" {
		t.Fatalf("applied %v", ids)
	}
	if eng.applied[0]["format"] != "nexpdf-sync/2" || s.Seq() != 7 || remotes != 1 || conflicts != 1 {
		t.Fatalf("format %v seq %d remotes %d conflicts %d", eng.applied[0]["format"], s.Seq(), remotes, conflicts)
	}
	// Only echoes: nothing applied, seq still advances.
	must(t, s.ApplyRemote([]byte(`{"seq":9,"changes":[`+change("a", "me", 4, "")+`]}`)))
	if len(eng.applied) != 1 || s.Seq() != 9 || remotes != 1 {
		t.Fatalf("echo applied=%d seq=%d", len(eng.applied), s.Seq())
	}
	// A failed apply leaves seq where it was.
	eng.failApply = true
	if err := s.ApplyRemote([]byte(`{"seq":12,"changes":[` + change("c", "bob", 5, "") + `]}`)); err == nil || s.Seq() != 9 {
		t.Fatalf("failed apply: %v seq %d", err, s.Seq())
	}
	eng.failApply = false
	// A server that lost its log says hello with a lower seq: start over.
	s.HandleEvent("hello", []byte(`{"seq":3}`))
	if s.Seq() != 0 {
		t.Fatalf("seq after hello = %d", s.Seq())
	}
	s.HandleEvent("reload", []byte(`{"seq":5}`))
	if s.Seq() != 5 {
		t.Fatal("reload seq")
	}
	if err := s.ApplyRemote([]byte("not json")); err == nil {
		t.Fatal("bad json accepted")
	}
}

// sseServer scripts /api/sync/stream and records pushes and presence.
type sseServer struct {
	*httptest.Server
	mu       sync.Mutex
	streams  int
	queries  []string
	clients  []string
	pushes   []string
	presence []string
	status   int // of the stream (0 = 200)
	events   func(n int) string
	hold     bool // keep the stream open after the events
	wsHits   atomic.Int32
}

func newSSEServer(t *testing.T) *sseServer {
	s := &sseServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sync/ws":
			s.wsHits.Add(1)
			http.Error(w, "no upgrades here", http.StatusBadRequest)
		case "/api/sync/stream":
			s.mu.Lock()
			s.streams++
			n := s.streams
			s.queries = append(s.queries, r.URL.RawQuery)
			s.clients = append(s.clients, r.Header.Get("X-Client")+" "+r.Header.Get("Authorization")+" "+r.Header.Get("Accept"))
			status, hold := s.status, s.hold
			s.mu.Unlock()
			if status != 0 {
				w.WriteHeader(status)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, s.events(n))
			w.(http.Flusher).Flush()
			if hold {
				<-r.Context().Done()
			}
		case "/api/sync/push":
			b, _ := io.ReadAll(r.Body)
			s.mu.Lock()
			s.pushes = append(s.pushes, string(b))
			s.mu.Unlock()
			if strings.Contains(string(b), `"refuse"`) {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"ok":false,"error":"read-only"}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"seq":4,"clock":2,"applied":["x"],"ignored":[],"conflicts":[{"id":"x","current":{"lamport":1,"client":"bob"}}],"errors":[]}`)
		case "/api/sync/presence":
			b, _ := io.ReadAll(r.Body)
			s.mu.Lock()
			s.presence = append(s.presence, string(b))
			s.mu.Unlock()
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/api/sync/document":
			w.Header().Set("X-Sync-Seq", "42")
			_, _ = io.WriteString(w, "%PDF-1.7 fake")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func sse(event, data string) string { return "event: " + event + "\ndata: " + data + "\n\n" }

func TestSyncStreamPresenceAndFallback(t *testing.T) {
	srv := newSSEServer(t)
	srv.hold = true
	srv.events = func(int) string {
		return sse("hello", `{"seq":0,"clock":0,"client":"me","role":"editor","transport":"sse"}`) +
			sse("changes", `{"seq":3,"changes":[`+change("a", "me", 1, "")+","+change("b", "bob", 2, "")+`]}`) +
			": ping\n\n" +
			sse("presence", `{"peers":[{"client":"me","name":"Me","color":"#000000","page":0,"cursor":null,"user":""},{"client":"bob","name":"Bob","color":"#FF0000","page":1,"cursor":{"x":10,"y":20},"user":""}]}`)
	}
	eng := &stubEngine{}
	var statuses []SyncStatus
	var smu sync.Mutex
	s, err := NewSync(eng, SyncOptions{URL: srv.URL, ClientID: "me", Name: "Me", Token: "tok", Since: 2, FlushInterval: NoAutoFlush,
		OnStatus: func(st SyncStatus) { smu.Lock(); statuses = append(statuses, st); smu.Unlock() }})
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	must(t, s.Connect(ctx))
	defer s.Close()
	// auto: the upgrade is refused, so the client went on with SSE.
	if s.Transport() != SyncSSE || s.Status() != SyncOnline || srv.wsHits.Load() != 1 {
		t.Fatalf("transport %q status %q ws hits %d", s.Transport(), s.Status(), srv.wsHits.Load())
	}
	until(t, "presence", func() bool { return len(s.Peers()) == 1 })
	if p := s.Peers()[0]; p.Client != "bob" || p.Cursor == nil || p.Cursor.Y != 20 {
		t.Fatalf("peers %+v", s.Peers())
	}
	if ids := eng.appliedIDs(); len(ids) != 1 || ids[0] != "b" || s.Seq() != 3 {
		t.Fatalf("applied %v seq %d", ids, s.Seq())
	}
	srv.mu.Lock()
	q, hdr := srv.queries[0], srv.clients[0]
	srv.mu.Unlock()
	if !strings.Contains(q, "since=2") || !strings.Contains(q, "client=me") || !strings.Contains(q, "name=Me") {
		t.Fatalf("query %q", q)
	}
	if hdr != "me Bearer tok text/event-stream" {
		t.Fatalf("headers %q", hdr)
	}
	// Presence goes over POST on SSE.
	must(t, s.SetPresence(ctx, 2, &SyncCursor{X: 1, Y: 2}))
	srv.mu.Lock()
	pres := srv.presence
	srv.mu.Unlock()
	if len(pres) != 1 || !strings.Contains(pres[0], `"client":"me"`) || !strings.Contains(pres[0], `"page":2`) || !strings.Contains(pres[0], `"y":2`) {
		t.Fatalf("presence %v", pres)
	}
	pdf, err := s.DownloadDocument(ctx)
	must(t, err)
	if string(pdf) != "%PDF-1.7 fake" || s.Seq() != 42 {
		t.Fatalf("download %q seq %d", pdf, s.Seq())
	}
	s.Close()
	smu.Lock()
	defer smu.Unlock()
	if strings.Join(func() []string {
		var o []string
		for _, x := range statuses {
			o = append(o, string(x))
		}
		return o
	}(), ",") != "connecting,online,closed" {
		t.Fatalf("statuses %v", statuses)
	}
}

func TestSyncFlushOverPost(t *testing.T) {
	srv := newSSEServer(t)
	eng := &stubEngine{}
	var pushed, conflicts int
	s, err := NewSync(eng, SyncOptions{URL: srv.URL, ClientID: "me", Transport: SyncSSE,
		OnPushed: func(SyncPushResult) { pushed++ }, OnConflict: func(c []SyncConflict) { conflicts += len(c) }})
	must(t, err)
	ctx := context.Background()
	r, err := s.Flush(ctx)
	if r != nil || err != nil || len(srv.pushes) != 0 {
		t.Fatalf("empty flush: %v %v", r, err)
	}
	eng.edit("x")
	eng.edit("y")
	r, err = s.Flush(ctx)
	must(t, err)
	if r == nil || !r.OK || r.Status != 200 || r.Seq != 4 || s.PushedClock() != 2 || pushed != 1 || conflicts != 1 || r.Conflicts[0].Current.Client != "bob" {
		t.Fatalf("push result %+v clock %d", r, s.PushedClock())
	}
	if !strings.Contains(srv.pushes[0], `"id":"x"`) || !strings.Contains(srv.pushes[0], `"id":"y"`) {
		t.Fatalf("pushed %s", srv.pushes[0])
	}
	// Nothing new: no request.
	if r, err := s.Flush(ctx); r != nil || err != nil || len(srv.pushes) != 1 {
		t.Fatal("second flush pushed")
	}
	// A refused push keeps the changes pending.
	eng.edit("refuse")
	if _, err := s.Flush(ctx); err == nil || !strings.Contains(err.Error(), "403") || s.PushedClock() != 2 {
		t.Fatalf("refused push: %v clock %d", err, s.PushedClock())
	}
	if !strings.Contains(srv.pushes[1], `"refuse"`) || strings.Contains(srv.pushes[1], `"id":"x"`) {
		t.Fatalf("second push %s", srv.pushes[1])
	}
}

func TestSyncReconnectAndFatal(t *testing.T) {
	srv := newSSEServer(t)
	srv.events = func(n int) string {
		return sse("hello", `{"seq":0}`) + sse("changes", fmt.Sprintf(`{"seq":%d,"changes":[]}`, n*10))
	}
	s, err := NewSync(&stubEngine{}, SyncOptions{URL: srv.URL, ClientID: "me", Transport: SyncSSE, ReconnectDelay: 20 * time.Millisecond, FlushInterval: NoAutoFlush})
	must(t, err)
	must(t, s.Connect(context.Background()))
	// The stream ends after each batch: the client comes back with the last seq.
	until(t, "three streams", func() bool { srv.mu.Lock(); defer srv.mu.Unlock(); return srv.streams >= 3 })
	s.Close()
	srv.mu.Lock()
	if !strings.Contains(srv.queries[1], "since=10") || !strings.Contains(srv.queries[2], "since=20") {
		t.Fatalf("queries %v", srv.queries)
	}
	srv.mu.Unlock()

	// 403: Connect fails, the client closes and never retries.
	fatal := newSSEServer(t)
	fatal.status = http.StatusForbidden
	var errs atomic.Int32
	s2, err := NewSync(&stubEngine{}, SyncOptions{URL: fatal.URL, Transport: SyncSSE, ReconnectDelay: 10 * time.Millisecond,
		OnError: func(error) { errs.Add(1) }})
	must(t, err)
	err = s2.Connect(context.Background())
	var he *SyncHTTPError
	if !errors.As(err, &he) || he.Status != 403 || !he.Fatal() {
		t.Fatalf("connect: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	fatal.mu.Lock()
	n := fatal.streams
	fatal.mu.Unlock()
	if n != 1 || s2.Status() != SyncClosed || errs.Load() != 1 {
		t.Fatalf("streams %d status %s errors %d", n, s2.Status(), errs.Load())
	}
	if len(s2.ClientID()) != 36 {
		t.Fatalf("random client id %q", s2.ClientID())
	}
}

// ---- a scripted WebSocket server (server frames unmasked, client frames masked)

func wsWrite(w io.Writer, opcode byte, payload []byte) error {
	f := []byte{0x80 | opcode}
	switch n := len(payload); {
	case n < 126:
		f = append(f, byte(n))
	case n <= 0xFFFF:
		f = append(f, 126, byte(n>>8), byte(n))
	default:
		f = append(f, 127)
		f = binary.BigEndian.AppendUint64(f, uint64(n))
	}
	_, err := w.Write(append(f, payload...))
	return err
}

func wsRead(r *bufio.Reader) (byte, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	if h[1]&0x80 == 0 {
		return 0, nil, errors.New("client frame not masked")
	}
	n := uint64(h[1] & 0x7F)
	if n == 126 {
		var e [2]byte
		_, _ = io.ReadFull(r, e[:])
		n = uint64(binary.BigEndian.Uint16(e[:]))
	} else if n == 127 {
		var e [8]byte
		_, _ = io.ReadFull(r, e[:])
		n = binary.BigEndian.Uint64(e[:])
	}
	var mask [4]byte
	if _, err := io.ReadFull(r, mask[:]); err != nil {
		return 0, nil, err
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(r, p); err != nil {
		return 0, nil, err
	}
	for i := range p {
		p[i] ^= mask[i&3]
	}
	return h[0] & 0x0F, p, nil
}

func TestSyncWebSocket(t *testing.T) {
	var mu sync.Mutex
	var handshake http.Header
	var query string
	var received []string
	pong := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sync/ws" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		handshake, query = r.Header.Clone(), r.URL.RawQuery
		mu.Unlock()
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\nSec-WebSocket-Protocol: nexpdf-sync\r\n\r\n", wsAccept(r.Header.Get("Sec-WebSocket-Key")))
		_ = rw.Flush()
		send := func(s string) { _ = wsWrite(conn, 0x1, []byte(s)) }
		send(`{"event":"hello","data":{"seq":0,"transport":"websocket"}}`)
		_ = wsWrite(conn, 0x9, []byte("pi"))
		// A fragmented changes message (text + continuation).
		msg := `{"event":"changes","data":{"seq":5,"changes":[` + change("w", "bob", 1, "") + `]}}`
		_, _ = conn.Write(append([]byte{0x01, byte(10)}, msg[:10]...))
		_ = wsWrite(conn, 0x0, []byte(msg[10:]))
		for {
			op, p, err := wsRead(rw.Reader)
			if err != nil {
				return
			}
			switch op {
			case 0xA:
				pong <- string(p)
			case 0x8:
				_ = wsWrite(conn, 0x8, p)
				return
			case 0x1:
				mu.Lock()
				received = append(received, string(p))
				mu.Unlock()
				var m struct {
					Type string `json:"type"`
					ID   int64  `json:"id"`
				}
				_ = json.Unmarshal(p, &m)
				if m.Type == "push" {
					// A changes batch first (applied while the push waits), then the answer.
					send(`{"event":"changes","data":{"seq":6,"changes":[` + change("v", "carol", 2, "") + `]}}`)
					send(fmt.Sprintf(`{"event":"pushed","data":{"id":%d,"ok":true,"status":200,"seq":7,"applied":["mine"],"ignored":[],"conflicts":[],"errors":[]}}`, m.ID))
				}
			}
		}
	}))
	defer srv.Close()
	eng := &stubEngine{}
	s, err := NewSync(eng, SyncOptions{URL: srv.URL + "/", ClientID: "me", Token: "tok", Color: "#00FF00", FlushInterval: NoAutoFlush})
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	must(t, s.Connect(ctx))
	defer s.Close()
	if s.Transport() != SyncWebSocket {
		t.Fatalf("transport %q", s.Transport())
	}
	mu.Lock()
	if p := handshake.Get("Sec-WebSocket-Protocol"); p != "nexpdf-sync, bearer.tok" {
		t.Fatalf("protocols %q", p)
	}
	if handshake.Get("X-Client") != "me" || handshake.Get("Authorization") != "Bearer tok" || !strings.Contains(query, "color=%2300FF00") {
		t.Fatalf("handshake %v %q", handshake, query)
	}
	mu.Unlock()
	select {
	case p := <-pong:
		if p != "pi" {
			t.Fatalf("pong %q", p)
		}
	case <-ctx.Done():
		t.Fatal("no pong")
	}
	until(t, "fragmented changes", func() bool { return s.Seq() == 5 })
	eng.edit("mine")
	r, err := s.Flush(ctx)
	must(t, err)
	if r == nil || !r.OK || r.Seq != 7 || s.PushedClock() != 1 {
		t.Fatalf("socket push %+v", r)
	}
	if ids := eng.appliedIDs(); strings.Join(ids, ",") != "w,v" {
		t.Fatalf("applied %v", ids)
	}
	must(t, s.SetPresence(ctx, 1, nil))
	until(t, "presence over the socket", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(received) == 2
	})
	mu.Lock()
	if !strings.HasPrefix(received[0], `{"type":"push","id":1,"changes":{`) || !strings.Contains(received[1], `"type":"presence"`) || !strings.Contains(received[1], `"cursor":null`) {
		t.Fatalf("received %v", received)
	}
	mu.Unlock()
}

func TestSyncWebSocketForcedRefused(t *testing.T) {
	srv := newSSEServer(t)
	srv.events = func(int) string { return sse("hello", `{}`) }
	s, err := NewSync(&stubEngine{}, SyncOptions{URL: srv.URL, Transport: SyncWebSocket, ReconnectDelay: 10 * time.Millisecond})
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	// Forced WebSocket never falls back to SSE; a 400 upgrade is retried.
	if err := s.Connect(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("connect: %v", err)
	}
	s.Close()
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.streams != 0 || srv.wsHits.Load() < 2 {
		t.Fatalf("streams %d ws hits %d", srv.streams, srv.wsHits.Load())
	}
	if _, err := NewSync(&stubEngine{}, SyncOptions{URL: srv.URL, Transport: "carrier-pigeon"}); err == nil {
		t.Fatal("bad transport accepted")
	}
}

// BIND-05: a push that never answers times out, leaves the changes pending and does not hold the
// next flush; a silent stream is dropped and re-opened.
func TestSyncPushTimesOutAndStreamIdleReconnects(t *testing.T) {
	var hang atomic.Bool
	hang.Store(true)
	var streams atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sync/stream":
			streams.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, sse("hello", `{"seq":0}`))
			w.(http.Flusher).Flush()
			<-r.Context().Done() // says hello, then nothing: not even a ping
		case "/api/sync/push":
			_, _ = io.Copy(io.Discard, r.Body)
			if hang.Load() {
				<-r.Context().Done()
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"seq":1,"applied":[],"ignored":[],"conflicts":[],"errors":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	// Handlers parked on a request context only notice a dropped client once they read: cut the
	// connections first so that Close does not wait for them.
	defer func() { srv.CloseClientConnections(); srv.Close() }()
	eng := &stubEngine{}
	var errs atomic.Int32
	s, err := NewSync(eng, SyncOptions{URL: srv.URL, ClientID: "me", Transport: SyncSSE, FlushInterval: NoAutoFlush,
		ReconnectDelay: 10 * time.Millisecond, RequestTimeout: 150 * time.Millisecond, StreamIdleTimeout: 150 * time.Millisecond,
		OnError: func(error) { errs.Add(1) }})
	must(t, err)
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must(t, s.Connect(ctx))
	until(t, "a second stream after the silence", func() bool { return streams.Load() >= 2 })
	if errs.Load() == 0 {
		t.Fatal("the idle stream raised no error")
	}

	eng.edit("a")
	started := time.Now()
	_, err = s.Flush(ctx)
	if err == nil || !strings.Contains(err.Error(), "no answer within") || time.Since(started) > 3*time.Second {
		t.Fatalf("hung push: %v after %v", err, time.Since(started))
	}
	if s.PushedClock() != 0 {
		t.Fatal("a push without an answer must stay pending")
	}
	hang.Store(false)
	r, err := s.Flush(ctx) // the gate was released
	if err != nil || r == nil || s.PushedClock() != 1 {
		t.Fatalf("flush after the timeout: %v %v", r, err)
	}
}

// A Flush waiting behind a running push gives up with its own context.
func TestSyncFlushWaitHonoursContext(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		_, _ = io.WriteString(w, `{"ok":true,"seq":1,"applied":[],"ignored":[],"conflicts":[],"errors":[]}`)
	}))
	defer srv.Close()
	defer close(release)
	eng := &stubEngine{}
	s, err := NewSync(eng, SyncOptions{URL: srv.URL, ClientID: "me", Transport: SyncSSE, FlushInterval: NoAutoFlush, RequestTimeout: 5 * time.Second})
	must(t, err)
	eng.edit("a")
	go func() { _, _ = s.Flush(context.Background()) }()
	time.Sleep(100 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := s.Flush(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting flush: %v", err)
	}
}
