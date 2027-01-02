# Wove

A Go web framework that works like Nuxt: strong conventions, full stack, type-safe, and simple to deploy. It is not a port of Nuxt.

> **Status:** phase 2 of the [roadmap](https://github.com/gowove/framework-design/blob/main/roadmap.md): the code generator and the CLI, on top of phase 1's contract, engine and Go templates adapter. Nothing here is stable yet.

Wove is designed in [`gowove/framework-design`](https://github.com/gowove/framework-design). Every decision goes through an RFC there ([decision 0047](https://github.com/gowove/framework-design/blob/main/decisions/0047-decisions-for-code-repositories.md)).

## Layout

| Package | What it is | May depend on |
|---|---|---|
| `contract` | What a page is, what a renderer must do, and their conformance suites | the standard library |
| `engine` | The server: routing, loaders, middleware, shared values, storage, API routes | `contract` |
| `adapter/tmpl` | The Go templates adapter, with no JavaScript | `contract` |
| `framework/codegen` | The code generator: reads the app's folders and declarations, writes the registration code and TypeScript types | anything, including `golang.org/x/tools` |
| `cmd/wove` | The CLI: `wove prepare` for now | anything |
| `framework/envconfig` | The helpers the generated config loader calls to read environment variables (decision 0057) | the standard library |
| `embedded` | A read-only file system in a Go map, which the generated code fills with the view files | the standard library |
| `wovetest` | Helpers for apps' tests: build the app in memory, request pages, run loaders, call API routes, make partial reruns | `contract`, `engine` |

A test in `internal/depcheck` enforces these rules.

## Development

Go 1.25 or later; the module pins its toolchain, so `go` downloads the right version.

```sh
go test -race ./...     # tests, with the race detector
scripts/coverage.sh     # coverage per layer: 90% for contract and engine, 80% for the rest
scripts/fuzz.sh         # every fuzz target, briefly (FUZZTIME=15s)
go test -run='^$' -bench=. -benchmem ./...   # micro-benchmarks
scripts/bench-compare.sh main HEAD           # side by side against main; fails above a 10% slowdown
go test ./framework/codegen -update          # rewrite the code generator's golden files
```

CI also runs `gofmt`, `go vet`, staticcheck and govulncheck, with read-only modules, and the benchmarks: compared with the base branch on pull requests, recorded on main. Measured results and machine profiles live in [`benchmarks/`](benchmarks/) (decision 0019).

## License

[MIT](LICENSE)
