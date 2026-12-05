.PHONY: build web backend test test-go test-web dev-backend dev-web docker clean

build: web backend

web:
	cd web && npm ci && npm run build
	rm -rf server/router/frontend/dist/assets server/router/frontend/dist/index.html server/router/frontend/dist/favicon.svg
	cp -R web/dist/. server/router/frontend/dist/

backend:
	CGO_ENABLED=0 go build -trimpath -o beaconcal ./bin/beaconcal

test: test-go test-web

test-go:
	go vet ./...
	go test ./...

test-web:
	cd web && npm run typecheck && npm test

# Run the API on :8081 (needs BEACONCAL_ENCRYPTION_KEY etc. in the environment).
dev-backend:
	go run ./bin/beaconcal

# Vite dev server on :5173, proxying /api to :8081.
dev-web:
	cd web && npm run dev

docker:
	docker compose up --build -d

clean:
	rm -rf beaconcal web/dist
	find server/router/frontend/dist -mindepth 1 ! -name .gitkeep -exec rm -rf {} +
