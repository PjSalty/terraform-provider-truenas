#!/usr/bin/env bash
#
# scripts/acc.sh, the canonical acceptance test runner.
#
# Runs the test pipeline in the order an operator wants to see them
# fail in: cheap checks first, then live-VM checks. Each stage exits
# non-zero on failure so the operator sees the actual fault, not a
# cascade of downstream errors.
#
# Stages:
#   1. Pre-flight (TRUENAS_URL reachable, API key works, pool exists)
#   2. Build         (catch syntax / unresolved imports)
#   3. Static checks (gofmt, go vet, golangci-lint via `make lint`)
#   4. Unit tests + 100% coverage gate (`make test`)
#   5. Static invariants (all internal/provider/*invariant*_test.go)
#   6. Full acceptance suite against the test TrueNAS (TF_ACC=1)
#
# It runs against whatever TRUENAS_URL names: your own test box, or a
# throwaway VM from scripts/testbox-vm.sh, as the Acceptance workflow does.
#
# Usage:
#   ./scripts/acc.sh                  # all stages
#   ./scripts/acc.sh --skip-acc       # stages 1-5 only (cheap; ~5min)
#   ./scripts/acc.sh --acc-only       # stage 6 only (assume rest is green)
#   ./scripts/acc.sh --resource NAME  # stage 6 limited to TestAcc${NAME}*
#   ./scripts/acc.sh --shard 0/6      # stage 6 limited to every 6th test, from the first

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(dirname "${SCRIPT_DIR}")"
# shellcheck source=lib/_env.sh
source "${SCRIPT_DIR}/lib/_env.sh"

# Argument parsing ------------------------------------------------------

SKIP_ACC=0
ACC_ONLY=0
RESOURCE=""
SHARD=""
while [ $# -gt 0 ]; do
  case "$1" in
    --skip-acc) SKIP_ACC=1; shift ;;
    --acc-only) ACC_ONLY=1; shift ;;
    --resource) RESOURCE="$2"; shift 2 ;;
    --resource=*) RESOURCE="${1#--resource=}"; shift ;;
    --shard) SHARD="$2"; shift 2 ;;
    -h|--help)
      sed -n '3,/^$/p' "$0" | sed 's/^# \?//'
      exit 0 ;;
    *) acc_die "unknown arg: $1 (try --help)" ;;
  esac
done

cd "${REPO_ROOT}"

# Always load env so even --skip-acc surfaces a missing-config error
# early. (Some stages, like the static invariants, touch test files
# that reference env vars even when TF_ACC isn't set.)
acc_load_env

# Stage 1, pre-flight --------------------------------------------------

if [ "${ACC_ONLY}" -eq 0 ] && [ "${SKIP_ACC}" -eq 0 ]; then
  acc_info "stage 1/6: preflight"
  acc_check_url
  acc_check_auth
  acc_check_pool
fi

# Stage 2, build -------------------------------------------------------

if [ "${ACC_ONLY}" -eq 0 ]; then
  acc_info "stage 2/6: go build ./..."
  go build ./...
  acc_ok "build clean"
fi

# Stage 3, static checks (lint) ----------------------------------------

if [ "${ACC_ONLY}" -eq 0 ]; then
  acc_info "stage 3/6: gofmt + go vet"
  if [ -n "$(gofmt -l . 2>/dev/null)" ]; then
    gofmt -l .
    acc_die "gofmt: files above need formatting (run: make fmt)"
  fi
  go vet ./...
  acc_ok "lint clean"
fi

# Stage 4, unit tests + tiered coverage gate --------------------------
#
# The v2.0 WS cutover changed the coverage model: the resource and
# datasource layers previously hit 100% via REST httptest mocks, but
# wsclient-based resource code can only be exercised via live WS
# fixtures (acc tests, not unit tests). So we hold the high bar on
# the low-level packages (types, validators, wsclient, redactor) and
# accept the acc suite as the canonical coverage source for the
# resource/datasource/provider layers.

if [ "${ACC_ONLY}" -eq 0 ]; then
  acc_info "stage 4/6: unit tests + tiered coverage gate"
  if ! go test -race -timeout 15m -coverprofile=coverage.out ./...; then
    acc_die "unit tests failed"
  fi

  # The floors live in scripts/coverage-gate.sh, which CI and `make test` run
  # too. They used to be transcribed here and in the workflow, with a separate
  # CI step diffing the two copies to keep them honest.
  if ! "${SCRIPT_DIR}/coverage-gate.sh" coverage.out; then
    acc_die "coverage below floor"
  fi
  local_total="$(go tool cover -func=coverage.out | awk 'END {gsub("%",""); print $NF}')"
  acc_info "total coverage: ${local_total}%"
  acc_ok "unit tests + tiered coverage green"
fi

# Stage 5, static invariants (separate so they get a clean status line)

if [ "${ACC_ONLY}" -eq 0 ]; then
  acc_info "stage 5/6: static invariants"
  if ! go test -count=1 -run 'Invariant|Test(Resources|Acceptance)' ./internal/provider/; then
    acc_die "static invariants failed"
  fi
  acc_ok "invariants clean"
fi

# Stage 6, live acceptance suite ---------------------------------------

if [ "${SKIP_ACC}" -eq 1 ]; then
  acc_info "stage 6/6: SKIPPED per --skip-acc"
  acc_ok "all selected stages passed"
  exit 0
fi

acc_info "stage 6/6: acceptance suite (TF_ACC=1), this is the slow one"

# Always re-check preflight before launching acc, credentials may have
# rotated since we started, and a 2-hour fail-on-credentials cycle is
# the worst-case operator experience this script is designed to avoid.
if [ "${ACC_ONLY}" -eq 1 ]; then
  acc_check_url
  acc_check_auth
  acc_check_pool
