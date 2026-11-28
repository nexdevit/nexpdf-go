# NexPDF for Go (`github.com/nexdevit/nexpdf-go`)

> This repository holds the open-source (MIT) bindings of **NexPDF**, a commercial PDF SDK.
> The NexPDF engine it calls is proprietary and distributed separately as binaries; viewing works
> without a key, and every other feature needs a NexPDF license key. The engine for each release is
> attached to this repository's [Releases](../../releases). Synced from the NexPDF source tree at
> commit `9ac53e8`.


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
- `""` passes NULL for string parameters (the C default, e.g. "keep" in `SetMetadata`); byte
  buffers are `[]byte` and page lists `[]uint32`.
- `Close` frees a document at once; a finalizer frees an unreachable one. Methods of a closed
  document return an error. A `*Document` is not safe for concurrent use; `Copy` gives an
  independent one.
- Without a license the SDK is view-only and renders carry a watermark; `LicenseStatusJSON` and
  `IsLicensed("forms")` tell what is unlocked.

## Tests

```bash
go test ./...
```

The licensed half runs when `NEXPDF_LICENSE` holds a key or license.xml path (platform
`$NEXPDF_PLATFORM`, default `server`; app id `$NEXPDF_APP_ID`, default `sdk-tests`).
