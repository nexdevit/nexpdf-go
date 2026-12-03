package nexpdf

/*
#include "nexpdf.h"
#include <stdlib.h>

extern int32_t nexpdfGoTsaCallback(uint8_t *request, size_t len, void *user_data, uint8_t **out_token, size_t *out_len);
*/
import "C"

import (
	"runtime"
	"sync"
	"unsafe"
)

// Codes the TSA trampoline returns to NexPDF (the call then fails with "TSA callback failed
// (code N)").
const (
	tsaFailed    = 1 // the function returned an error
	tsaPanicked  = 2 // the function panicked
	tsaEmpty     = 3 // the function returned no bytes
	tsaNoHandler = 4 // cleared while a call was on its way
)

// tsaKeep is how many answers stay allocated after the callback returned them. NexPDF copies an
// answer right after the callback returns, before the call that asked for it finishes; the
// buffer is freed when it is the 17th oldest, or by ClearTsaCallback once no call is running.
const tsaKeep = 16

var tsa struct {
	mu      sync.Mutex
	fn      func(request []byte) ([]byte, error)
	answers []unsafe.Pointer // C memory, oldest first
}

// register hands the trampoline (nil: none) to NexPDF and reports whether NexPDF accepted it. It is
// refused only when called from inside the callback itself (the callback is then unchanged).
func register(cb C.NexPdfTsaCallback) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	C.nexpdf_clear_error()
	C.nexpdf_set_tsa_callback(cb, nil)
	return lastError() == ""
}

// SetTsaCallback makes fn the time-stamp authority of the process: it receives a DER RFC 3161
// TimeStampReq and returns the DER TimeStampResp (or TimeStampToken), for example by POSTing the
// request to a TSA as application/timestamp-query. NexPDF uses it when no "tsa_url" is given, in
// AddDocumentTimestamp / AddDocumentTimestampBytes and in SignPKCS12 /
// CompleteExternalSignature with "level" B-T, B-LT or B-LTA. An error or a panic in fn fails that
// NexPDF call with "TSA callback failed (code N)". fn may run on any goroutine calling NexPDF, at
// the same time as other calls; it must not call SetTsaCallback or ClearTsaCallback (a call from
// inside fn is refused by NexPDF and changes nothing).
func SetTsaCallback(fn func(request []byte) ([]byte, error)) {
	if fn == nil {
		ClearTsaCallback()
		return
	}
	tsa.mu.Lock()
	previous := tsa.fn
	tsa.fn = fn
	tsa.mu.Unlock()
	if !register(C.NexPdfTsaCallback(C.nexpdfGoTsaCallback)) {
		tsa.mu.Lock()
		tsa.fn = previous
		tsa.mu.Unlock()
	}
}

// ClearTsaCallback unregisters the callback; B-T and later levels then need "tsa_url" again.
//
// It returns once no call is running the callback any more: NexPDF waits for the calls in progress,
// and a call is in progress until it has copied the answer the callback returned. Only then are the
// answer buffers freed, so no buffer is released while NexPDF can still read it. (The one case where
// the wait does not happen is a call from inside the callback; NexPDF refuses it, and the buffers are
// kept, to be freed by a later Clear or as they rotate out.)
func ClearTsaCallback() {
	if !register(nil) {
		return
	}
	tsa.mu.Lock()
	tsa.fn = nil
	for _, p := range tsa.answers {
		C.free(p)
	}
	tsa.answers = nil
	tsa.mu.Unlock()
}

//export nexpdfGoTsaCallback
func nexpdfGoTsaCallback(request *C.uint8_t, n C.size_t, _ unsafe.Pointer, outToken **C.uint8_t, outLen *C.size_t) (code C.int32_t) {
	tsa.mu.Lock()
	fn := tsa.fn
	tsa.mu.Unlock()
	if fn == nil {
		return tsaNoHandler
	}
	defer func() {
		if recover() != nil {
			code = tsaPanicked
		}
	}()
	req := C.GoBytes(unsafe.Pointer(request), C.int(n))
	answer, err := fn(req)
	if err != nil {
		return tsaFailed
	}
	if len(answer) == 0 {
		return tsaEmpty
	}
	p := C.CBytes(answer)
	tsa.mu.Lock()
	tsa.answers = append(tsa.answers, p)
	if len(tsa.answers) > tsaKeep {
		C.free(tsa.answers[0])
		tsa.answers = tsa.answers[1:]
	}
	tsa.mu.Unlock()
	*outToken = (*C.uint8_t)(p)
	*outLen = C.size_t(len(answer))
	return 0
}
