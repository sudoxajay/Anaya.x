#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT_DIR"

if [ ! -f ".env" ]; then
  echo "ERROR: .env file not found. Copy .env.example to .env and configure your tokens."
  exit 1
fi

if ! command -v ffmpeg >/dev/null 2>&1; then
  echo "WARNING: ffmpeg not found in PATH. Voice chat playback requires ffmpeg."
fi

if [ ! -x "bin/anayamusic" ]; then
  echo "Binary not found, running build.sh..."
  ./build.sh
fi

exec ./bin/anayamusic
