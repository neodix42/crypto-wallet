#!/bin/sh
# Public catalogue and dry quote only, using a published disposable BIP39 address.
set -eu
if [ "$#" -lt 1 ] || [ "$#" -gt 2 ] || [ "$1" != "--read-only" ]; then
  echo 'Usage: scripts/oneclick-read-smoke.sh --read-only [eth-base-usdc|ton-usdt-arb-usdc|near-arb]' >&2
  exit 2
fi
script_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$script_root"
smoke_case=${2:-eth-base-usdc}
case "$smoke_case" in eth-base-usdc|ton-usdt-arb-usdc|near-arb) ;; *) echo 'Unknown fixed read-only smoke case' >&2;exit 2;; esac
CRYPTOWALLET_ONECLICK_PUBLIC_READ_CASE="$smoke_case" CRYPTOWALLET_ONECLICK_PUBLIC_READ_SMOKE=1 ./scripts/with-toolchain.sh go test -v ./internal/intents/oneclick -run '^TestOneClickPublicReadOnlySmoke$' -count=1
