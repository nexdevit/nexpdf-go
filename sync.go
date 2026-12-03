package nexpdf

// Real-time collaboration with a NexPDF WebViewer server (/api/sync/*): every annotation, comment,
// form value, bookmark and page change made in a document is pushed to the server, and changes from
// other people are applied as they happen. The protocol is in crates/nexpdf-annot/SYNC.md; this
// client does what the other SDK clients do (sdks/web/src/sync.ts is the reference).
//
//	pdf, _ := nexpdf.NewSync(probe, opts).DownloadDocument(ctx) // or any copy of the server's file
//	doc, _ := nexpdf.OpenBytes(pdf)
//	s, err := nexpdf.NewSync(doc, nexpdf.SyncOptions{URL: base, Name: "Ana", Token: token, Since: seq})
//	err = s.Connect(ctx)                       // returns once the server said hello
//	s.WithEngine(func() { doc.AddBlankPage() }) // edit while no remote change is being applied
//	res, err := s.Flush(ctx)                   // or let the timer push every second
//
// It talks WebSocket (/api/sync/ws, a small built-in RFC 6455 client, ws:// and wss://) and falls
// back to Server-Sent Events plus POST when the socket never reaches hello (a proxy that does not
// pass upgrades, a refused token). Transport "sse" or "websocket" forces one.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SyncEngine is what the sync client needs from a document; *Document implements it. Tests and
// custom engines may pass anything with the same methods.
type SyncEngine interface {
	SyncSetClientId(clientID string) (int32, error)
	SyncExportLocalJSON(sinceVersion uint64) (string, error)
	SyncApplyJSON(changesJSON string) (string, error)
}

// SyncTransport selects how the client talks to the server.
type SyncTransport string

const (
	// SyncAuto (the default, also ""): WebSocket, else SSE + POST for the rest of the session.
	SyncAuto SyncTransport = "auto"
	// SyncWebSocket uses only the WebSocket.
	SyncWebSocket SyncTransport = "websocket"
	// SyncSSE uses only Server-Sent Events plus POST.
	SyncSSE SyncTransport = "sse"
)

// SyncStatus is the connection state.
type SyncStatus string

const (
	SyncConnecting SyncStatus = "connecting"
	SyncOnline     SyncStatus = "online"
	SyncOffline    SyncStatus = "offline"
	SyncClosed     SyncStatus = "closed"
)

// NoAutoFlush as SyncOptions.FlushInterval pushes only on Flush.
const NoAutoFlush time.Duration = -1

// SyncOptions configures a Sync client. Only URL is required.
type SyncOptions struct {
	// URL is the server base URL: http://host (local mode) or https://host/s/<session id>.
	URL string
	// ClientID is the stable id of this device ([A-Za-z0-9-_.:@], at most 64); random when empty.
	ClientID string
	// Name is shown to the others (the server uses the token's name when it has one).
	Name string
	// Color is #RRGGBB for this person's cursor.
	Color string
	// Token is a session token, sent as Authorization: Bearer (and the bearer.<token> subprotocol).
	Token string
	// Since is the sequence to catch up from (a previous Seq); 0 = everything.
	Since int64
	// FlushInterval is how often local edits are looked for and pushed: 0 = 1 s, NoAutoFlush =
	// only on Flush.
	FlushInterval time.Duration
	// ReconnectDelay is the first reconnect delay (doubles up to 30 s); 0 = 1 s.
	ReconnectDelay time.Duration
	// Transport: SyncAuto (default), SyncWebSocket or SyncSSE.
	Transport SyncTransport
	// RequestTimeout bounds a push, a presence update and a document download (the headers and the
	// body; a push over the socket: until its reply). 0 = 120 s, negative = no limit. A socket that
	// does not answer a push in time is dropped and re-opened.
	RequestTimeout time.Duration
	// StreamIdleTimeout is how long the SSE stream or the socket may stay silent (the server pings
	// every 15 s) before it is taken for dead and re-opened with backoff. 0 = 45 s, negative = never.
	StreamIdleTimeout time.Duration
	// HTTPClient makes the SSE, POST and download requests (default: a client with no overall
	// timeout, because the stream is long-lived; every request is bounded by RequestTimeout and the
	// stream by StreamIdleTimeout through its context).
	HTTPClient *http.Client
	// TLSConfig is used for wss:// (default: host name checked against the system roots).
	TLSConfig *tls.Config

	// Callbacks, called from the client's goroutines (never while the engine lock is held).
	OnRemote   func(report SyncApplyReport, changes SyncChangeSet)
	OnPushed   func(result SyncPushResult)
	OnConflict func(conflicts []SyncConflict)
	OnPresence func(peers []SyncPeer)
	OnStatus   func(status SyncStatus)
	// OnReload: the server's document was replaced; download it again and Attach it.
	OnReload func(seq int64)
	OnError  func(err error)
}

// SyncVersion is a record version.
type SyncVersion struct {
	Lamport uint64 `json:"lamport"`
	Client  string `json:"client"`
}

