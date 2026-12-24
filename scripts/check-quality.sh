#!/usr/bin/env bash
# Stepout 质量门禁：类型检查、竞态测试、覆盖率与质量基线校验。
set -euo pipefail

cd "$(dirname "$0")/.."

echo "==> go vet ./..."
go vet ./...

echo "==> go test -race ./..."
go test -race ./...

echo "==> go test -coverprofile=/tmp/stepout.cover ./..."
go test -coverprofile=/tmp/stepout.cover ./...

echo "==> quality gate"
go run ./internal/quality -baseline docs/quality-baseline.json -cover /tmp/stepout.cover
