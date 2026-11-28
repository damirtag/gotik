SDK := @gotik/sdk
OUT := $(CURDIR)/dist
.PHONY: check api-check api-test api-build api-run sdk-build sdk-test sdk-pack contract-check integration bench docker
check: api-check sdk-test contract-check integration

api-test:
	cd apps/api && go test ./...

api-check:
	cd apps/api && test -z "$$(gofmt -l cmd internal)"
	cd apps/api && go mod tidy -diff
	cd apps/api && go vet ./...
	cd apps/api && go test -race ./...
	$(MAKE) api-build

api-build:
	mkdir -p "$(OUT)"
	cd apps/api && go build -trimpath -o "$(OUT)/gotik" ./cmd/api

api-run:
	cd apps/api && go run ./cmd/api

sdk-build:
	pnpm --filter $(SDK) build

sdk-test:
	pnpm --filter $(SDK) test

sdk-pack: sdk-build
	mkdir -p "$(OUT)"
	cd packages/sdk && pnpm pack --pack-destination "$(OUT)"

contract-check:
	@tmp=$$(mktemp) && trap 'rm -f "$$tmp"' EXIT && pnpm --filter $(SDK) exec openapi-typescript ../../docs/openapi.json -o "$$tmp" && cmp "$$tmp" packages/sdk/src/schema.ts

integration: sdk-build
	cd apps/api && SDK_INTEGRATION=1 go test -count=1 -run '^TestSessionDelivery$$' -v ./internal/httpapi

bench:
	cd apps/api && go test -run '^$$' -bench 'Benchmark(Parse|StreamVideo|PostHTTP)$$' -benchmem ./internal/tiktok ./internal/delivery ./internal/httpapi

docker:
	docker build -t gotik:local ./apps/api

.PHONY: live
live: sdk-build
	cd apps/api && GOTIK_APPROVED_LIVE=1 go test -count=1 -run '^TestApprovedWebDelivery$$' -v ./internal/httpapi

.PHONY: run build test vet race lint fmt
run: api-run
build: api-build sdk-build
test: api-test sdk-test integration
vet:
	cd apps/api && go vet ./...
race:
	cd apps/api && go test -race ./...
lint:
	cd apps/api && golangci-lint run
fmt:
	cd apps/api && golangci-lint fmt
