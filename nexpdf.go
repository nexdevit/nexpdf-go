// Package nexpdf is the NexPDF engine for Go, through cgo over libnexpdf_ffi.
//
// Every C function is available: those that take a document as methods of *Document, the rest as
// package functions. Options and results are the same JSON strings as in every NexPDF SDK; string
// parameters that are "" are passed as NULL (the C default).
//
// Put libnexpdf_ffi from the NexPDF distribution in ./lib. The cgo directives below link it
// from ./lib; elsewhere, set CGO_CFLAGS / CGO_LDFLAGS to its location.
package nexpdf

/*
#cgo CFLAGS: -I${SRCDIR}/include
#cgo LDFLAGS: -L${SRCDIR}/lib -lnexpdf_ffi
#cgo darwin LDFLAGS: -Wl,-rpath,${SRCDIR}/lib
#cgo linux LDFLAGS: -Wl,-rpath,${SRCDIR}/lib
#include "nexpdf.h"
#include <stdlib.h>
*/
import "C"

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"unsafe"
)

// Error is a failed NexPDF call; the message is the engine's last error (for example a missing
// license module). Code is the negative status of ActivateLicense, or 0.
type Error struct {
	Message string
	Code    int32
}

func (e *Error) Error() string { return "nexpdf: " + e.Message }

var errClosed = errors.New("nexpdf: document is closed")

// Platforms a license can be bound to.
var Platforms = []string{"android", "ios", "web", "windows", "macos", "linux", "server"}

// Document is a PDF document. Close it to free the native memory at once; an unreachable document
// is freed by a finalizer. A Document is not safe for concurrent use; different documents may be
// used from different goroutines.
type Document struct {
	ptr *C.NexPdfDocument
}

// Version returns the engine version.
func Version() string { return C.GoString(C.nexpdf_version()) }

// ActivateLicense activates a license key or license.xml once per process. It returns 2 (licensed)
// or 1 (trial); other results are returned as *Error with the negative code. Without a license the
// SDK is view-only and rendered pages carry a watermark.
func ActivateLicense(keyOrXML, platform, appID string) (int32, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	C.nexpdf_clear_error()
	k, p, a := C.CString(keyOrXML), C.CString(platform), C.CString(appID)
	defer C.free(unsafe.Pointer(k))
	defer C.free(unsafe.Pointer(p))
	defer C.free(unsafe.Pointer(a))
	code := int32(C.nexpdf_license_activate(k, p, a))
	if code < 0 {
		msg := lastError()
		if msg == "" {
			msg = licenseMessage(code)
		}
		return code, &Error{Message: msg, Code: code}
	}
	return code, nil
}

// IsLicensed reports whether the active license unlocks module (annotations, forms, editor,
// security, redaction, signatures, conversion, ocr, standards).
func IsLicensed(module string) bool {
	s, err := LicenseStatusJSON()
	return err == nil && statusHasModule(s, module)
}

// statusHasModule reports whether the license status JSON lists module in its "modules" array.
func statusHasModule(statusJSON, module string) bool {
	var st struct {
		Modules []string `json:"modules"`
	}
	if json.Unmarshal([]byte(statusJSON), &st) != nil {
		return false
	}
	for _, m := range st.Modules {
		if m == module {
			return true
		}
	}
	return false
}

// OpenBytes opens a PDF (or a JPEG/PNG/TIFF picture) from bytes; Word, Excel and PowerPoint files,
// EPUB / FictionBook / XPS books and CBZ comics are converted. A non-empty password opens
// encrypted files.
func OpenBytes(data []byte, password ...string) (*Document, error) {
	// Office files, books and comics are converted; they carry no PDF password.
	if isEbookZip(data) {
		return OpenEbook(data)
	}
	if bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		return OpenOffice(data)
	}
	if len(password) > 0 && password[0] != "" {
		return OpenBytesWithPassword(data, password[0])
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	C.nexpdf_clear_error()
	b, n := cbytes(data)
	return adopt(C.nexpdf_open_bytes(b, n))
}

// Open reads and opens a file; see OpenBytes.
func Open(path string, password ...string) (*Document, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return OpenBytes(data, password...)
}

