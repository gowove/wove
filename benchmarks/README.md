# Benchmarks

Measured results and the machines they were measured on (decision 0019).

- `machines/`: one profile per setup. Any change to the setup means a new profile; old profiles are never edited.
- `results/`: one folder per run, with the raw output (k6 JSON, `go test -bench` text) and a `summary.md` that names its machine profile.

Results are only compared within one profile. Results from a local machine are labelled **local**: they never block a change and are never used for budgets, only to follow trends and double-check CI (decision 0019).
