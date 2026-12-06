VERSION ?= 0.1.0

.PHONY: web build test dev clean docker

web:
	cd web && npm ci && npm run build

build: web
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o bin/blaco ./cmd/blaco

test: web
	go test -v -race ./...

dev:
	@echo "Run Go backend on :8788 and Vite dev server on :5173"
	CGO_ENABLED=0 go run ./cmd/blaco -addr :8788

docker:
	docker build --build-arg VERSION=$(VERSION) -t blaco:local .

clean:
	rm -rf bin web/dist
