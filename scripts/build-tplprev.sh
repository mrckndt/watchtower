#!/bin/bash
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

ROOT="$(go env GOROOT)"
if [ -f "$ROOT/lib/wasm/wasm_exec.js" ]; then
    cp "$ROOT/lib/wasm/wasm_exec.js" ./docs/assets/
elif [ -f "$ROOT/misc/wasm/wasm_exec.js" ]; then
    cp "$ROOT/misc/wasm/wasm_exec.js" ./docs/assets/
else
    echo "wasm_exec.js not found under $ROOT" >&2
    exit 1
fi

GOARCH=wasm GOOS=js go build -o ./docs/assets/tplprev.wasm ./tplprev
