.PHONY: web build dev test
web:            ## build the Next.js UI and stage it for embedding
	cd web && npm ci && npm run build
	rm -rf internal/ui/dist && cp -r web/out internal/ui/dist
build: web      ## single binary with the UI inside
	go build -o bin/tf-importium ./cmd/tf-importium
dev:            ## Go API on :47600 + Next dev server on :3000 (hot reload)
	@echo "terminal 1: TF_IMPORTIUM_DEV_ORIGIN=http://localhost:3000 bin/tf-importium ui --no-open --port 47600"
	@echo "terminal 2: cd web && npm run dev   (open http://localhost:3000)"
test:
	go test ./...
