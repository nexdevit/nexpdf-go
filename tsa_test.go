package nexpdf

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

// SetTsaCallback against the test TSA of the repository ($NEXPDF_MOCK_PKI =
// target/debug/examples/mock_pki_server: it prints one JSON line with "tsa_url" and serves until
// its stdin closes). Needs NEXPDF_LICENSE (the trial key: platform server, app id
// $NEXPDF_APP_ID, default nexpdf-webviewer).
func TestTsaCallback(t *testing.T) {
	mock, key := os.Getenv("NEXPDF_MOCK_PKI"), os.Getenv("NEXPDF_LICENSE")
	if mock == "" || key == "" {
		t.Skip("set NEXPDF_MOCK_PKI and NEXPDF_LICENSE")
	}
	if b, err := os.ReadFile(key); err == nil {
		key = string(b)
	}
	if _, err := ActivateLicense(key, env("NEXPDF_PLATFORM", "server"), env("NEXPDF_APP_ID", "nexpdf-webviewer")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(mock)
	stdin, err := cmd.StdinPipe()
	must(t, err)
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	cmd.Stderr = os.Stderr
	must(t, cmd.Start())
	defer func() {
		stdin.Close()
		_ = cmd.Wait()
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	must(t, err)
	var info struct {
		TsaURL string `json:"tsa_url"`
	}
	must(t, json.Unmarshal([]byte(line), &info))
	if info.TsaURL == "" {
		t.Fatalf("no tsa_url in %q", line)
	}

	_, here, _, _ := runtime.Caller(0)
	doc, err := Open(filepath.Join(filepath.Dir(here), "tests/fixtures/sample.pdf"))
	must(t, err)
	defer doc.Close()
	const bt = `{"name":"Ana","level":"B-T"}`

	// Without a callback, B-T needs tsa_url.
	ClearTsaCallback()
	if _, err := doc.SignPKCS12(nil, "", bt); err == nil || !strings.Contains(err.Error(), "tsa_url") {
		t.Fatalf("B-T without a TSA: %v", err)
	}

	var calls atomic.Int32
	SetTsaCallback(func(req []byte) ([]byte, error) {
		calls.Add(1)
		res, err := http.Post(info.TsaURL, "application/timestamp-query", bytes.NewReader(req))
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("TSA: HTTP %d", res.StatusCode)
		}
		return io.ReadAll(res.Body)
	})
	defer ClearTsaCallback()
	signed, err := doc.SignPKCS12(nil, "", bt)
	must(t, err)
	if calls.Load() != 1 {
		t.Fatalf("callback calls = %d", calls.Load())
	}
	v, err := VerifySignaturesJSON(signed)
	must(t, err)
	if !strings.Contains(v, `"timestamp":true`) || !strings.Contains(v, `"timestamp_ok":true`) {
		t.Fatalf("verify: %s", v)
	}
	stamped, err := AddDocumentTimestampBytes(signed, "")
	must(t, err)
	if calls.Load() != 2 {
		t.Fatalf("callback calls = %d", calls.Load())
	}
	v, err = VerifySignaturesJSON(stamped)
	must(t, err)
	if !strings.Contains(v, `"document_timestamp":true`) {
		t.Fatalf("verify: %s", v)
	}

	// An error or a panic in the callback fails the call.
	SetTsaCallback(func([]byte) ([]byte, error) { return nil, errors.New("TSA down") })
	if _, err := AddDocumentTimestampBytes(signed, ""); err == nil || !strings.Contains(err.Error(), "TSA callback failed (code 1)") {
		t.Fatalf("failing callback: %v", err)
	}
	SetTsaCallback(func([]byte) ([]byte, error) { panic("boom") })
	if _, err := doc.SignPKCS12(nil, "", bt); err == nil || !strings.Contains(err.Error(), "TSA callback failed (code 2)") {
		t.Fatalf("panicking callback: %v", err)
	}

	// Cleared: tsa_url is needed again.
	ClearTsaCallback()
	if _, err := doc.SignPKCS12(nil, "", bt); err == nil || !strings.Contains(err.Error(), "tsa_url") {
		t.Fatalf("after clear: %v", err)
	}
	if _, err := AddDocumentTimestampBytes(signed, ""); err == nil || !strings.Contains(err.Error(), "tsa_url") {
		t.Fatalf("document time-stamp after clear: %v", err)
	}
}
