#!/bin/sh
set -eu

mkdir -p cloudflare/.build
goroot="$(go env GOROOT)"
wasm_exec="$goroot/lib/wasm/wasm_exec.js"
if [ ! -f "$wasm_exec" ]; then
    wasm_exec="$goroot/misc/wasm/wasm_exec.js"
fi
cp "$wasm_exec" cloudflare/.build/wasm_exec.js
GOOS=js GOARCH=wasm CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o cloudflare/.build/trendio.wasm .
