<!-- One feature or fix per PR. Squash-merged. Do not tag or release. -->

### What changes

### Why

### Gates

- [ ] `make fmt vet test` is green (gofmt clean, vet clean, all packages pass)
- [ ] logic change has tests; parser changes cover the `*Detail` derivation trail
- [ ] text and `--json` output of status/explain stay in sync (tests guard it)
- [ ] no credential or secret reaches stdout/journal (`config.RedactCred` for endpoint strings)
- [ ] user-visible behaviour change is reflected in README
- [ ] install/patch/hook change: `scripts/trixie-smoke.sh` ends with `ALL-TRIXIE-CHECKS-PASSED`
