# 复现实验

在本目录执行。需要 Go 1.27.5、Git、Docker Linux arm64 和 cgroup v2。临时目录中的上游副本仅供编译，实验容器无网络。以下命令不修改上游或生产配置。记录列依次为节点数、路径、完整 YAML 的 SHA-256、进程内耗时和 cgroup 峰值字节数。

```sh
set -eu
work=$(mktemp -d)
git clone -q https://github.com/woyin/Script-Hub "$work/upstream"
git -C "$work/upstream" checkout -q f67b4c611fe940a61b0d8a1295a120708f466310
mkdir -p "$work/probe/internal" "$work/probe/img"
cp -R "$work/upstream/internal/subscription" "$work/probe/internal/"
cp main.go go.mod go.sum "$work/probe/"
cp img/Dockerfile "$work/probe/img/"
cd "$work/probe"
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -mod=readonly -o img/probe .
docker build -q -t stepout-probe:local img
for count in 100 1000 5000 10000; do
  for mode in native js stream; do
    for trial in 1 2 3; do
      docker run --rm --network none --cpus=1 --memory=256m --memory-swap=256m -e GOMEMLIMIT=144MiB -e GOMAXPROCS=1 stepout-probe:local "$count" "$mode"
    done
  done
done | tee results.txt
awk '{if (NF!=5 || ($1 in hash && hash[$1]!=$3)) bad=1; hash[$1]=$3; n[$1,$2]++} END {for (i in n) if(n[i]!=3) bad=1; exit (bad || NR!=36)}' results.txt
```

实验不运行 HTTP 服务器。`stream` 只修改最后的 Clash 输出方式，前面的解析、排序和 JS 仍处理完整数组。数值不应直接当作整站容量。详见[实验报告](../feasibility.md)。
