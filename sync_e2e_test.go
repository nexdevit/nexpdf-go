package nexpdf

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"testing"
	"time"
)

// The sync client with the real engine against a running NexPDF WebViewer server: WebSocket and
// SSE clients, annotation and page changes, presence, a late client catching up. Run by
// scripts/sync-e2e.sh go, which starts the server and sets NEXPDF_SYNC_E2E_URL (and
// NEXPDF_SYNC_E2E_LICENSE, the trial key for platform "server", app id "nexpdf-webviewer").

type e2eClient struct {
	doc  *Document
	sync *Sync
}

func newE2EClient(t *testing.T, url, id string, transport SyncTransport) *e2eClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// Download with a throw-away client (a stub engine), then open the server's copy.
	dl, err := NewSync(&stubEngine{}, SyncOptions{URL: url, ClientID: id + "-dl"})
	must(t, err)
	pdf, err := dl.DownloadDocument(ctx)
	must(t, err)
	doc, err := OpenBytes(pdf)
	must(t, err)
	s, err := NewSync(doc, SyncOptions{URL: url, ClientID: id, Name: id, Since: dl.Seq(), FlushInterval: NoAutoFlush,
		ReconnectDelay: 200 * time.Millisecond, Transport: transport,
		OnError: func(err error) { t.Logf("sync %s: %v", id, err) }})
	must(t, err)
	must(t, s.Connect(ctx))
	return &e2eClient{doc: doc, sync: s}
}

func (c *e2eClient) pages() (n int32) {
	c.sync.WithEngine(func() { n, _ = c.doc.PageCount() })
	return
}

func (c *e2eClient) rotation(page int) int {
	var js string
	c.sync.WithEngine(func() { js, _ = c.doc.PageViewJSON(page) })
	var v struct {
		Rotation int `json:"rotation"`
	}
	if json.Unmarshal([]byte(js), &v) != nil {
		return -1
	}
	return v.Rotation
}

func (c *e2eClient) hasAnnotation(page int, contents string) bool {
	var js string
	c.sync.WithEngine(func() { js, _ = c.doc.AnnotationsJSON(page) })
	var list []struct {
		Contents string `json:"contents"`
	}
	_ = json.Unmarshal([]byte(js), &list)
	for _, a := range list {
		if a.Contents == contents {
			return true
		}
	}
	return false
}

func (c *e2eClient) state(t *testing.T) []string {
	var js string
	var err error
	c.sync.WithEngine(func() { js, err = c.doc.SyncSnapshotJSON() })
	must(t, err)
	var snap struct {
		Changes []SyncChange `json:"changes"`
	}
	must(t, json.Unmarshal([]byte(js), &snap))
	out := make([]string, 0, len(snap.Changes))
	for _, ch := range snap.Changes {
		out = append(out, fmt.Sprintf("%s %d@%s %v %s", ch.ID, ch.Version.Lamport, ch.Version.Client, ch.Deleted, ch.Hash))
	}
	sort.Strings(out)
	return out
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 1000; i++ {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSyncE2E(t *testing.T) {
	url := os.Getenv("NEXPDF_SYNC_E2E_URL")
	if url == "" {
		t.Skip("set NEXPDF_SYNC_E2E_URL (scripts/sync-e2e.sh go)")
	}
	if path := os.Getenv("NEXPDF_SYNC_E2E_LICENSE"); path != "" {
		key, err := os.ReadFile(path)
		must(t, err)
		if code, err := ActivateLicense(string(key), "server", "nexpdf-webviewer"); err != nil || code < 1 {
			t.Fatalf("license: %d %v", code, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	alice := newE2EClient(t, url, "alice-go", SyncAuto)
	bob := newE2EClient(t, url, "bob-go", SyncWebSocket)
	if alice.sync.Transport() != SyncWebSocket || bob.sync.Transport() != SyncWebSocket {
		t.Fatalf("transports %q %q", alice.sync.Transport(), bob.sync.Transport())
	}
	pages0 := alice.pages()

	// Alice annotates, rotates page 0 and adds a page; Bob gets all three over his socket.
	alice.sync.WithEngine(func() {
		_, err := alice.doc.AddAnnotation(0, "Square", "#FF0000", 1, "from go", 50, 50, 150, 120)
		must(t, err)
		_, err = alice.doc.RotatePage(0, 90)
		must(t, err)
		_, err = alice.doc.AddBlankPage()
		must(t, err)
	})
	res, err := alice.sync.Flush(ctx)
	must(t, err)
	if res == nil || !res.OK || len(res.Errors) != 0 {
		t.Fatalf("push: %+v", res)
	}
	waitFor(t, "Bob has Alice's edits", func() bool {
		return bob.pages() == pages0+1 && bob.rotation(0) == 90 && bob.hasAnnotation(0, "from go")
	})

	// Bob deletes the new page; Alice follows.
	bob.sync.WithEngine(func() {
		_, err := bob.doc.DeletePage(int(pages0))
		must(t, err)
	})
	_, err = bob.sync.Flush(ctx)
	must(t, err)
	waitFor(t, "Alice lost the page", func() bool { return alice.pages() == pages0 })

	// Presence over the socket.
	must(t, bob.sync.SetPresence(ctx, 0, &SyncCursor{X: 10, Y: 20}))
	waitFor(t, "Alice sees Bob", func() bool {
		for _, p := range alice.sync.Peers() {
			if p.Client == "bob-go" && p.Cursor != nil && p.Cursor.Y == 20 {
				return true
			}
		}
		return false
	})

	// A late SSE client catches up and pushes over POST.
	carol := newE2EClient(t, url, "carol-go", SyncSSE)
	if carol.sync.Transport() != SyncSSE {
		t.Fatalf("carol transport %q", carol.sync.Transport())
	}
	waitFor(t, "Carol caught up", func() bool {
		return carol.pages() == pages0 && carol.rotation(0) == 90 && carol.hasAnnotation(0, "from go")
	})
	carol.sync.WithEngine(func() {
		_, err := carol.doc.RotatePage(0, 180)
		must(t, err)
	})
	_, err = carol.sync.Flush(ctx)
	must(t, err)
	waitFor(t, "the rotation reached the socket clients", func() bool { return alice.rotation(0) == 270 && bob.rotation(0) == 270 })
	must(t, carol.sync.SetPresence(ctx, 0, nil))
	waitFor(t, "Alice sees Carol", func() bool {
		for _, p := range alice.sync.Peers() {
			if p.Client == "carol-go" {
				return true
			}
		}
		return false
	})

	a, b, c := alice.state(t), bob.state(t), carol.state(t)
	if len(a) == 0 || !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
		t.Fatalf("states differ:\nalice %v\nbob   %v\ncarol %v", a, b, c)
	}
	for _, cl := range []*e2eClient{alice, bob, carol} {
		cl.sync.Close()
		cl.doc.Close()
	}
}
