# scripts/

Acceptance test runner for the TrueNAS provider. It runs against a test
TrueNAS of your own, or against a throwaway VM it can build for you (see
[A throwaway test box](#a-throwaway-test-box)). GitHub's runners use the same
scripts on pull requests that touch the code.

## One-time setup

```sh
cp .envrc.example .envrc.local
$EDITOR .envrc.local            # fill in TRUENAS_URL + TRUENAS_API_KEY
source .envrc.local             # or use direnv: `direnv allow`
```

The `.envrc.local` file is gitignored. Fetch the API key from your
secret store at shell-startup time rather than hardcoding it; the
template has the SOPS one-liner.

## The five-second sanity check

```sh
./scripts/acc-preflight.sh
```

Verifies the test TrueNAS is reachable, the API key works, and the
test pool exists. No state changes; safe to run any time. Use this
when triaging a "the suite is failing every test" report.

## The full local run

```sh
./scripts/acc.sh
# or: make acc
```

Runs the full six-stage pipeline:

| # | Stage | Cost | What it catches |
|---|---|---|---|
| 1 | Pre-flight | ~5s | Bad URL, expired API key, missing pool |
| 2 | `go build ./...` | ~5s | Syntax / unresolved imports |
| 3 | `gofmt -l` + `go vet` | ~5s | Format drift, vet warnings |
| 4 | Unit tests + tiered coverage gate | ~7m | Logic bugs in non-acc code |
| 5 | Static invariants | ~1s | Missing PreCheck / CheckDestroy / ImportState / Read-on-404 |
| 6 | Live acceptance suite (TF_ACC=1) | ~30-90m | Wire-format drift, real resource lifecycle bugs |

Each stage exits non-zero on failure with a clear message, so you see
the actual fault, not a cascade of downstream errors.

The acceptance stage streams to stdout AND saves to
`acc-YYYYMMDD-HHMMSS.log` so you can grep through a failed run after
the fact. A per-test PASS / FAIL / SKIP summary is printed at the
bottom regardless of overall outcome.

## Faster iteration loops

```sh
# Cheap (~5min): everything except the live suite
./scripts/acc.sh --skip-acc

# Just the live suite (assumes cheap stages already passed)
./scripts/acc.sh --acc-only

# Single resource
./scripts/acc.sh --resource Dataset             # → TestAccDataset*
./scripts/acc.sh --resource Certificate         # → TestAccCertificate*
./scripts/acc.sh --resource 'Dataset|Zvol'      # → both

# Just the out-of-band-delete recovery tests
./scripts/acc-disappears.sh
```

## Pre-tag checklist

Before tagging a release, dispatch the live acceptance workflow on `main`
and wait for it to pass:

```sh
gh workflow run acceptance.yml --repo PjSalty/terraform-provider-truenas --ref main
```

The workflow reads TrueNAS's update metadata and builds a throwaway VM for
the newest stable release on every fully supported line (currently 25.10
and 27.0), so a new patch release needs no edit here. A green run means
every shard passed on each of those boxes. The weekly schedule runs the
same check even when the provider has not changed.

For one local box, `./scripts/acc.sh` still runs the full six-stage
pipeline:

```sh
./scripts/acc.sh
```

## Safety rail: never against production

The acceptance suite creates and destroys real resources. Pointing
it at a production TrueNAS by accident would orphan acc-test
fixtures at best and destroy real data at worst. The runner enforces
a denylist at three layers so a typo cannot get you there:

1. **`.envrc.example`**, `TRUENAS_URL` defaults to an empty string,
   not the production hostname. You have to consciously set it to
   your test instance.
2. **`scripts/lib/_env.sh`**, `acc_assert_not_prod` runs as part of
   the env-load phase. If `TRUENAS_URL`'s hostname is in
   `TRUENAS_PROD_DENY` (default: the homelab prod TrueNAS), the
   pipeline refuses to start.
3. **`internal/acctest/acctest.Client()`**, same check, in Go. Any
   `_disappears` helper that goes through the framework hits this
   before constructing a real client, so even running `go test`
   directly without the shell runner cannot bypass the guard.

To intentionally target a host in the deny list (you should
basically never do this), export `TRUENAS_PROD_DENY=""` explicitly
and re-run. The denylist is comma-separated; add more prod hosts
in your `.envrc.local` if you have multiple.

## What the runner does NOT do

- It does not push anything anywhere.
- It does not modify your test TrueNAS outside the resources the
  acceptance suite explicitly creates and tears down. The sweeper
  (`go test -sweep=all`) cleans up any fixtures the suite leaks on
  failure; run it manually before re-running the suite if a previous
  run left state behind.
- It does not run against production. Pre-flight does a `system.info`
  call but no mutating endpoints. Pointing this at prod by mistake
  is still bad practice but cannot cause writes during the pre-flight
  stage.

## Multi-version matrix

`./scripts/acc-matrix.sh` runs the live acceptance suite against every
test TrueNAS that has a populated env file:

| Env file | Version under test |
| --- | --- |
| `.envrc.local` | primary (currently SCALE 25.10) |
| `.envrc.local-25-04` | SCALE 25.04, the v2.0 minimum |
| `.envrc.local-26-beta` | 27.0 BETA, forward compatibility |

Each leg exports `ACC_ENV_FILE` so `acc.sh`'s env loader sources the
right file (without it, `.envrc.local` would clobber the leg's
TRUENAS_URL and every leg would silently re-test the primary VM).
Per-leg logs land in `logs/acc-matrix-<version>-<timestamp>.log`.

## A throwaway test box

No TrueNAS to test against? On Linux with KVM, this builds one and runs the
suite on it:

```sh
./scripts/testbox-vm.sh image 27.0.1 ~/testbox   # once per version
./scripts/testbox-vm.sh start ~/testbox          # a fresh copy

export TRUENAS_URL=https://127.0.0.1:8443
export TRUENAS_API_KEY="$(cat ~/testbox/api-key)"
export TRUENAS_INSECURE_SKIP_VERIFY=true TRUENAS_TEST_POOL=test
export TRUENAS_TEST_POOL_DISKS=spare1,spare2 TRUENAS_TEST_APPS=1
export TRUENAS_TEST_IFACE=52:54:00:00:00:02
./scripts/acc.sh --acc-only

./scripts/testbox-vm.sh stop ~/testbox
```

It needs `qemu-system-x86_64`, `qemu-img`, `socat`, Go and 8 GiB of free
memory. `image` resolves the release and its SHA-256 from TrueNAS's update
metadata (`cmd/testbox resolve`), downloads the installer, checks its SHA-256
and installs TrueNAS through the installer's own JSON-RPC API, so nothing is
typed on a console. `start` works on overlays, so each run begins from the same
fresh install, and adds two empty disks for the pool tests, a network card
without a way out for the interface tests and an emulated USB tablet to pass on
to VMs and containers. The box listens on loopback only.

`.github/workflows/acceptance.yml` does the same on GitHub's runners and runs
every fully supported TrueNAS line at its newest stable release (discovered
from upstream metadata), split over six boxes per version with `acc.sh --shard`.

## Upstream API drift

```sh
make api-drift          # or ./scripts/api-drift.sh
```

Reports JSON-RPC methods this provider calls that a **newer TrueNAS API
version removes**. Read-only, needs network but no TrueNAS: it clones
upstream's versioned API model definitions to a temp dir and diffs them.

This exists because nothing else can see that class of breakage. The code
still compiles, the unit tests use fakes, and no live TrueNAS runs in CI,
so a method going away upstream is invisible until someone tries it on a
real box. `service.start` and `service.stop` were marked
`removed_in="v27.04"` back in 25.10.0 and went `@private` in 27.0, and
this repo kept calling them until it was found by hand.

It reports **removals between adjacent API versions**, not "method missing
from version X". Plain absence is noise: the `service.*` namespace simply
was not modelled before 25.10.0, so every service method would look
missing on 25.04.

A method that is deliberately still called behind a version guard goes in
`scripts/api-drift-allow.txt` with a reason. Only allowlist a call the
provider has actually guarded; an unguarded entry is a bug waiting to ship.

Runs in CI on the same weekly schedule as `govulncheck`, for the same
reason: the change lands upstream against an unchanged codebase here, so a
push-triggered run alone would never catch it.
