#!/usr/bin/env bash
set -euo pipefail

PROTO_DIR="proto"

mkdir -p pkg/core/proto/v1

# Core proto → pkg/core/proto/v1/
# Используем module path для правильного размещения
protoc \
    --proto_path="$PROTO_DIR" \
    --go_out=. \
    --go_opt=module=github.com/quill-im/quill \
    "$PROTO_DIR"/core/v1/*.proto

echo "Proto generated: pkg/core/proto/v1/"