// Close frees the native document. It is safe to call more than once.
func (d *Document) Close() {
	if d.ptr != nil {
		C.nexpdf_free(d.ptr)
		d.ptr = nil
		runtime.SetFinalizer(d, nil)
	}
}

// Save writes the document to path; linearized writes a "Fast Web View" file.
func (d *Document) Save(path string, linearized bool) error {
	var data []byte
	var err error
	if linearized {
		data, err = d.SaveLinearized()
	} else {
		data, err = d.SaveBytes()
	}
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// Copy returns an independent copy (for undo snapshots or work in another goroutine).
func (d *Document) Copy() (*Document, error) {
	data, err := d.SaveBytes()
	if err != nil {
		return nil, err
	}
	return OpenBytes(data)
}

// ---- conventions shared by generated.go (run with the OS thread locked: errors are per thread)

func lastError() string {
	p := C.nexpdf_last_error()
	if p == nil {
		return ""
	}
	defer C.nexpdf_free_string(p)
	return C.GoString(p)
}

func failure() error {
	if msg := lastError(); msg != "" {
		return &Error{Message: msg}
	}
	return &Error{Message: "call failed"}
}

// cstr turns "" into NULL: for the parameters where the engine treats NULL and "" alike (the
// STRING_PARAMS table in scripts/gen_sdks.py says which).
func cstr(s string) *C.char {
	if s == "" {
		return nil
	}
	return C.CString(s)
}

// cstrEmpty always returns a real C string, "" included: for parameters where NULL is an error or
// "" is rejected, so the engine's own message reaches the caller.
func cstrEmpty(s string) *C.char {
	return C.CString(s)
}

// cstrOpt is for parameters where NULL means "absent" and "" is a value of its own: nil is NULL, a
// pointer to "" is the empty string.
func cstrOpt(s *string) *C.char {
	if s == nil {
		return nil
	}
	return C.CString(*s)
}

// String returns a pointer to s, for the optional string parameters (SetMetadata, AddBates,
// SignPAdES, ...): nil leaves the parameter absent, String("") passes an empty string.
func String(s string) *string {
	return &s
}

func freeStr(p *C.char) {
	if p != nil {
		C.free(unsafe.Pointer(p))
	}
}

// The C side copies the buffers it keeps, so Go memory is passed for the duration of the call.
func cbytes(b []byte) (*C.uint8_t, C.size_t) {
	if len(b) == 0 {
		return nil, 0
	}
	return (*C.uint8_t)(unsafe.Pointer(&b[0])), C.size_t(len(b))
}

func cu32s(v []uint32) (*C.uint32_t, C.size_t) {
	if len(v) == 0 {
		return nil, 0
	}
	return (*C.uint32_t)(unsafe.Pointer(&v[0])), C.size_t(len(v))
}

func takeString(p *C.char) (string, error) {
	if p == nil {
		return "", failure()
	}
	defer C.nexpdf_free_string(p)
	return C.GoString(p), nil
}

func takeBytes(b C.NexPdfBytes) ([]byte, error) {
	if b.ptr == nil || b.len == 0 {
		if msg := lastError(); msg != "" {
			return nil, &Error{Message: msg}
		}
		return []byte{}, nil
	}
	defer C.nexpdf_free_bytes(b)
	return C.GoBytes(unsafe.Pointer(b.ptr), C.int(b.len)), nil
}

func checked(v C.int32_t) (int32, error) {
	if msg := lastError(); msg != "" {
		return int32(v), &Error{Message: msg}
	}
	return int32(v), nil
}

func adopt(p *C.NexPdfDocument) (*Document, error) {
	if p == nil {
		return nil, failure()
	}
	d := &Document{ptr: p}
	runtime.SetFinalizer(d, (*Document).Close)
	return d, nil
}

func licenseMessage(code int32) string {
	switch code {
	case -1:
		return "malformed license"
	case -2:
		return "bad signature"
	case -3:
		return "unsupported license version"
	case -4:
		return "license expired"
	case -5:
		return "license not yet valid"
	case -6:
		return "license is for another platform"
	case -7:
		return "license is for another app id"
	}
	return fmt.Sprintf("license error %d", code)
}
