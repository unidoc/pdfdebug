#!/usr/bin/env bash
# Moves every Wails pin to one release: go.mod and go.sum, the wails3 install
# lines in both workflows, @wailsio/runtime and its lockfile entry, the README
# and CONTRIBUTING versions, and the constants in tests/wails-version-contract.
#
# Usage: scripts/bump-wails.sh vX.Y.Z
set -euo pipefail

if [[ $# -ne 1 || ! "$1" =~ ^v3\.[0-9]+\.[0-9]+$ ]]; then
  echo "usage: $0 v3.Y.Z (a release, not a nightly)" >&2
  exit 2
fi
export WAILS_VERSION="$1"
runtime="${WAILS_VERSION#v}"

# An exported CDPATH can send a relative cd to another checkout.
unset CDPATH
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# Both settings, if set in an .npmrc, change what npm writes to the lockfile.
npm_flags=(--registry=https://registry.npmjs.org/ --legacy-peer-deps=false)

# Both must exist before anything is written.
go list -m "github.com/wailsapp/wails/v3@$WAILS_VERSION" >/dev/null
npm view "@wailsio/runtime@$runtime" version "${npm_flags[@]}" | grep -qxF "$runtime" \
  || { echo "@wailsio/runtime $runtime is not on npm" >&2; exit 1; }

go get "github.com/wailsapp/wails/v3@$WAILS_VERSION"
go mod tidy
npm install --prefix frontend --save-exact "@wailsio/runtime@$runtime" "${npm_flags[@]}"

perl -pi -e 's{(cmd/wails3\@)v3\.\d+\.\d+(?:-\w+(?:\.\w+)*)?}{$1$ENV{WAILS_VERSION}}g; s{(Wails v3 CLI[^`]*`)v3[^`]+`}{$1$ENV{WAILS_VERSION}`}g' \
  .github/workflows/ci.yml .github/workflows/release.yml README.md CONTRIBUTING.md
perl -pi -e 's{^(const goWailsTarget = ")[^"]+}{$1$ENV{WAILS_VERSION}}; s{^(const runtimeTarget = ")[^"]+}{$1 . substr($ENV{WAILS_VERSION}, 1)}e' \
  tests/wails-version-contract/version_contract_test.go

(cd tests/wails-version-contract && go test -count=1 ./...)
(cd tests/open-source-docs && go test -count=1 ./...)
