.PHONY: build test vet check clean frontend frontend-check frontend-build-tests frontend-test dev dev-build dev-stop dev-setup

.DEFAULT_GOAL := build

PYTHON ?= python3

dev:
	PYTHON="$(PYTHON)" bash scripts/dev.sh run

dev-build:
	PYTHON="$(PYTHON)" bash scripts/dev.sh build

dev-stop:
	PYTHON="$(PYTHON)" bash scripts/dev.sh stop

dev-setup:
	PYTHON="$(PYTHON)" bash scripts/dev.sh setup

# Explicit regeneration; normal build/test must reject stale generated assets.
frontend:
	$(PYTHON) scripts/build_frontend.py

frontend-check:
	$(PYTHON) scripts/build_frontend.py --check

frontend-build-tests: frontend-check
	$(PYTHON) -m unittest discover -s tests -p test_build_frontend.py

frontend-test: frontend-build-tests
	node --check internal/webpanel/assets/app.js
	node --test tests/frontend/*.test.cjs

build: frontend-check
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/market-watch ./cmd/market-watch

test: frontend-build-tests
	go test ./...

vet:
	go vet ./...

check: build
	./bin/market-watch --config config.example.yaml --check

clean:
	go clean
