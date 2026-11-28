package nexpdf

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// End-to-end test against the native library. The licensed part runs when NEXPDF_LICENSE holds a key
// or a license.xml path (platform $NEXPDF_PLATFORM, default "server"; app id $NEXPDF_APP_ID, default
// "sdk-tests"); the license is process-wide, so the unlicensed checks run first.
func TestEndToEnd(t *testing.T) {
	_, here, _, _ := runtime.Caller(0)
	fixture := filepath.Join(filepath.Dir(here), "tests/fixtures/sample.pdf")
	if Version() == "" {
		t.Fatal("empty version")
	}
	doc, err := Open(fixture)
	must(t, err)
	defer doc.Close()
	if n, _ := doc.PageCount(); n != 1 {
		t.Fatalf("pages = %d", n)
	}
	text, err := doc.ExtractPageText(0)
	must(t, err)
	if !strings.Contains(text, "Relatório") {
		t.Fatalf("text = %q", text)
	}
	png, err := doc.RenderPagePNG(0, 72)
	must(t, err)
	if png[0] != 0x89 {
		t.Fatal("not a PNG")
	}
	if doc.PageWidth(0) < 100 {
		t.Fatal("page width")
	}
	hits, err := doc.SearchJSON("Relatório")
	must(t, err)
	var parsed any
	must(t, json.Unmarshal([]byte(hits), &parsed))
	pdf, err := doc.SaveBytes()
	must(t, err)
	if !strings.HasPrefix(string(pdf), "%PDF") {
		t.Fatal("save")
	}
	lin, err := doc.SaveLinearized()
	must(t, err)
	if !strings.Contains(string(lin[:2048]), "/Linearized") {
		t.Fatal("linearized")
	}
	if _, err := RegisterStandardFont([]byte("x")); err == nil || !strings.Contains(err.Error(), "font") {
		t.Fatalf("font: %v", err)
	}
	if _, err := OpenBytes([]byte("not a pdf")); err == nil {
		t.Fatal("garbage opened")
	}

	key := os.Getenv("NEXPDF_LICENSE")
	if key == "" {
		if _, err := doc.AddWatermark("DRAFT"); err == nil || !strings.Contains(err.Error(), "license") {
			t.Fatalf("unlicensed watermark: %v", err)
		}
		t.Skip("set NEXPDF_LICENSE to run the licensed part")
	}
	if b, err := os.ReadFile(key); err == nil {
		key = string(b)
	}
	var le *Error
	if _, err := ActivateLicense("garbage", "server", "x"); !errors.As(err, &le) || le.Code >= 0 {
		t.Fatalf("bad key: %v", err)
	}
	code, err := ActivateLicense(key, env("NEXPDF_PLATFORM", "server"), env("NEXPDF_APP_ID", "sdk-tests"))
	must(t, err)
	if code < 1 || !IsLicensed("editor") {
		t.Fatalf("license code %d", code)
	}
	if n, err := doc.AddBlankPage(); err != nil || n != 1 {
		t.Fatalf("blank page: %d %v", n, err)
	}
	first, err := doc.ExtractPages([]uint32{0})
	must(t, err)
	if n, _ := first.PageCount(); n != 1 {
		t.Fatal("extract")
	}
	if _, err := doc.AppendDocument(first); err != nil {
		t.Fatal(err)
	}
	first.Close()
	if n, _ := doc.PageCount(); n != 3 {
		t.Fatalf("pages = %d", n)
	}
	_, err = doc.SetMetadata("Relatório SDK", "", "", "")
	must(t, err)
	meta, _ := doc.MetadataJSON()
	if !strings.Contains(meta, "Relatório SDK") {
		t.Fatal(meta)
	}
	if n, err := doc.AddWatermark("DRAFT"); err != nil || n != 1 {
		t.Fatalf("watermark: %d %v", n, err)
	}
	_, err = doc.EncryptAES256("user", "owner")
	must(t, err)
	locked, _ := doc.SaveBytes()
	if _, err := OpenBytes(locked); err == nil {
		t.Fatal("opened without password")
	}
	again, err := OpenBytes(locked, "user")
	must(t, err)
	if n, _ := again.PageCount(); n != 3 {
		t.Fatal("reopen")
	}
	again.Close()
	html, err := FromHTML("<h1>Olá</h1>")
	must(t, err)
	html.Close()
	doc.Close()
	if _, err := doc.PageCount(); err != errClosed {
		t.Fatalf("closed: %v", err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
