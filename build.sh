#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT_DIR"

mkdir -p bin logs downloads

echo "[1/4] Formatting Go code..."
gofmt -w .

echo "[2/4] Tidying modules..."
go mod tidy

echo "[3/4] Running go vet and unit tests..."
go vet ./...
TEST_LDFLAGS=""
LDFLAGS="-s -w"
if [ "$(go env GOOS)" = "android" ]; then
  TEST_LDFLAGS="-checklinkname=0"
  LDFLAGS="$LDFLAGS -checklinkname=0"
fi
if [ -n "$TEST_LDFLAGS" ]; then
  go test -ldflags="$TEST_LDFLAGS" ./...
else
  go test ./...
fi

echo "[4/4] Building ANAYA MUSIC static binary..."
CGO_ENABLED=0 go build -trimpath -ldflags="$LDFLAGS" -o bin/anayamusic ./cmd/bot

echo "Build succeeded: $ROOT_DIR/bin/anayamusic"
