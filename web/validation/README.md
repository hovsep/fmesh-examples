# Validation in the browser

An F-Mesh that runs **in the page**, compiled to WebAssembly. There is no server logic: the page
loads `main.wasm`, you type an email address and click **Validate**, the address goes into the
mesh as a signal, the mesh runs client-side and the verdict is rendered on the page.

The point: a non-trivial piece of frontend logic, here multistage validation, is easier to read,
extend and debug as a mesh than as a pile of nested `if`s. And the same Go package runs unchanged
on the server and in `go test`, so frontend and backend validation share one source of truth.

![The page validating admin@gmial.com](screenshot.png)

## The mesh

```
normalize ─► parse ─┬─► length ────────┐
                    ├─► local_syntax ──┤
                    ├─► domain_syntax ─┤
                    ├─► tld ───────────┤
                    ├─► disposable ────┼─► aggregate ─► verdict
                    ├─► typo ──────────┤
                    ├─► role ──────────┤
                    ├─► plus_tag ──────┘
                    └─── parse error ──┘
```

- **normalize** trims spaces and lowercases the domain part.
- **parse** splits the address at the last `@`. On failure it sends one `error` result straight to
  `aggregate`, and no check runs.
- **Eight checks** get the same parsed address through one output piped to all of them, and run
  in the same cycle: length (254 / 64), local-part syntax (RFC 5322 dot-atom), domain syntax
  (labels, hyphens, IDN), a TLD allow-list, a disposable-domain block-list, a typo hint for common
  providers (`gmial.com` → `gmail.com`), role accounts (`admin@`, `noreply@`) and plus tags.
- **aggregate** collects every result on one input port, sorts them worst first and decides:
  `valid`, `valid with warnings` or `invalid`.

Checks report problems as result signals (`ok`, `info`, `warning`, `error`), not as activation
errors, so one failing rule does not stop the run and you see every problem at once. Adding a rule
is one function in `checks.go` and one line in the `checks` list; `newMesh` gives it its component
and pipes.

The page also shows the trace: which components activated in which cycle, read from the run's
`RuntimeInfo`. A valid address takes 4 busy cycles (normalize, parse, all checks, aggregate), a
parse failure 3. Each run also ends with one idle cycle, in which nothing activates and the mesh
stops; the trace leaves it out.

## Files

| File | What |
|---|---|
| `mesh.go`, `checks.go` | The mesh and the rules. No build tags: tests, lint and `make graph` run on the host |
| `main.go` | Host build (`!js \|\| !wasm`): validates the addresses given as arguments and prints the verdicts; with none, prints usage |
| `main_js.go` | Browser build (`js && wasm`): exports `validateEmail(input)` to JavaScript |
| `index.html`, `app.js`, `style.css` | The page |
| `Makefile` | `make wasm`, `make serve` |

## Build and serve

```bash
make serve        # builds main.wasm, copies wasm_exec.js, serves on http://localhost:8080
```

That is:

```bash
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" .
GOOS=js GOARCH=wasm go build -ldflags="-s -w" -o main.wasm .
python3 -m http.server 8080
```

Any static server that sends `.wasm` as `application/wasm` works. `wasm_exec.js` must match the
Go version that built `main.wasm`, so it is copied at build time and not committed. On the host,
`go run . jane@example.com admin@gmial.com` validates the addresses given as arguments, and
`go test .` works as for any other example.

Size with Go 1.27: `main.wasm` is 5.2 MB raw, 1.4 MB gzipped.

## Notes

- **A fresh mesh per click.** It is the simplest way to start with no leftover signals, and
  eleven components are cheap to build.
- **The exported function returns a Promise.** A `js.FuncOf` callback must not block, so the mesh
  runs in a goroutine and resolves the Promise when it stops. The mesh time limit also needs the
  JS event loop to make progress.
- **No parallel speedup.** WebAssembly in the browser is single threaded. The worker pool still
  runs the eight checks "in parallel" in one cycle, one after another on one thread.
- **No Unicode normalization.** NFC needs `golang.org/x/text`; the demo keeps to the standard
  library and only trims and lowercases.
- CI builds the example with `GOOS=js GOARCH=wasm` and runs the host tests; it does not run the
  page.
