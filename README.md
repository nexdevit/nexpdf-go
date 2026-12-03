# NexPDF for Go (`github.com/nexdevit/nexpdf-go`)

> This repository holds the open-source (MIT) bindings of **NexPDF**, a commercial PDF SDK.
> The NexPDF engine it calls is proprietary and distributed separately as binaries; viewing works
> without a key, and every other feature needs a NexPDF license key. The engine for each release is
> attached to this repository's [Releases](../../releases). Synced from the NexPDF source tree at
> commit `b61e37f`.


The NexPDF engine for Go through cgo. All 121 functions of the C ABI
(`nexpdf.h`) are available, generated from the header by
`scripts/gen_sdks.py` into `generated.go`: those that take a document are methods of `*Document`,
the rest are package functions. Options and results are the same JSON strings as in every NexPDF
SDK. Names follow Go style (`ToHTML`, `SearchJSON`, `SignPAdES`).

## Native library

Download `nexpdf-ffi-<version>-<platform>` (`.tar.gz`, or `.zip` on Windows) from the
[Releases](https://github.com/nexdevit/nexpdf-go/releases) of `nexdevit/nexpdf-go` and unpack it, for
example to `/opt/nexpdf`. The C header ships with this module, so only the linker needs to know where
the library is:

```bash
export CGO_LDFLAGS="-L/opt/nexpdf/lib -Wl,-rpath,/opt/nexpdf/lib"
go get github.com/nexdevit/nexpdf-go
```

In a clone of this repository you can instead put the library in `./lib`; the cgo directives link it
from there with an rpath to it. (In the NexPDF source tree they use `target/release` after
`cargo build --release -p nexpdf-ffi`.)

Linking the static `libnexpdf_ffi.a` instead gives a binary with no run-time dependency (add
`-framework Security -framework CoreFoundation` on macOS, `-lpthread -ldl -lm` on Linux).
`CGO_ENABLED=1` and a C compiler are required.

## Quick start

```go
import nexpdf "github.com/nexdevit/nexpdf-go"

key, _ := os.ReadFile("license.xml")
if _, err := nexpdf.ActivateLicense(string(key), "server", "com.acme.app"); err != nil {
	log.Fatal(err)
}

doc, err := nexpdf.Open("contract.pdf") // or OpenBytes(data, password)
if err != nil {
	log.Fatal(err)
}
defer doc.Close()
n, _ := doc.PageCount()
png, _ := doc.RenderPagePNG(0, 144)
text, _ := doc.ExtractPageText(0)
_, err = doc.FillFormField("quantity", "4") // runs keystroke, validate and calculate scripts
err = doc.Save("out.pdf", true)             // linearized (Fast Web View)

report, err := nexpdf.VerifySignaturesJSON(signedBytes)
```

## Conventions

- Calls return `(value, error)`; errors are `*nexpdf.Error` with the engine's message and, from
  `ActivateLicense`, the negative `Code`. Each call locks its OS thread for the duration, so the
  engine's per-thread error is always the one of that call.
- String parameters follow what the engine does with NULL versus `""`, parameter by parameter
  (the `STRING_PARAMS` table in `scripts/gen_sdks.py`): where both behave alike `""` is passed as
  NULL; where NULL is an error or `""` is rejected a real empty string is passed, so the engine's
  message reaches you. Where NULL means "absent" and `""` is a value of its own the parameter is a
  `*string`: `nil` is absent, `nexpdf.String("")` is the empty string. These are `SetMetadata`
  (nil keeps a field, `String("")` clears it), `AddBates` (nil is the default prefix `"DOC-"`,
  `String("")` is no prefix), `SignPAdES` (`reason`, `location`), `ExportFormFDF` /
  `ExportFormXFDF` (`pdfName`) and `RemovePassword`. Byte buffers are `[]byte` and page lists
  `[]uint32`.
- `Close` frees a document at once; a finalizer frees an unreachable one. Methods of a closed
  document return an error. A `*Document` is not safe for concurrent use; `Copy` gives an
  independent one.
- Without a license the SDK is view-only and renders carry a watermark; `LicenseStatusJSON` and
  `IsLicensed("forms")` tell what is unlocked.

## Changes

- **1.1 (breaking):** `SetMetadata`, `AddBates`, `SignPAdES` (`reason`, `location`), `ExportFormFDF`,
  `ExportFormXFDF` and `RemovePassword` take `*string` for the parameters where "absent" and `""` mean
  different things: pass `nil` for absent and `nexpdf.String("")` for the empty string (before, `""`
  was NULL, which made it impossible to clear a metadata field). `RequestTimeout` and
  `StreamIdleTimeout` are new `SyncOptions` (120 s and 45 s by default).

## Tests

```bash
go test ./...
```

The licensed half runs when `NEXPDF_LICENSE` holds a key or license.xml path (platform
`$NEXPDF_PLATFORM`, default `server`; app id `$NEXPDF_APP_ID`, default `sdk-tests`).

## Collaboration sync

`NewSync(doc, SyncOptions{URL, ClientID, Name, Color, Token, Since, FlushInterval, ReconnectDelay,
Transport})` keeps a `*Document` (or any `SyncEngine`) in sync with a NexPDF WebViewer server
(`crates/nexpdf-annot/SYNC.md`): WebSocket (`/api/sync/ws`, a built-in RFC 6455 client, `ws://` and
`wss://`), falling back to SSE + POST when the socket never reaches `hello`; `SyncWebSocket` /
`SyncSSE` force one. `Connect(ctx)` returns once online and the client reconnects by itself (1 s
doubling to 30 s; never after 401, 402, 403 or 404). `Flush(ctx)` pushes the local changes (every
second by default; `FlushInterval: NoAutoFlush` = only on `Flush`), `SetPresence`, `Peers`,
`DownloadDocument` (sets `Seq` from `X-Sync-Seq`), `Attach`, `Close`, and the callbacks `OnRemote`,
`OnPushed`, `OnConflict`, `OnPresence`, `OnStatus`, `OnReload`, `OnError`. Edit the document inside
`s.WithEngine(func() { … })` so that no remote change is applied at the same time.

```go
s, err := nexpdf.NewSync(doc, nexpdf.SyncOptions{URL: "https://host/s/<id>", Name: "Ana", Token: token})
err = s.Connect(ctx)
s.WithEngine(func() { doc.RotatePage(0, 90) })
res, err := s.Flush(ctx)
```

## Time-stamp authority callback

`SetTsaCallback(func(request []byte) ([]byte, error))` gives NexPDF a TSA of your own (an HSM, an
authenticated TSA): it receives the DER RFC 3161 request and returns the DER response. It is used when
no `"tsa_url"` is given, by `AddDocumentTimestamp(Bytes)` and by `SignPKCS12` /
`CompleteExternalSignature` with `"level"` B-T, B-LT or B-LTA. An error or a panic fails that call
with "TSA callback failed (code N)". `ClearTsaCallback()` unregisters it.

Sync and TSA tests: `scripts/sync-e2e.sh go` (unit tests and the real engine against a server);
`NEXPDF_LICENSE=licensing/webviewer-trial.key NEXPDF_APP_ID=nexpdf-webviewer
NEXPDF_MOCK_PKI=target/debug/examples/mock_pki_server go test -run TestTsaCallback .`
