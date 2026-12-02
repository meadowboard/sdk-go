GO ?= go

.PHONY: all specs generate check-generated test vet lint

all: vet test

## specs: download specs/ at the ref pinned in SPECS_VERSION into .specs/
specs:
	./scripts/fetch-specs.sh

## generate: regenerate meadowboard/gen from the pinned specs
generate: specs
	cd tools && $(GO) tool oapi-codegen -config ../meadowboard/gen/oapi-codegen.yaml ../.specs/openapi/v1.yaml
	cd tools && $(GO) run ./genmutations ../.specs/openapi/v1.yaml ../mutations/typed.gen.go
	cd tools && $(GO) run ./genevents ../.specs/openapi/v1.yaml ../events/payloads.gen.go
	mkdir -p webhooks/testdata
	cp .specs/webhooks/test-vectors.json webhooks/testdata/test-vectors.json
	$(GO) mod tidy

## check-generated: fail if the generated code is out of date
check-generated: generate
	git diff --exit-code -- meadowboard/gen mutations/typed.gen.go events/payloads.gen.go webhooks/testdata go.mod go.sum

test:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

## lint: run staticcheck (pinned in tools/go.mod) and fail on unformatted files
lint:
	$(GO) tool -modfile=tools/go.mod staticcheck ./...
	@test -z "$$(gofmt -l . | tee /dev/stderr)"
