#!/usr/bin/env bash
# Stepout 第15批 D10 隔离压测启动脚本。
# 仅构建并运行本次唯一命名的临时容器，不接触已有容器、宿主数据或生产。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
OUT="$ROOT/.pi-batch/stress15"
BUILD="$OUT/build"
MODE="full"
LONG_MIN=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --short) MODE="short" ;;
    --full) MODE="full" ;;
    --long) MODE="long" ;;
    --long-min)
      shift
      if [ "$#" -eq 0 ]; then
        echo "--long-min 需要秒数参数" >&2
        exit 2
      fi
      LONG_MIN="$1"
      MODE="long"
      ;;
    -h|--help)
      echo "用法: scripts/stress/run.sh [--full|--short|--long] [--long-min 秒数]"
      exit 0
      ;;
    *)
      echo "未知参数: $1" >&2
      exit 2
      ;;
  esac
  shift
done

mkdir -p "$OUT" "$BUILD"
STAMP="$(date +%Y%m%d%H%M%S)-$$"
TAG="stepout-stress15:$STAMP"
NAME="stepout-stress15-$STAMP"
ROOTFS="$BUILD/rootfs-$STAMP.tar"
ROOTDIR="$BUILD/root-$STAMP"

cleanup() {
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  docker rmi -f "$TAG" >/dev/null 2>&1 || true
  rm -f "$ROOTFS"
  rm -rf "$ROOTDIR"
}
trap cleanup EXIT

# 交叉编译当前 Go 服务；输出仅落在 .pi-batch/stress15，不修改主模块。
(
  cd "$ROOT"
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o "$BUILD/stepout" .
)

# 编译独立仅标准库压测驱动（使用 scripts/stress 下的独立 go.mod）。
(
  cd "$ROOT/scripts/stress"
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o "$BUILD/stressdriver" .
)

# 构造临时 scratch rootfs 并用 docker import 生成本地临时镜像，不拉取任何外部镜像。
mkdir -p "$ROOTDIR"
cp "$BUILD/stepout" "$BUILD/stressdriver" "$ROOTDIR/"
tar -C "$ROOTDIR" -cf "$ROOTFS" stepout stressdriver
docker import "$ROOTFS" "$TAG" >/dev/null

DRIVER_ARGS=(/stressdriver -service /stepout -data-dir /data -report /reports/report.json -summary /reports/summary.md -service-log /reports/service.log)
if [ "$MODE" = "short" ]; then
  DRIVER_ARGS+=(-short)
fi
if [ "$MODE" = "long" ]; then
  DRIVER_ARGS+=(-long)
  if [ -n "$LONG_MIN" ]; then
    DRIVER_ARGS+=(-long-min "${LONG_MIN}s")
  fi
fi

set +e
docker run --rm --name "$NAME" \
  --network none --cpus 1 --memory 256m --memory-swap 256m \
  -v "$OUT:/reports" \
  "$TAG" "${DRIVER_ARGS[@]}" 2>&1 | tee "$OUT/run.log"
STATUS=${PIPESTATUS[0]}
set -e

echo "压测容器退出码: $STATUS"
exit "$STATUS"
