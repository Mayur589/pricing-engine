GO ?= go
DOCKER ?= docker
IMAGE ?= yubi-bond-pricing:local
FIXTURES := fixtures/v1
DATASET_FLAGS := --calendars $(FIXTURES)/calendars.json --terms $(FIXTURES)/terms.json --market $(FIXTURES)/market.json

export GOWORK := off
export GOPROXY := off

.PHONY: run build test check-toolchain docker-run

run: build
	@./bin/bond-engine batch $(DATASET_FLAGS) --input $(FIXTURES)/requests.jsonl --workers 4

build: check-toolchain
	@mkdir -p bin
	@CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -buildvcs=false -o bin/bond-engine ./src/cmd/bond-engine

test: check-toolchain
	@$(GO) test -mod=vendor -race ./... -count=1

check-toolchain:
	@expected=$$(awk '$$1 == "go" { print "go" $$2; exit }' go.mod); \
	actual=$$($(GO) env GOVERSION) && test "$$actual" = "$$expected" || \
	{ printf 'Use %s for this build.\n' "$$expected" >&2; exit 1; }

docker-run:
	@$(DOCKER) build --network none -t $(IMAGE) . >&2
	@$(DOCKER) run --rm --network none $(IMAGE)