// SyncChange is one record of a change set (Data, Props and Del as the server sent them).
type SyncChange struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Version SyncVersion     `json:"version"`
	Deleted bool            `json:"deleted"`
	Hash    string          `json:"hash,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
	Props   json.RawMessage `json:"props,omitempty"`
	Del     json.RawMessage `json:"del,omitempty"`
}

// SyncChangeSet is a batch of changes.
type SyncChangeSet struct {
	Format  string       `json:"format,omitempty"`
	Client  string       `json:"client,omitempty"`
	Clock   uint64       `json:"clock,omitempty"`
	Seq     *int64       `json:"seq,omitempty"`
	Reset   bool         `json:"reset,omitempty"`
	Changes []SyncChange `json:"changes"`
}

// SyncConflict is an engine conflict (ID, Winner, Local, Remote, Props) or a server one (ID,
// Current).
type SyncConflict struct {
	ID      string       `json:"id"`
	Winner  string       `json:"winner,omitempty"`
	Local   *SyncVersion `json:"local,omitempty"`
	Remote  *SyncVersion `json:"remote,omitempty"`
	Current *SyncVersion `json:"current,omitempty"`
	Props   []string     `json:"props,omitempty"`
}

// SyncItemError is a record that could not be written.
type SyncItemError struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

// SyncApplyReport is what the engine says about an applied batch.
type SyncApplyReport struct {
	OK        bool            `json:"ok"`
	Clock     uint64          `json:"clock"`
	Applied   []string        `json:"applied"`
	Ignored   []string        `json:"ignored"`
	Conflicts []SyncConflict  `json:"conflicts"`
	Errors    []SyncItemError `json:"errors"`
}

// SyncPushResult is the server's answer to a push.
type SyncPushResult struct {
	OK bool `json:"ok"`
	// Status is the HTTP status of the push (also set on WebSocket replies).
	Status    int             `json:"status"`
	Seq       int64           `json:"seq"`
	Clock     uint64          `json:"clock"`
	Applied   []string        `json:"applied"`
	Ignored   []string        `json:"ignored"`
	Conflicts []SyncConflict  `json:"conflicts"`
	Errors    []SyncItemError `json:"errors"`
	Error     string          `json:"error,omitempty"`
}

// SyncCursor is a position in PDF points.
type SyncCursor struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// SyncPeer is another person in the document.
type SyncPeer struct {
	Client string      `json:"client"`
	Name   string      `json:"name"`
	Color  string      `json:"color"`
	Page   int         `json:"page"`
	Cursor *SyncCursor `json:"cursor"`
	User   string      `json:"user"`
}

// SyncHTTPError is a refused request; 401, 402, 403 and 404 are fatal (no reconnect).
type SyncHTTPError struct {
	What   string
	Status int
}

func (e *SyncHTTPError) Error() string {
	return fmt.Sprintf("nexpdf sync %s: HTTP %d", e.What, e.Status)
}

// Fatal reports whether retrying cannot help (bad token, read-only, unlicensed, no such session).
func (e *SyncHTTPError) Fatal() bool {
	return e.Status == 401 || e.Status == 402 || e.Status == 403 || e.Status == 404
}

func isFatal(err error) bool {
	var h *SyncHTTPError
	return errors.As(err, &h) && h.Fatal()
}

// Sync keeps one engine document in sync with a NexPDF server. Its methods are safe for concurrent
// use. Engine calls (the client's and those made inside WithEngine) never interleave.
type Sync struct {
	opts     SyncOptions
	base     string
	clientID string
	http     *http.Client

	engineMu sync.Mutex // serializes every engine call
	engine   SyncEngine
	flushSem chan struct{} // holds a token while a push runs: one at a time, and a waiter can give up

	mu           sync.Mutex
	seq          int64
	pushedClock  uint64
	peers        []SyncPeer
	status       SyncStatus
	transport    SyncTransport // of the current connection, "" when none
	socket       *wsConn
	socketFailed bool
	running      bool
	closed       bool
	stopped      bool // Close was called (no more engine calls)
	cancel       context.CancelFunc
	waiters      []chan error
	requests     map[int64]chan json.RawMessage
	nextRequest  int64
	page         int
	cursor       *SyncCursor
}

// NewSync makes a client for engine (a *Document, usually) and sets the engine's client id.
func NewSync(engine SyncEngine, opts SyncOptions) (*Sync, error) {
	if opts.URL == "" {
		return nil, errors.New("nexpdf sync: URL is required")
	}
	s := &Sync{flushSem: make(chan struct{}, 1), opts: opts, base: strings.TrimRight(opts.URL, "/"), clientID: opts.ClientID, seq: opts.Since,
		status: SyncClosed, requests: map[int64]chan json.RawMessage{}, nextRequest: 1, closed: true}
	if s.clientID == "" {
		s.clientID = randomUUID()
	}
	s.http = opts.HTTPClient
	if s.http == nil {
		s.http = &http.Client{}
	}
	if s.opts.ReconnectDelay <= 0 {
		s.opts.ReconnectDelay = time.Second
	}
	if s.opts.RequestTimeout == 0 {
		s.opts.RequestTimeout = 120 * time.Second
	}
	if s.opts.StreamIdleTimeout == 0 {
		s.opts.StreamIdleTimeout = 45 * time.Second
	}
	if s.opts.FlushInterval == 0 {
		s.opts.FlushInterval = time.Second
	}
	if s.opts.Transport == "" {
		s.opts.Transport = SyncAuto
	}
	switch s.opts.Transport {
	case SyncAuto, SyncWebSocket, SyncSSE:
	default:
		return nil, fmt.Errorf("nexpdf sync: unknown transport %q", s.opts.Transport)
	}
	if err := s.Attach(engine); err != nil {
		return nil, err
	}
	return s, nil
}

func randomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// ClientID is the id this copy's changes carry.
func (s *Sync) ClientID() string { return s.clientID }

// Seq is the last server sequence seen (pass it as Since to resume).
func (s *Sync) Seq() int64 { s.mu.Lock(); defer s.mu.Unlock(); return s.seq }

// PushedClock is the Lamport clock of the last successful push (local changes after it are pending).
func (s *Sync) PushedClock() uint64 { s.mu.Lock(); defer s.mu.Unlock(); return s.pushedClock }

// Status is the connection state.
func (s *Sync) Status() SyncStatus { s.mu.Lock(); defer s.mu.Unlock(); return s.status }

// Transport is the transport of the current connection (SyncWebSocket or SyncSSE), "" when offline.
func (s *Sync) Transport() SyncTransport { s.mu.Lock(); defer s.mu.Unlock(); return s.transport }

// Peers are the other people in the document (this client left out).
func (s *Sync) Peers() []SyncPeer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]SyncPeer(nil), s.peers...)
}

// WithEngine runs fn holding the engine lock: edit the document there so that no remote change is
// applied at the same time. fn must not call other methods of s.
func (s *Sync) WithEngine(fn func()) {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	fn()
}

// Attach switches to another engine document (e.g. reopened after a reload) and sets its client id.
func (s *Sync) Attach(engine SyncEngine) error {
	if engine == nil {
		return errors.New("nexpdf sync: nil engine")
	}
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	if _, err := engine.SyncSetClientId(s.clientID); err != nil {
		return err
	}
	s.engine = engine
	s.mu.Lock()
	s.pushedClock = 0
	s.mu.Unlock()
	return nil
}

func (s *Sync) emitError(err error) {
	if err != nil && s.opts.OnError != nil {
		s.call(func() { s.opts.OnError(err) }, true)
	}
}

// call runs a user callback; a panic is reported through OnError.
func (s *Sync) call(fn func(), isError bool) {
	defer func() {
		if r := recover(); r != nil && !isError {
			s.emitError(fmt.Errorf("nexpdf sync: callback panicked: %v", r))
		}
	}()
	fn()
}

func (s *Sync) setStatus(st SyncStatus) {
	s.mu.Lock()
	changed := s.status != st
	s.status = st
	s.mu.Unlock()
	if changed && s.opts.OnStatus != nil {
		s.call(func() { s.opts.OnStatus(st) }, false)
	}
}

// Connect opens the change stream and returns once the server said hello. The client reconnects by
// itself (1 s doubling up to 30 s) until Close, except after 401, 402, 403 or 404, which Connect
// returns (and the client closes). If ctx ends first, Connect returns ctx.Err() and the client keeps
// trying in the background.
func (s *Sync) Connect(ctx context.Context) error {
	ready := make(chan error, 1)
	s.mu.Lock()
	if s.status == SyncOnline {
		s.mu.Unlock()
		return nil
	}
	s.waiters = append(s.waiters, ready)
	start := !s.running
	var loopCtx context.Context
	if start {
		s.running, s.closed, s.stopped = true, false, false
		loopCtx, s.cancel = context.WithCancel(context.Background())
	}
	s.mu.Unlock()
	if start {
		go s.loop(loopCtx)
		if s.opts.FlushInterval > 0 {
			go s.flushLoop(loopCtx)
		}
	}
	select {
	case err := <-ready:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Sync) settle(err error) {
	s.mu.Lock()
	w := s.waiters
	s.waiters = nil
	s.mu.Unlock()
	for _, c := range w {
		c <- err
	}
}

func (s *Sync) isStopped() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.stopped }

// requestContext bounds one request by RequestTimeout.
func (s *Sync) requestContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if s.opts.RequestTimeout < 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, s.opts.RequestTimeout)
}

// timeoutError turns the end of a request context into "no answer within ..." when it was the timeout
// (and not the caller's own cancellation) that ended it.
func (s *Sync) timeoutError(parent, rc context.Context, what string, err error) error {
	if parent.Err() == nil && errors.Is(rc.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("nexpdf sync %s: no answer within %v", what, s.opts.RequestTimeout)
	}
	return err
}

// idleFor is the idle limit as a duration, or 0 for none.
func (s *Sync) idleFor() time.Duration {
	if s.opts.StreamIdleTimeout < 0 {
		return 0
	}
	return s.opts.StreamIdleTimeout
}

func (s *Sync) flushLoop(ctx context.Context) {
	t := time.NewTicker(s.opts.FlushInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if s.Status() == SyncOnline {
				// A tick that finds the previous push still running is dropped (the next one sends what
				// was made meanwhile): a slow server cannot pile flushes up.
				if _, err := s.flush(ctx, false); err != nil && ctx.Err() == nil && err != errFlushBusy {
					s.emitError(err)
				}
			}
		}
	}
}

func (s *Sync) loop(ctx context.Context) {
	delay := s.opts.ReconnectDelay
	for ctx.Err() == nil {
		s.setStatus(SyncConnecting)
		s.mu.Lock()
		useSocket := s.opts.Transport == SyncWebSocket || (s.opts.Transport == SyncAuto && !s.socketFailed)
		s.mu.Unlock()
		var hello bool
		var err error
		if useSocket {
			hello, err = s.runSocket(ctx)
			if !hello && s.opts.Transport == SyncAuto && ctx.Err() == nil {
				// Upgrades blocked, or the server refused (the SSE request will say why).
				s.mu.Lock()
				s.socketFailed = true
				s.mu.Unlock()
				hello, err = s.runStream(ctx)
			}
		} else {
			hello, err = s.runStream(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		if hello {
			delay = s.opts.ReconnectDelay
		}
		if err != nil {
			s.emitError(err)
			if isFatal(err) {
				s.settle(err)
				s.Close()
				return
			}
		}
		s.setStatus(SyncOffline)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 30*time.Second)
	}
}

func (s *Sync) query() string {
	s.mu.Lock()
	q := url.Values{"since": {strconv.FormatInt(s.seq, 10)}, "client": {s.clientID}}
	s.mu.Unlock()
	if s.opts.Name != "" {
		q.Set("name", s.opts.Name)
	}
	if s.opts.Color != "" {
		q.Set("color", s.opts.Color)
	}
	return q.Encode()
}

func (s *Sync) headers(h http.Header) {
	h.Set("X-Client", s.clientID)
	if s.opts.Token != "" {
		h.Set("Authorization", "Bearer "+s.opts.Token)
	}
}

func (s *Sync) online(t SyncTransport) {
	s.mu.Lock()
	s.transport = t
	s.mu.Unlock()
	s.setStatus(SyncOnline)
	s.settle(nil)
}

// runSocket runs one WebSocket connection; it reports whether hello was reached.
func (s *Sync) runSocket(ctx context.Context) (bool, error) {
	u := s.base + "/api/sync/ws?" + s.query()
	if strings.HasPrefix(strings.ToLower(u), "https") {
		u = "wss" + u[5:]
	} else if strings.HasPrefix(strings.ToLower(u), "http") {
		u = "ws" + u[4:]
	}
	protocols := []string{"nexpdf-sync"}
	if s.opts.Token != "" {
		protocols = append(protocols, "bearer."+s.opts.Token)
	}
	h := http.Header{}
	s.headers(h)
	ws, err := dialWebSocket(ctx, u, protocols, h, s.opts.TLSConfig)
	if err != nil {
		return false, err
	}
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	s.mu.Lock()
	s.socket = ws
	s.mu.Unlock()
	defer func() {
		ws.Close()
		s.mu.Lock()
		if s.socket == ws {
			s.socket = nil
		}
		s.transport = ""
		for id, c := range s.requests {
			close(c)
			delete(s.requests, id)
		}
		s.mu.Unlock()
	}()
	hello := false
	for {
		msg, err := ws.ReadMessage(s.idleFor())
		if err != nil {
			if ctx.Err() != nil {
				return hello, nil
			}
			return hello, fmt.Errorf("nexpdf sync socket: %w", err)
		}
		var v struct {
			Event string          `json:"event"`
			Data  json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(msg, &v); err != nil {
			s.emitError(fmt.Errorf("nexpdf sync socket: %w", err))
			continue
		}
		if v.Event == "pushed" {
			var r struct {
				ID int64 `json:"id"`
			}
			_ = json.Unmarshal(v.Data, &r)
			s.mu.Lock()
			c := s.requests[r.ID]
			delete(s.requests, r.ID)
			s.mu.Unlock()
			if c != nil {
				c <- v.Data
			}
			continue
		}
		if v.Event == "hello" && !hello {
			hello = true
			s.HandleEvent(v.Event, v.Data)
			s.online(SyncWebSocket)
			continue
		}
		if v.Event != "" {
			s.HandleEvent(v.Event, v.Data)
		}
	}
}

// runStream runs one SSE connection; it reports whether hello was reached.
func (s *Sync) runStream(parent context.Context) (bool, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/api/sync/stream?"+s.query(), nil)
	if err != nil {
		return false, err
	}
	s.headers(req.Header)
	req.Header.Set("Accept", "text/event-stream")
	// The server sends a ping comment every 15 s: a silent stream is a dead one. The watchdog runs from
	// before the request, so a server that accepts the connection and never answers is left too.
	idle := s.idleFor()
	var watchdog *time.Timer
	var idled atomic.Bool
	if idle > 0 {
		watchdog = time.AfterFunc(idle, func() {
			idled.Store(true)
			cancel()
		})
		defer watchdog.Stop()
	}
	idleErr := func() error { return fmt.Errorf("nexpdf sync stream: nothing received for %v", idle) }
	res, err := s.http.Do(req)
	if err != nil {
		if idled.Load() && parent.Err() == nil {
			return false, idleErr()
		}
		return false, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return false, &SyncHTTPError{What: "stream", Status: res.StatusCode}
	}
	hello := false
	parser := &SSEParser{OnEvent: func(event, data string) {
		s.HandleEvent(event, []byte(data))
		if event == "hello" && !hello {
			hello = true
			s.online(SyncSSE)
		}
	}}
	buf := make([]byte, 32*1024)
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			if watchdog != nil {
				watchdog.Reset(idle)
			}
			parser.Push(string(buf[:n]))
		}
		if err != nil {
			s.mu.Lock()
			s.transport = ""
			s.mu.Unlock()
			if idled.Load() && parent.Err() == nil {
				return hello, idleErr()
			}
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				return hello, nil
			}
			return hello, fmt.Errorf("nexpdf sync stream: %w", err)
		}
	}
}

// HandleEvent handles one server event, its data as JSON (exposed for custom transports and tests).
func (s *Sync) HandleEvent(event string, data []byte) {
	switch event {
	case "error":
		var v struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &v)
		if v.Error == "" {
			v.Error = "error"
		}
		s.emitError(errors.New("nexpdf sync server: " + v.Error))
	case "changes":
		if err := s.ApplyRemote(data); err != nil {
			s.emitError(err)
		}
	case "presence":
		var v struct {
			Peers []SyncPeer `json:"peers"`
		}
		if err := json.Unmarshal(data, &v); err != nil {
			s.emitError(fmt.Errorf("nexpdf sync presence: %w", err))
			return
		}
		peers := make([]SyncPeer, 0, len(v.Peers))
		for _, p := range v.Peers {
			if p.Client != s.clientID {
				peers = append(peers, p)
			}
		}
		s.mu.Lock()
		s.peers = peers
		s.mu.Unlock()
		if s.opts.OnPresence != nil {
			s.call(func() { s.opts.OnPresence(append([]SyncPeer(nil), peers...)) }, false)
		}
	case "reload":
		var v struct {
			Seq int64 `json:"seq"`
		}
		_ = json.Unmarshal(data, &v)
		s.mu.Lock()
		s.seq = max(s.seq, v.Seq)
		seq := s.seq
		s.mu.Unlock()
		if s.opts.OnReload != nil {
			s.call(func() { s.opts.OnReload(seq) }, false)
		}
	case "hello":
		var v struct {
			Seq *int64 `json:"seq"`
		}
		_ = json.Unmarshal(data, &v)
		s.mu.Lock()
		if v.Seq != nil && *v.Seq < s.seq {
			// The server lost changes we saw (restored without its log): take everything again.
			s.seq = 0
		}
		s.mu.Unlock()
	}
}

// ApplyRemote applies a change set from the server (skipping this client's own echoes) and then
// advances Seq; Seq stays where it was when the engine fails.
func (s *Sync) ApplyRemote(setJSON []byte) error {
	var set map[string]json.RawMessage
	if err := json.Unmarshal(setJSON, &set); err != nil {
		return fmt.Errorf("nexpdf sync changes: %w", err)
	}
	var raw []json.RawMessage
	if c, ok := set["changes"]; ok && string(c) != "null" {
		if err := json.Unmarshal(c, &raw); err != nil {
			return fmt.Errorf("nexpdf sync changes: %w", err)
		}
	}
	var seq *int64
	if v, ok := set["seq"]; ok {
		var n float64
		if json.Unmarshal(v, &n) == nil {
			i := int64(n)
			seq = &i
		}
	}
	keep := make([]json.RawMessage, 0, len(raw))
	parsed := make([]SyncChange, 0, len(raw))
	for _, c := range raw {
		var ch SyncChange
		if err := json.Unmarshal(c, &ch); err != nil {
			return fmt.Errorf("nexpdf sync changes: %w", err)
		}
		if ch.Version.Client != s.clientID {
			keep = append(keep, c)
			parsed = append(parsed, ch)
		}
	}
	var report SyncApplyReport
	if len(keep) > 0 {
		set["changes"], _ = json.Marshal(keep)
		body, _ := json.Marshal(set)
		s.engineMu.Lock()
		if s.isStopped() {
			s.engineMu.Unlock()
			return nil
		}
		out, err := s.engine.SyncApplyJSON(string(body))
		s.engineMu.Unlock()
		if err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			return fmt.Errorf("nexpdf sync apply report: %w", err)
		}
	}
	if seq != nil {
		s.mu.Lock()
		s.seq = max(s.seq, *seq)
		s.mu.Unlock()
	}
	if len(keep) > 0 {
		if len(report.Conflicts) > 0 && s.opts.OnConflict != nil {
			s.call(func() { s.opts.OnConflict(report.Conflicts) }, false)
		}
		if s.opts.OnRemote != nil {
			cs := SyncChangeSet{Changes: parsed, Seq: seq}
			_ = json.Unmarshal(setJSON, &struct {
				Format *string `json:"format"`
				Client *string `json:"client"`
				Clock  *uint64 `json:"clock"`
				Reset  *bool   `json:"reset"`
			}{&cs.Format, &cs.Client, &cs.Clock, &cs.Reset})
			s.call(func() { s.opts.OnRemote(report, cs) }, false)
		}
	}
	return nil
}

// Flush pushes the local changes made since the last push, over the socket when it is open, else
// POST /api/sync/push. It returns nil, nil when there was nothing to push.
func (s *Sync) Flush(ctx context.Context) (*SyncPushResult, error) {
	return s.flush(ctx, true)
}

// errFlushBusy is flush(wait=false) finding a push already running.
var errFlushBusy = errors.New("nexpdf sync: a push is already running")

func (s *Sync) flush(parent context.Context, wait bool) (*SyncPushResult, error) {
	if wait {
		select {
		case s.flushSem <- struct{}{}:
		case <-parent.Done():
			return nil, parent.Err()
		}
	} else {
		select {
		case s.flushSem <- struct{}{}:
		default:
			return nil, errFlushBusy
		}
	}
	defer func() { <-s.flushSem }()
	ctx, cancelRequest := s.requestContext(parent)
	defer cancelRequest()
	s.mu.Lock()
	since := s.pushedClock
	s.mu.Unlock()
	s.engineMu.Lock()
	out, err := s.engine.SyncExportLocalJSON(since)
	s.engineMu.Unlock()
	if err != nil {
		return nil, err
	}
	var set struct {
		Clock   *uint64           `json:"clock"`
		Changes []json.RawMessage `json:"changes"`
	}
	if err := json.Unmarshal([]byte(out), &set); err != nil {
		return nil, fmt.Errorf("nexpdf sync export: %w", err)
	}
	clock := uint64(0)
	if set.Clock != nil {
		clock = *set.Clock
	}
	if len(set.Changes) == 0 {
		s.mu.Lock()
		s.pushedClock = max(s.pushedClock, clock)
		s.mu.Unlock()
		return nil, nil
	}
	var result SyncPushResult
	s.mu.Lock()
	ws := s.socket
	if ws != nil && s.transport != SyncWebSocket {
		ws = nil
	}
	var reply chan json.RawMessage
	var id int64
	if ws != nil {
		id = s.nextRequest
		s.nextRequest++
		reply = make(chan json.RawMessage, 1)
		s.requests[id] = reply
	}
	s.mu.Unlock()
	if ws != nil {
		msg := fmt.Sprintf(`{"type":"push","id":%d,"changes":%s}`, id, out)
		if err := ws.WriteText([]byte(msg)); err != nil {
			s.mu.Lock()
			delete(s.requests, id)
			s.mu.Unlock()
			ws.Close() // a socket that cannot be written to is gone: the loop reconnects
			return nil, fmt.Errorf("nexpdf sync push: %w", err)
		}
		select {
		case data, ok := <-reply:
			if !ok {
				return nil, errors.New("nexpdf sync push: socket closed")
			}
			if err := json.Unmarshal(data, &result); err != nil {
				return nil, fmt.Errorf("nexpdf sync push: %w", err)
			}
			if result.Status == 0 {
				result.Status = 200
			}
		case <-ctx.Done():
			s.mu.Lock()
			delete(s.requests, id)
			s.mu.Unlock()
			err := s.timeoutError(parent, ctx, "push", ctx.Err())
			if err != ctx.Err() {
				ws.Close() // no answer: the link is dead, the loop reconnects (the changes stay pending)
			}
			return nil, err
		}
	} else {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/api/sync/push", strings.NewReader(out))
		if err != nil {
			return nil, err
		}
		s.headers(req.Header)
		req.Header.Set("Content-Type", "application/json")
		res, err := s.http.Do(req)
		if err != nil {
			return nil, s.timeoutError(parent, ctx, "push", fmt.Errorf("nexpdf sync push: %w", err))
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			return nil, s.timeoutError(parent, ctx, "push", fmt.Errorf("nexpdf sync push: %w", err))
		}
		_ = json.Unmarshal(body, &result)
		result.Status = res.StatusCode
	}
	if result.Status != 200 || !result.OK {
		return &result, errors.New(strings.TrimSpace(fmt.Sprintf("nexpdf sync push: HTTP %d %s", result.Status, result.Error)))
	}
	// Only now are these changes safe on the server.
	s.mu.Lock()
	s.pushedClock = max(s.pushedClock, clock)
	s.mu.Unlock()
	if len(result.Conflicts) > 0 && s.opts.OnConflict != nil {
		s.call(func() { s.opts.OnConflict(result.Conflicts) }, false)
	}
	if s.opts.OnPushed != nil {
		r := result
		s.call(func() { s.opts.OnPushed(r) }, false)
	}
	return &result, nil
}

// SetPresence shares where this person is: page, and a cursor in PDF points (nil for none).
func (s *Sync) SetPresence(parent context.Context, page int, cursor *SyncCursor) error {
	ctx, cancel := s.requestContext(parent)
	defer cancel()
	s.mu.Lock()
	s.page, s.cursor = page, cursor
	ws := s.socket
	if ws != nil && s.transport != SyncWebSocket {
		ws = nil
	}
	s.mu.Unlock()
	p := struct {
		Type   string      `json:"type,omitempty"`
		Client string      `json:"client"`
		Name   string      `json:"name"`
		Color  string      `json:"color"`
		Page   int         `json:"page"`
		Cursor *SyncCursor `json:"cursor"`
	}{Client: s.clientID, Name: s.opts.Name, Color: s.opts.Color, Page: page, Cursor: cursor}
	if ws != nil {
		p.Type = "presence"
		b, _ := json.Marshal(p)
		if err := ws.WriteText(b); err == nil {
			return nil
		}
		p.Type = ""
	}
	b, _ := json.Marshal(p)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/api/sync/presence", bytes.NewReader(b))
	if err != nil {
		return err
	}
	s.headers(req.Header)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.http.Do(req)
	if err != nil {
		return s.timeoutError(parent, ctx, "presence", fmt.Errorf("nexpdf sync presence: %w", err))
	}
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return &SyncHTTPError{What: "presence", Status: res.StatusCode}
	}
	return nil
}

// DownloadDocument returns the server's current document (the start point for a new copy, or after
// a reload) and sets Seq from its X-Sync-Seq header.
func (s *Sync) DownloadDocument(parent context.Context) ([]byte, error) {
	ctx, cancel := s.requestContext(parent)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/api/sync/document", nil)
	if err != nil {
		return nil, err
	}
	s.headers(req.Header)
	res, err := s.http.Do(req)
	if err != nil {
		return nil, s.timeoutError(parent, ctx, "document", fmt.Errorf("nexpdf sync document: %w", err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, &SyncHTTPError{What: "document", Status: res.StatusCode}
	}
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, s.timeoutError(parent, ctx, "document", fmt.Errorf("nexpdf sync document: %w", err))
	}
	if seq, err := strconv.ParseInt(strings.TrimSpace(res.Header.Get("X-Sync-Seq")), 10, 64); err == nil {
		s.mu.Lock()
		s.seq = seq
		s.mu.Unlock()
	}
	return data, nil
}

// Close stops syncing (pending local edits stay in the document; Flush first to send them). Once
// it returns, the client makes no more engine calls. It is safe to call more than once; do not call
// it inside WithEngine.
func (s *Sync) Close() {
	s.mu.Lock()
	s.closed, s.stopped = true, true
	s.running = false
	cancel := s.cancel
	s.cancel = nil
	ws := s.socket
	s.socket = nil
	s.transport = ""
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if ws != nil {
		ws.Close()
	}
	// Wait for an engine call in progress.
	s.engineMu.Lock()
	s.engineMu.Unlock() //nolint:staticcheck // a barrier
	s.setStatus(SyncClosed)
	s.settle(errors.New("nexpdf sync: closed"))
}

// SSEParser is an incremental text/event-stream parser.
type SSEParser struct {
	OnEvent func(event, data string)
	buf     string
	event   string
	data    []string
	hasData bool
}

// Push feeds a chunk of the stream.
func (p *SSEParser) Push(chunk string) {
	p.buf += chunk
	for {
		nl := strings.IndexAny(p.buf, "\r\n")
		if nl < 0 {
			return
		}
		n := 1
		if p.buf[nl] == '\r' {
			if nl == len(p.buf)-1 {
				return // a lone '\r' at the end may be the first half of "\r\n": wait for more
			}
			if p.buf[nl+1] == '\n' {
				n = 2
			}
		}
		line := p.buf[:nl]
		p.buf = p.buf[nl+n:]
		p.line(line)
	}
}

func (p *SSEParser) line(line string) {
	if line == "" {
		if p.hasData && p.OnEvent != nil {
			ev := p.event
			if ev == "" {
				ev = "message"
			}
			p.OnEvent(ev, strings.Join(p.data, "\n"))
		}
		p.event, p.data, p.hasData = "", nil, false
		return
	}
	if strings.HasPrefix(line, ":") {
		return
	}
	field, value, found := strings.Cut(line, ":")
	if !found {
		value = ""
	}
	value = strings.TrimPrefix(value, " ")
	switch field {
	case "event":
		p.event = value
	case "data":
		p.data = append(p.data, value)
		p.hasData = true
	}
}

// ---- a small RFC 6455 client (text messages, pings answered, fragments joined)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

type wsConn struct {
	conn   net.Conn
	br     *bufio.Reader
	wmu    sync.Mutex
	closed atomic.Bool
}

// wsAccept is the Sec-WebSocket-Accept for a Sec-WebSocket-Key.
func wsAccept(key string) string {
	h := sha1.Sum([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

func dialWebSocket(ctx context.Context, rawURL string, protocols []string, header http.Header, tlsConf *tls.Config) (*wsConn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	secure := false
	switch u.Scheme {
	case "ws":
	case "wss":
		secure = true
	default:
		return nil, fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	host := u.Host
	if u.Port() == "" {
		if secure {
			host = net.JoinHostPort(u.Hostname(), "443")
		} else {
			host = net.JoinHostPort(u.Hostname(), "80")
		}
	}
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var conn net.Conn
	if secure {
		conf := &tls.Config{}
		if tlsConf != nil {
			conf = tlsConf.Clone()
		}
		if conf.ServerName == "" {
			conf.ServerName = u.Hostname()
		}
		d := tls.Dialer{Config: conf}
		conn, err = d.DialContext(dctx, "tcp", host)
	} else {
		var d net.Dialer
		conn, err = d.DialContext(dctx, "tcp", host)
	}
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(dctx, func() { conn.Close() })
	defer stop()
	var k [16]byte
	_, _ = rand.Read(k[:])
	key := base64.StdEncoding.EncodeToString(k[:])
	var req strings.Builder
	fmt.Fprintf(&req, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n", u.RequestURI(), u.Host)
	fmt.Fprintf(&req, "Sec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n", key)
	if len(protocols) > 0 {
		fmt.Fprintf(&req, "Sec-WebSocket-Protocol: %s\r\n", strings.Join(protocols, ", "))
	}
	for name, values := range header {
		for _, v := range values {
			fmt.Fprintf(&req, "%s: %s\r\n", name, v)
		}
	}
	req.WriteString("\r\n")
	if _, err := io.WriteString(conn, req.String()); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		conn.Close()
		return nil, err
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		res.Body.Close()
		conn.Close()
		return nil, &SyncHTTPError{What: "socket", Status: res.StatusCode}
	}
	if !strings.EqualFold(res.Header.Get("Upgrade"), "websocket") || res.Header.Get("Sec-WebSocket-Accept") != wsAccept(key) {
		conn.Close()
		return nil, errors.New("bad WebSocket handshake")
	}
	if p := res.Header.Get("Sec-WebSocket-Protocol"); len(protocols) > 0 && p != protocols[0] {
		conn.Close()
		return nil, fmt.Errorf("server chose subprotocol %q", p)
	}
	if !stop() {
		conn.Close()
		return nil, dctx.Err()
	}
	return &wsConn{conn: conn, br: br}, nil
}

func (c *wsConn) writeFrame(opcode byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	f := make([]byte, 0, len(payload)+14)
	f = append(f, 0x80|opcode)
	n := len(payload)
	switch {
	case n < 126:
		f = append(f, 0x80|byte(n))
	case n <= 0xFFFF:
		f = append(f, 0x80|126, byte(n>>8), byte(n))
	default:
		f = append(f, 0x80|127)
		f = binary.BigEndian.AppendUint64(f, uint64(n))
	}
	var mask [4]byte
	_, _ = rand.Read(mask[:])
	f = append(f, mask[:]...)
	for i, b := range payload {
		f = append(f, b^mask[i&3])
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	_, err := c.conn.Write(f)
	return err
}

// WriteText sends one text message.
func (c *wsConn) WriteText(b []byte) error {
	if c.closed.Load() {
		return net.ErrClosed
	}
	return c.writeFrame(0x1, b)
}

// ReadMessage returns the next text or binary message; idle is the longest silence accepted.
func (c *wsConn) ReadMessage(idle time.Duration) ([]byte, error) {
	var msg []byte
	inMessage := false
	for {
		if idle > 0 {
			_ = c.conn.SetReadDeadline(time.Now().Add(idle))
		} else {
			_ = c.conn.SetReadDeadline(time.Time{})
		}
		var h [2]byte
		if _, err := io.ReadFull(c.br, h[:]); err != nil {
			return nil, err
		}
		fin, opcode := h[0]&0x80 != 0, h[0]&0x0F
		n := uint64(h[1] & 0x7F)
		switch n {
		case 126:
			var e [2]byte
			if _, err := io.ReadFull(c.br, e[:]); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(e[:]))
		case 127:
			var e [8]byte
			if _, err := io.ReadFull(c.br, e[:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(e[:])
		}
		if n > 1<<30 {
			return nil, errors.New("WebSocket frame too large")
		}
		var mask []byte
		if h[1]&0x80 != 0 {
			mask = make([]byte, 4)
			if _, err := io.ReadFull(c.br, mask); err != nil {
				return nil, err
			}
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(c.br, payload); err != nil {
			return nil, err
		}
		if mask != nil {
			for i := range payload {
				payload[i] ^= mask[i&3]
			}
		}
		switch opcode {
		case 0x9: // ping
			if err := c.writeFrame(0xA, payload); err != nil {
				return nil, err
			}
		case 0xA: // pong
		case 0x8: // close: answer it, then we are done
			if !c.closed.Swap(true) {
				code := payload
				if len(code) > 2 {
					code = code[:2]
				}
				_ = c.writeFrame(0x8, code)
				c.conn.Close()
			}
			return nil, io.EOF
		case 0x1, 0x2:
			if inMessage {
				return nil, errors.New("new WebSocket message inside a fragmented one")
			}
			if fin {
				return payload, nil
			}
			msg, inMessage = payload, true
		case 0x0:
			if !inMessage {
				return nil, errors.New("WebSocket continuation without a message")
			}
			msg = append(msg, payload...)
			if fin {
				return msg, nil
			}
		default:
			return nil, fmt.Errorf("unknown WebSocket opcode %d", opcode)
		}
	}
}

// Close sends a normal closure and closes the connection.
func (c *wsConn) Close() {
	if c.closed.Swap(true) {
		return
	}
	_ = c.writeFrame(0x8, []byte{0x03, 0xE8})
	c.conn.Close()
}
