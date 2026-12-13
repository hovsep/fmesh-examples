.PHONY: wasm serve clean

# wasm_exec.js must match the Go version that builds main.wasm, so it is
# copied from that Go installation, not committed.
wasm: ## Build main.wasm and copy wasm_exec.js next to it
	cp "$$(go env GOROOT)/lib/wasm/wasm_exec.js" .
	GOOS=js GOARCH=wasm go build -ldflags="-s -w" -o main.wasm .

serve: wasm ## Build, then serve this directory on http://localhost:8080
	python3 -m http.server 8080

clean: ## Delete the build outputs
	rm -f main.wasm wasm_exec.js
