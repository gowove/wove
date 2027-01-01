# Reference app, phase 1 pages: Nuxt against Wove (local)

**Local result** (decision 0019): indicative only; never used for budgets.

- **Date:** 2027-01-01
- **Machine profile:** [claude-cloud-container-2027-01](../../machines/claude-cloud-container-2027-01.md)
- **What:** the k6 load test from `gowove/reference-tests` (`load/pages.js`), phase 1 pages (home, all countries, one country), 3 rounds of 20 s at 20 virtual users, alternating Nuxt and Wove side by side (decision 0016).
- **Caching:** off on both sides (decision 0017): the Nuxt app built without its route rules; Wove has no caching until phase 3.
- **Nuxt:** `gowove/reference-nuxt` at `693278c`, production build, `node .output/server/index.mjs`.
- **Wove:** the phase 1 reference app (hand-wired, Go templates adapter) on `gowove/wove` at `456f97b`, `go build`.
- **Countries API:** `gowove/reference-tests` at `69d5c61`, on the same machine.

| App | Requests/s | p50 | p95 | p99 | Peak memory |
| --- | --- | --- | --- | --- | --- |
| Nuxt | 562 (527–573) | 35.7 ms | 59.6 ms (59.2–64.6) | 71.5 ms | 227 MB (225–228) |
| Wove | 1,286 (1,246–1,291) | 13.4 ms | 39.7 ms (39.3–40.7) | 52.1 ms | 22 MB (22–22) |

**Wove against Nuxt:** throughput 2.29×, p95 0.67×, memory 0.10×.

Notes:
- The Wove app calls the countries API twice per country page, because loaders can't use each other's results; Nuxt's neighbours request waits for the country instead.
- The same app measured against itself on this machine varies by about 5%.
- Other measurements on this profile: the Wove binary starts and answers its first request in about 8 ms, and is 14.7 MB (10.1 MB stripped). Matching a static route takes about 13 ns with no allocations.

Raw k6 summaries: `round-N-A.json` (Nuxt), `round-N-B.json` (Wove), `summary.json`.
