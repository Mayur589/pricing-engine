#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."

export GOWORK=off GOPROXY=off GOFLAGS=-mod=readonly
expected_go="$(awk '$1 == "go" { print "go" $2; exit }' go.mod)"
if [[ "$(go env GOVERSION)" != "$expected_go" ]]; then
    printf 'Release checks require %s.\n' "$expected_go" >&2
    exit 1
fi

go mod verify
python3 tools/reference/oracle.py --check
go vet ./...
LC_ALL=C LANG=C TZ=UTC go test -race ./... -count=1
LC_ALL=fr_FR.UTF-8 LANG=fr_FR.UTF-8 TZ=America/New_York go test ./... -run Oracle -count=1
go test ./src/bond -run '^$' -fuzz '^FuzzParseDate$' -fuzztime=1000x -parallel=2
go test ./src/internal/cli -run '^$' -fuzz '^FuzzDecodeRequest$' -fuzztime=1000x -parallel=2

mkdir -p bin
CGO_ENABLED=0 go build -trimpath -o bin/bond-engine ./src/cmd/bond-engine
bin/bond-engine validate --calendars fixtures/v1/calendars.json --terms fixtures/v1/terms.json --market fixtures/v1/market.json
python3 tools/release/verify.py replay --engine bin/bond-engine > bin/replay.sha256
cat bin/replay.sha256
python3 tools/release/verify.py throughput
