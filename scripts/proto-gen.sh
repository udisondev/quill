#!/usr/bin/env bash
set -euo pipefail

PROTO_DIR="proto"
OUT_DIR="pkg/proto"

mkdir -p "$OUT_DIR"

find "$PROTO_DIR" -name "*.proto" | while read -r proto_file; do
    protoc \
        --proto_path="$PROTO_DIR" \
        --go_out="$OUT_DIR" \
        --go_opt=paths=source_relative \
        "$proto_file"
done

echo "✓ Proto generated: $OUT_DIR"
