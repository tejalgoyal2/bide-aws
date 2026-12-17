FUNCTIONS := ingest score api

.PHONY: build test integration parity golden fmt lint
build: ## cross-compile the Lambdas for arm64 (Graviton)
	@for f in $(FUNCTIONS); do \
	  GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -tags lambda.norpc -o dist/$$f/bootstrap ./cmd/$$f || exit 1; \
	done

test:
	go test -race ./...

integration: ## needs Docker: DynamoDB Local via Testcontainers
	go test -tags integration -count=1 ./internal/store/...

golden: ## regenerate the JavaScript golden values
	node parity/golden.mjs > testdata/golden.json

parity: ## score DATE from data/ with both scorers and compare
	./parity/run.sh data $(DATE)

fmt:
	gofmt -w . && terraform fmt -recursive infra

lint:
	go vet ./... && go run honnef.co/go/tools/cmd/staticcheck@2026.2.2 ./...
