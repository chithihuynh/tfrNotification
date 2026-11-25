.PHONY: deps build test test-v lint fmt vet run-worker schedule dry-run clean fixtures env-check

# Load .env if present, so `make run-worker` picks up the credentials the README
# tells you to put there. Go does not read .env on its own, and docker-compose's
# env_file only covers the container.
#
# Note the precedence, because it is the opposite of what you would guess. An
# `include`d file is a set of MAKEFILE assignments, and those beat the
# environment. So `POLL_INTERVAL=10m make schedule` is silently ignored for any
# variable .env also sets, and so is `FILTER_MODE=state make dry-run` whenever
# .env sets FILTER_MODE (env.example does).
#
# To override something .env defines, pass it as a make command-line variable,
# which is higher precedence than both:
#
#	make schedule POLL_INTERVAL=10m
#	make dry-run FILTER_MODE=state
ifneq (,$(wildcard .env))
include .env
export
endif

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

# Report whether credentials are actually visible, without printing them.
env-check:
	@if [ -f .env ]; then echo ".env found"; else echo ".env MISSING (cp env.example .env)"; fi
	@if [ -n "$(TELEGRAM_BOT_TOKEN)" ]; then \
		echo "TELEGRAM_BOT_TOKEN is set (len $$(printf %s "$(TELEGRAM_BOT_TOKEN)" | wc -c))"; \
	else echo "TELEGRAM_BOT_TOKEN is EMPTY"; fi
	@if [ -n "$(TELEGRAM_CHANNEL_ID)" ]; then \
		echo "TELEGRAM_CHANNEL_ID = $(TELEGRAM_CHANNEL_ID)"; \
	else echo "TELEGRAM_CHANNEL_ID is EMPTY"; fi
	@# Catch an un-edited copy of env.example before Telegram answers with a 401.
	@if [ "$(TELEGRAM_BOT_TOKEN)" = "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11" ]; then \
		echo "  !! TELEGRAM_BOT_TOKEN is still the env.example placeholder"; fi
	@if [ "$(TELEGRAM_CHANNEL_ID)" = "-1001234567890" ]; then \
		echo "  !! TELEGRAM_CHANNEL_ID is still the env.example placeholder"; fi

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
