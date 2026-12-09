OPENAPI_SPEC := contracts/openapi/trip-service.openapi.yaml
OUTPUT_FILE  := internal/generated/api.gen.go
PROTO_FILES  := contracts/proto/trip/v1/trip_service.proto contracts/proto/push/v1/push.proto
PROTOC_GEN_GO := $(shell go tool -n protoc-gen-go)
PROTOC_GEN_GO_GRPC := $(shell go tool -n protoc-gen-go-grpc)

ifneq (,$(wildcard .env))
include .env
export
endif

.PHONY: generate
generate:
	@mkdir -p internal/generated
	go tool oapi-codegen \
		-generate types,chi-server \
		-package api \
		-o $(OUTPUT_FILE) \
		$(OPENAPI_SPEC)
	protoc \
		--plugin=protoc-gen-go=$(PROTOC_GEN_GO) \
		--plugin=protoc-gen-go-grpc=$(PROTOC_GEN_GO_GRPC) \
		--go_out=internal/generated --go_opt=paths=source_relative \
		--go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
		-I contracts/proto \
		$(PROTO_FILES)
	go generate ./...

.PHONY: clean-generated
clean-generated:
	rm -f $(OUTPUT_FILE)

.PHONY: migrate
migrate:
	go tool goose -dir ./migrations postgres "$(DATABASE_URL)" up

.PHONY: migrate-down
migrate-down:
	go tool goose -dir ./migrations postgres "$(DATABASE_URL)" down

.PHONY: run
run:
	go run ./cmd/service

.PHONY: test
test:
	go test -race -count=1 -coverprofile=coverage.out \
		./internal/domain/... ./internal/usecase/... ./internal/http/... \
		./internal/grpc/... ./internal/consumer/... ./internal/messaging/... \
		./internal/worker/... ./internal/gateway/...
	@go tool cover -func=coverage.out | awk '/total:/ {print "coverage:", $$3}'
	@go test -race -count=1 -coverprofile=coverage-du.out \
		./internal/domain/... ./internal/usecase/...
	@go tool cover -func=coverage-du.out | awk '/total:/ {print "coverage domain+usecase:", $$3}'

.PHONY: test-integration
test-integration:
	go test -race -count=1 -tags=integration ./internal/repository/... ./internal/consumer/...

.PHONY: lint
lint:
	golangci-lint run ./...
