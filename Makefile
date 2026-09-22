.PHONY: deps build test test-v lint fmt vet run-worker schedule dry-run clean fixtures

# Run this first: it resolves the dependency graph and writes go.sum.
deps:
	go mod tidy

build:
	go build ./...

test:
	go test ./...

test-v:
	go test -v ./...

# Race detection matters here: the detail cache and the Telegram dedupe map are
# both touched from concurrent activity goroutines.
test-race:
	go test -race ./...

cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

fmt:
	gofmt -s -w .

vet:
	go vet ./...

lint: fmt vet

run-worker:
	go run ./cmd/worker

schedule:
	go run ./cmd/scheduler-setup

schedule-trigger:
	go run ./cmd/scheduler-setup -trigger

schedule-delete:
	go run ./cmd/scheduler-setup -delete

# Run the worker without posting anything to Telegram.
dry-run:
	DRY_RUN=true go run ./cmd/worker

# Refresh the captured FAA samples. The synthetic fixtures are hand-written and
# are deliberately NOT overwritten by this target.
fixtures:
	curl -fsS https://tfr.faa.gov/tfrapi/exportTfrList \
		-o internal/faa/testdata/list_live.json
	@echo "Saved internal/faa/testdata/list_live.json"
	@echo "To capture a detail document:"
	@echo "  curl -fsS https://tfr.faa.gov/download/detail_6_4614.xml -o internal/faa/testdata/detail_6_4614.xml"

clean:
	rm -f coverage.out
	rm -rf bin dist