fi

# -p 1 is not a tuning choice. The whole suite runs against ONE appliance, and
# ten singleton config resources are exercised from both acceptance packages:
# smb_config, nfs_config, ssh_config, snmp_config, mail_config, ftp_config,
# systemdataset, network_config, ups_config and kmip_config. Left parallel, go
# test runs the two packages at once and they fight over those singletons.
# Observed 2026-08-28: TestAccSMBShare_purposePreset_25_10/TIMEMACHINE_SHARE in
# internal/resources turns aapl_extensions ON, and TestAccSMBConfigResource_update
# in internal/provider failed mid-flight with
#
#   [EINVAL] smb_update.aapl_extensions: This option must be enabled when AFP,
#   time machine, or Final Cut Pro shares are present
#
# on a tree where both had passed separately. Any of the ten can lose that race.
#
# shortcut: serialising the packages roughly doubles wall clock. If that becomes
# the constraint, the surgical version is a file lock per singleton (flock on a
# name like smb_config) so only the contended tests serialise, and the other 380
# stay parallel.
ACCEPTANCE_ARGS=(
  -v -count=1 -timeout 240m -race -p 1
)

# A shard is only safe on an appliance of its own: see the singletons above.
if [ -n "${SHARD}" ]; then
  [[ "${SHARD}" =~ ^([0-9]+)/([1-9][0-9]*)$ ]] || acc_die "--shard wants INDEX/COUNT, got '${SHARD}'"
  shard_index=${BASH_REMATCH[1]}
  shard_count=${BASH_REMATCH[2]}
  [ "${shard_index}" -lt "${shard_count}" ] || acc_die "--shard ${SHARD}: the index starts at 0"
  shard_list="$(go test -list '^TestAcc' ./internal/resources/ ./internal/datasources/ ./internal/provider/)"
  RESOURCE="$(grep '^TestAcc' <<<"${shard_list}" | sort -u \
    | awk -v n="${shard_count}" -v i="${shard_index}" '(NR - 1) % n == i { sub(/^TestAcc/, ""); print }' \
    | paste -sd'|' -)"
  [ -n "${RESOURCE}" ] || acc_die "--shard ${SHARD} selects no test"
  RESOURCE="(${RESOURCE})\$"
fi

if [ -n "${RESOURCE}" ]; then
  ACCEPTANCE_ARGS+=( -run "TestAcc${RESOURCE}" )
  acc_info "limiting acceptance run to TestAcc${RESOURCE}*"
fi

LOG="${REPO_ROOT}/acc-$(date +%Y%m%d-%H%M%S).log"
acc_info "streaming output and saving full log to ${LOG}"

set +e
# internal/provider carries 192 TestAcc functions and was NOT in this list, so
# the pipeline that calls itself the full acceptance suite never ran half of
# them. They are not dead: `make testacc` runs ./internal/... and reaches them,
# which is how the singleton race above was found. TestAccPackagesAreInAccRunner
# fails if a package with TestAcc functions goes missing from this line again.
TF_ACC=1 go test "${ACCEPTANCE_ARGS[@]}" ./internal/resources/ ./internal/datasources/ ./internal/provider/ 2>&1 | tee "${LOG}"
ACC_STATUS=${PIPESTATUS[0]}
set -e

# Per-test summary so the operator does not need to scroll the full log
acc_info "==== summary ===="
PASS_COUNT="$(grep -cE '^--- PASS: TestAcc' "${LOG}" 2>/dev/null || true)"
FAIL_COUNT="$(grep -cE '^--- FAIL: TestAcc' "${LOG}" 2>/dev/null || true)"
SKIP_COUNT="$(grep -cE '^--- SKIP: TestAcc' "${LOG}" 2>/dev/null || true)"
echo "  PASS:  ${PASS_COUNT}"
echo "  FAIL:  ${FAIL_COUNT}"
echo "  SKIP:  ${SKIP_COUNT}"
if [ "${FAIL_COUNT}" -gt 0 ]; then
  echo
  echo "  failures:"
  grep -E '^--- FAIL: TestAcc' "${LOG}" | sed 's/^/    /'
fi

# A skipped test proves nothing, so say on GitHub which ones were skipped.
if [ "${GITHUB_ACTIONS:-}" = "true" ]; then
  SKIPPED="$(grep -oE '^--- SKIP: TestAcc[A-Za-z0-9_]+' "${LOG}" | sed 's/.*: //' | paste -sd' ' - || true)"
  echo "::notice title=Acceptance::${PASS_COUNT} passed, ${FAIL_COUNT} failed, ${SKIP_COUNT} skipped. ${SKIPPED}"
fi

# On GitHub, repeat each failure as an annotation: those show up on the pull
# request and are readable without signing in, which the job log is not.
if [ "${GITHUB_ACTIONS:-}" = "true" ] && [ "${FAIL_COUNT}" -gt 0 ]; then
  go tool test2json < "${LOG}" | jq -rs '
    [.[] | select(.Test) | .Test |= split("/")[0]] | group_by(.Test)[]
    | select((.[0].Test | test("^TestAcc\\w*$")) and any(.[]; .Action == "fail"))
    | "::error title=\(.[0].Test)::" + (
        [.[].Output // empty | select(startswith("=== ") | not)] | join("")
        | .[-3000:] | gsub("%"; "%25") | gsub("\r"; "%0D") | gsub("\n"; "%0A"))'
fi

if [ "${ACC_STATUS}" -ne 0 ]; then
  acc_die "acceptance suite failed (full log: ${LOG})"
fi
acc_ok "acceptance suite green (full log: ${LOG})"
