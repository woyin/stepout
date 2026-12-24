// 命令 stressdriver 在隔离容器内启动 Stepout 服务并执行可复跑的合成压测。
// 仅使用 Go 标准库，不访问外网，仅通过回环访问服务与本地 mock 源。
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// 压测运行参数。
type options struct {
	service       string
	dataDir       string
	reportPath    string
	summaryPath   string
	serviceLog    string
	port          int
	short         bool
	long          bool
	longMin       time.Duration
	sustained     int
	cgroupRoot    string
	requireCgroup bool
	deadline      time.Duration
	backupTmp     string
}

// 请求耗时统计。
type latencyStats struct {
	MinMs float64 `json:"minMs"`
	P50Ms float64 `json:"p50Ms"`
	P95Ms float64 `json:"p95Ms"`
	MaxMs float64 `json:"maxMs"`
	AvgMs float64 `json:"avgMs"`
}

// 单项检查结果。
type checkResult struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail,omitempty"`
}

// 单个压测场景的聚合结果。
type scenarioResult struct {
	Name         string         `json:"name"`
	Category     string         `json:"category"`
	NodeCount    int            `json:"nodeCount,omitempty"`
	Requests     int            `json:"requests"`
	StatusCounts map[string]int `json:"statusCounts"`
	LatencyMs    latencyStats   `json:"latencyMs"`
	Cold         *phaseReport   `json:"cold,omitempty"`
	Hot          *phaseReport   `json:"hot,omitempty"`
	Checks       []checkResult  `json:"checks"`
	Passed       bool           `json:"passed"`
	Note         string         `json:"note,omitempty"`
	durations    []float64
}

// cgroup v2 指标快照。
type cgroupReport struct {
	Root                   string           `json:"root"`
	Present                bool             `json:"present"`
	MemoryMaxBytes         *int64           `json:"memoryMaxBytes,omitempty"`
	MemoryPeakBytes        *int64           `json:"memoryPeakBytes,omitempty"`
	MemoryCurrentBytes     *int64           `json:"memoryCurrentBytes,omitempty"`
	MemorySwapMaxBytes     *int64           `json:"memorySwapMaxBytes,omitempty"`
	MemorySwapCurrentBytes *int64           `json:"memorySwapCurrentBytes,omitempty"`
	CPUMax                 string           `json:"cpuMax,omitempty"`
	CPUStat                map[string]int64 `json:"cpuStat,omitempty"`
	MemoryEventsBefore     map[string]int64 `json:"memoryEventsBefore,omitempty"`
	MemoryEventsAfter      map[string]int64 `json:"memoryEventsAfter,omitempty"`
	MemoryEventsDelta      map[string]int64 `json:"memoryEventsDelta,omitempty"`
	OOMKillsDelta          int64            `json:"oomKillsDelta"`
	SampledCurrentMaxBytes int64            `json:"sampledCurrentMaxBytes"`
	SwapMaxZero            bool             `json:"swapMaxZero"`
}

// 服务进程与负载驱动的内存指标（来自 /proc，非 Go 堆指标）。
type procReport struct {
	ServicePID          int   `json:"servicePid"`
	ServiceVmHWMKB      int64 `json:"serviceVmHwmKb"`
	ServiceVmRSSKB      int64 `json:"serviceVmRssKb"`
	ServiceSampledRSSKB int64 `json:"serviceSampledMaxRssKb"`
	DriverVmHWMKB       int64 `json:"driverVmHwmKb"`
	DriverVmRSSKB       int64 `json:"driverVmRssKb"`
}

// /data 目录磁盘增量。
type diskReport struct {
	DataDir      string `json:"dataDir"`
	BytesBefore  int64  `json:"bytesBefore"`
	BytesAfter   int64  `json:"bytesAfter"`
	DeltaBytes   int64  `json:"deltaBytes"`
	FilesBefore  int    `json:"filesBefore"`
	FilesAfter   int    `json:"filesAfter"`
	FSTotalBytes int64  `json:"fsTotalBytes"`
	FSFreeBefore int64  `json:"fsFreeBefore"`
	FSFreeAfter  int64  `json:"fsFreeAfter"`
}

// 机器可读的完整压测报告。
type report struct {
	Schema              string            `json:"schema"`
	Mode                string            `json:"mode"`
	GoVersion           string            `json:"goVersion"`
	StartedAt           string            `json:"startedAt"`
	DurationMs          float64           `json:"durationMs"`
	Environment         map[string]string `json:"environment"`
	Cgroup              cgroupReport      `json:"cgroup"`
	Processes           procReport        `json:"processes"`
	Disk                diskReport        `json:"disk"`
	Long                *longReport       `json:"longRun,omitempty"`
	Scenarios           []scenarioResult  `json:"scenarios"`
	OverallStatusCounts map[string]int    `json:"overallStatusCounts"`
	Checks              []checkResult     `json:"checks"`
	Passed              bool              `json:"passed"`
	Failures            []string          `json:"failures"`
	Gaps                []string          `json:"gaps"`
}

// 创建资源后的响应摘要。
type createdResource struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// 创建订阅时发送的 Spec 子集。
type specPayload struct {
	Name    string         `json:"name"`
	Source  string         `json:"source"`
	Content string         `json:"content,omitempty"`
	URLs    []string       `json:"urls,omitempty"`
	Script  string         `json:"script,omitempty"`
	Refresh map[string]any `json:"refresh,omitempty"`
}

// 流式响应的汇总信息。
type streamResult struct {
	Status      int
	Bytes       int64
	Count       int64
	Cache       string
	RetryAfter  string
	ContentType string
	Duration    time.Duration
	Header      http.Header
}

// 管理 API 的最小客户端。
type apiClient struct {
	base string
	key  string
	http *http.Client
}

// 压测执行器，串行创建资源并运行各场景。
type runner struct {
	ctx              context.Context
	api              *apiClient
	short            bool
	long             bool
	longMin          time.Duration
	pid              int
	dataDir          string
	cgroupRoot       string
	mock             *mockSource
	created          int
	resources        map[int]createdResource
	backupTmp        string
	sustained        int
	sustainedRecords []streamResult
	longReport       *longReport
}

func main() {
	opt := parseFlags()
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	if err := os.MkdirAll(filepath.Join(opt.dataDir, "cache"), 0700); err != nil {
		log.Fatalf("创建缓存目录失败: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(opt.dataDir, "manager"), 0700); err != nil {
		log.Fatalf("创建管理数据目录失败: %v", err)
	}
	code := run(opt)
	os.Exit(code)
}

// parseFlags 解析命令行参数。
func parseFlags() options {
	var opt options
	flag.StringVar(&opt.service, "service", "/stepout", "Stepout 服务二进制路径")
	flag.StringVar(&opt.dataDir, "data-dir", "/data", "容器内数据目录")
	flag.StringVar(&opt.reportPath, "report", "/reports/report.json", "JSON 报告路径")
	flag.StringVar(&opt.summaryPath, "summary", "/reports/summary.md", "中文摘要路径")
	flag.StringVar(&opt.serviceLog, "service-log", "/reports/service.log", "服务日志路径")
	flag.IntVar(&opt.port, "port", 9100, "服务监听端口")
	flag.BoolVar(&opt.short, "short", false, "短模式：缩减节点规模与循环次数")
	flag.IntVar(&opt.sustained, "sustained", 0, "持续循环次数，0 使用默认值")
	flag.StringVar(&opt.cgroupRoot, "cgroup-root", "/sys/fs/cgroup", "cgroup v2 挂载根")
	flag.BoolVar(&opt.requireCgroup, "require-cgroup", true, "缺少 cgroup 指标时判失败")
	flag.DurationVar(&opt.deadline, "deadline", 15*time.Minute, "整体超时")
	flag.StringVar(&opt.backupTmp, "backup-temp", "/data/.stress-backup.tar.gz", "备份恢复临时文件")
	flag.BoolVar(&opt.long, "long", false, "长模式：并发重叠运行至少 --long-min 时长")
	flag.DurationVar(&opt.longMin, "long-min", 120*time.Second, "长模式最短运行时长")
	flag.Parse()
	return opt
}

// run 执行完整压测并写出报告，返回进程退出码。
func run(opt options) int {
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), opt.deadline)
	defer cancel()
	rep := &report{
		Schema: "stepout-stress15/v1", Mode: modeName(opt), GoVersion: runtime.Version(),
		StartedAt: started.UTC().Format(time.RFC3339), Environment: map[string]string{},
		OverallStatusCounts: map[string]int{}, Failures: []string{}, Gaps: []string{},
	}
	key, err := generateKey()
	if err != nil {
		return finishEarly(rep, opt, started, "生成管理密钥失败: "+err.Error())
	}
	serviceLog, err := os.OpenFile(opt.serviceLog, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return finishEarly(rep, opt, started, "打开服务日志失败: "+err.Error())
	}
	defer serviceLog.Close()
	mock, err := startMockSource()
	if err != nil {
		return finishEarly(rep, opt, started, "启动回环 mock 源失败: "+err.Error())
	}
	defer mock.Close()
	env := serviceEnv(key, opt)
	rep.Environment = publicEnv(env, opt)
	eventsBefore := readMemoryEvents(opt.cgroupRoot)
	diskBefore := measureDisk(opt.dataDir)
	proc, err := startService(opt.service, env, serviceLog)
	if err != nil {
		return finishEarly(rep, opt, started, "启动服务失败: "+err.Error())
	}
	defer proc.Stop()
	if err := waitForHealth(ctx, "http://127.0.0.1:"+strconv.Itoa(opt.port), proc, 20*time.Second); err != nil {
		return finishEarly(rep, opt, started, "服务健康检查失败: "+err.Error())
	}
	samp := startSampler(opt.cgroupRoot, proc.PID())
	api := newAPIClient("http://127.0.0.1:"+strconv.Itoa(opt.port), key)
	r := &runner{ctx: ctx, api: api, short: opt.short, long: opt.long, longMin: opt.longMin, pid: proc.PID(), dataDir: opt.dataDir, cgroupRoot: opt.cgroupRoot, mock: mock, resources: map[int]createdResource{}, backupTmp: opt.backupTmp, sustained: opt.sustained}
	log.Printf("开始执行压测 mode=%s", modeName(opt))
	rep.Scenarios = r.runAll()
	rep.Long = r.longReport
	finalHealth := checkFinalHealth(ctx, api)
	serviceAlive := proc.Alive()
	serviceStatus := proc.ReadStatus()
	samp.Stop()
	proc.Stop()
	rep.Processes = procReport{
		ServicePID: proc.PID(), ServiceVmHWMKB: maxInt64(serviceStatus["VmHWM"], samp.maxServiceHWM.Load()),
		ServiceVmRSSKB: serviceStatus["VmRSS"], ServiceSampledRSSKB: samp.maxServiceRSS.Load(),
		DriverVmHWMKB: readSelfStatus("VmHWM"), DriverVmRSSKB: readSelfStatus("VmRSS"),
	}
	rep.Cgroup = readCgroup(opt.cgroupRoot, eventsBefore, samp.maxMemCurrent.Load())
	rep.Disk = measureDiskDelta(opt.dataDir, diskBefore)
	rep.DurationMs = round2(float64(time.Since(started)) / float64(time.Millisecond))
	rep.Checks = buildGlobalChecks(rep, ctx, opt, serviceAlive, finalHealth)
	finalizeReport(rep)
	if err := writeReports(rep, opt); err != nil {
		log.Printf("写报告失败: %v", err)
		return 1
	}
	log.Printf("压测完成 passed=%v failures=%d", rep.Passed, len(rep.Failures))
	if rep.Passed {
		return 0
	}
	return 1
}

// finishEarly 在环境启动失败时写出最小失败报告。
func finishEarly(rep *report, opt options, started time.Time, msg string) int {
	rep.Failures = append(rep.Failures, msg)
	rep.Checks = append(rep.Checks, checkResult{Name: "环境启动", Passed: false, Detail: msg})
	rep.DurationMs = round2(float64(time.Since(started)) / float64(time.Millisecond))
	rep.Passed = false
	if err := writeReports(rep, opt); err != nil {
		log.Printf("写报告失败: %v", err)
	}
	log.Printf("压测环境失败: %s", msg)
	return 1
}

// modeName 返回模式名称。
func modeName(opt options) string {
	if opt.long {
		return "long"
	}
	if opt.short {
		return "short"
	}
	return "full"
}

// serviceEnv 构造服务进程环境，保持生产硬约束并仅对回环 mock 关闭 SSRF 拦截。
func serviceEnv(key string, opt options) []string {
	return []string{
		"PATH=/",
		"HOME=" + opt.dataDir,
		"PORT=" + strconv.Itoa(opt.port),
		"HOST=127.0.0.1",
		"MANAGER_BACKEND_KEY=" + key,
		"MANAGER_DATA_DIR=" + filepath.Join(opt.dataDir, "manager"),
		"CACHE_DIR=" + filepath.Join(opt.dataDir, "cache"),
		"GOMAXPROCS=1",
		"GOMEMLIMIT=144MiB",
		"MAX_CONCURRENT_CONVERSIONS=1",
		"MANAGER_CONCURRENCY=1",
		"MANAGER_MAX_QUEUE=4",
		"SSRF_BLOCK_PRIVATE=false",
		"REQUEST_TIMEOUT=60",
		"CACHE_TTL_SECONDS=86400",
	}
}

// publicEnv 记录可写入报告的环境变量（隐藏密钥）。
func publicEnv(env []string, opt options) map[string]string {
	out := map[string]string{"dataDir": opt.dataDir, "port": strconv.Itoa(opt.port), "requireCgroup": strconv.FormatBool(opt.requireCgroup)}
	for _, item := range env {
		k, v, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		if k == "MANAGER_BACKEND_KEY" {
			out[k] = "<redacted:" + strconv.Itoa(len(v)) + " chars>"
			continue
		}
		out[k] = v
	}
	return out
}

// generateKey 生成 64 字符 URL-safe 管理密钥。
func generateKey() (string, error) {
	raw := make([]byte, 48)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// runAll 按顺序执行全部场景。
func (r *runner) runAll() []scenarioResult {
	var out []scenarioResult
	out = append(out, r.scenarioHealth())
	for _, n := range r.nodeCounts() {
		log.Printf("场景: %d 节点真实导出", n)
		out = append(out, r.scenarioExportNodes(n))
	}
	log.Printf("场景: JS 与大规则")
	out = append(out, r.scenarioJS(), r.scenarioLargeRules())
	log.Printf("场景: 组合订阅")
	out = append(out, r.scenarioCollection())
	log.Printf("场景: 10 并发冷/热")
	out = append(out, r.scenarioConcurrent())
	log.Printf("场景: 持续循环")
	out = append(out, r.scenarioSustained())
	log.Printf("场景: 刷新与备份恢复")
	out = append(out, r.scenarioRefreshBackup())
	log.Printf("场景: 错误响应")
	out = append(out, r.scenarioErrorResponses())
	if r.long {
		log.Printf("场景: 长模式并发重叠")
		out = append(out, r.scenarioLong())
	}
	return out
}

// nodeCounts 返回当前模式测试的节点规模。
func (r *runner) nodeCounts() []int {
	if r.short {
		return []int{100, 500}
	}
	return []int{100, 500, 1000, 3000}
}

// scenarioHealth 检查健康与版本文本。
func (r *runner) scenarioHealth() scenarioResult {
	s := newScenario("health", "health", 0)
	res, err := r.api.doStream(r.ctx, "/healthz", nil)
	s.recordStream(res)
	s.addCheck("healthz 200", err == nil && res.Status == 200, fmt.Sprintf("status=%d err=%v", res.Status, err))
	res2, err2 := r.api.doStream(r.ctx, "/version", nil)
	s.recordStream(res2)
	s.addCheck("version 200 且非空", err2 == nil && res2.Status == 200 && res2.Bytes > 0, fmt.Sprintf("status=%d bytes=%d err=%v", res2.Status, res2.Bytes, err2))
	s.finalize()
	return s
}

// scenarioExportNodes 创建本地订阅并验证 clash/uri 导出节点数。
func (r *runner) scenarioExportNodes(nodes int) scenarioResult {
	s := newScenario("export-n"+strconv.Itoa(nodes), "export", nodes)
	prefix := "s" + strconv.Itoa(nodes)
	name := "stress-n" + strconv.Itoa(nodes)
	res, status, err := r.createSubscription(specPayload{Name: name, Source: "local", Content: buildClashContent(prefix, nodes)})
	s.addStatus(status)
	if err != nil || status != http.StatusCreated || res.ID == "" {
		s.addCheck("创建本地订阅", false, fmt.Sprintf("status=%d err=%v", status, err))
		s.finalize()
		return s
	}
	s.addCheck("创建本地订阅", true, "id="+res.ID)
	r.created++
	r.resources[nodes] = res
	r.checkExport(&s, res.ID, "clash", prefix+"-node-", nodes)
	r.checkExport(&s, res.ID, "uri", prefix+"-node-", nodes)
	if nodes == 1000 {
		// Surge 默认配置在 [Proxy] 与 [Proxy Group] 各出现一次节点名。
		r.checkExport(&s, res.ID, "surge", prefix+"-node-", nodes*2)
	}
	s.finalize()
	return s
}

// checkExport 请求一次导出并校验状态码与节点计数。
func (r *runner) checkExport(s *scenarioResult, id, target, needle string, expected int) {
	path := "/api/v1/subscriptions/" + id + "/export?target=" + target
	res, err := r.api.doStream(r.ctx, path, countNeedle(needle))
	s.recordStream(res)
	ok := err == nil && res.Status == 200 && res.Count == int64(expected) && res.Bytes > 0
	s.addCheck(target+" 导出节点数", ok, fmt.Sprintf("status=%d count=%d expected=%d bytes=%d cache=%s err=%v", res.Status, res.Count, expected, res.Bytes, res.Cache, err))
}

// scenarioJS 验证用户脚本在导出路径中真实执行。
func (r *runner) scenarioJS() scenarioResult {
	nodes := 500
	if r.short {
		nodes = 100
	}
	s := newScenario("js-operator", "script", nodes)
	script := "function operator(proxies) { for (var i = 0; i < proxies.length; i++) { proxies[i].name = 'js-' + proxies[i].name; } return proxies; }"
	spec := specPayload{Name: "stress-js", Source: "local", Content: buildClashContent("jsbase", nodes), Script: script}
	res, status, err := r.createSubscription(spec)
	s.addStatus(status)
	if err != nil || status != http.StatusCreated || res.ID == "" {
		s.addCheck("创建 JS 订阅", false, fmt.Sprintf("status=%d err=%v", status, err))
		s.finalize()
		return s
	}
	s.addCheck("创建 JS 订阅", true, "id="+res.ID)
	r.created++
	r.resources[-nodes] = res
	r.checkExport(&s, res.ID, "clash", "js-jsbase-node-", nodes)
	s.finalize()
	return s
}

// scenarioLargeRules 通过 POST /api/convert 转换大规则集并核对输出条数。
func (r *runner) scenarioLargeRules() scenarioResult {
	n := 5000
	if r.short {
		n = 1000
	}
	s := newScenario("large-rules", "rules", n)
	payload := map[string]any{"type": "rule-set", "target": "surge-rule-set", "args": map[string]string{"localtext": buildRules(n)}}
	status, body, _, dur, err := r.api.doJSON(r.ctx, http.MethodPost, "/api/convert", payload)
	s.addStatus(status)
	s.addDuration(dur)
	count := countAll(body, []byte("DOMAIN-SUFFIX,"))
	ok := err == nil && status == 200 && count == int64(n) && len(body) > 0
	s.addCheck("规则集转换输出条数", ok, fmt.Sprintf("status=%d count=%d expected=%d bytes=%d err=%v", status, count, n, len(body), err))
	s.finalize()
	return s
}

// scenarioCollection 创建组合订阅并验证聚合导出节点数。
func (r *runner) scenarioCollection() scenarioResult {
	a, b := 500, 1000
	if r.short {
		a, b = 100, 500
	}
	s := newScenario("collection", "collection", a+b)
	nameA := "stress-n" + strconv.Itoa(a)
	nameB := "stress-n" + strconv.Itoa(b)
	body := map[string]any{"name": "stress-col", "subscriptions": []string{nameA, nameB}}
	status, resp, _, dur, err := r.api.doJSON(r.ctx, http.MethodPost, "/api/v1/collections", body)
	s.addStatus(status)
	s.addDuration(dur)
	if err != nil || status != http.StatusCreated {
		s.addCheck("创建组合订阅", false, fmt.Sprintf("status=%d err=%v body=%s", status, err, truncate(string(resp), 160)))
		s.finalize()
		return s
	}
	s.addCheck("创建组合订阅", true, "name=stress-col")
	counter := newNeedleCounter([]string{"s" + strconv.Itoa(a) + "-node-", "s" + strconv.Itoa(b) + "-node-"})
	res, err2 := r.api.doStream(r.ctx, "/api/v1/download/collection/stress-col?target=clash", counter.consume)
	s.recordStream(res)
	ok := err2 == nil && res.Status == 200 && counter.counts[0] == int64(a) && counter.counts[1] == int64(b)
	s.addCheck("组合导出节点数", ok, fmt.Sprintf("status=%d countA=%d countB=%d bytes=%d err=%v", res.Status, counter.counts[0], counter.counts[1], res.Bytes, err2))
	s.finalize()
	return s
}

// phaseReport 记录单个并发阶段（冷或热）的状态码分布、耗时与缓存命中。
type phaseReport struct {
	Requests             int            `json:"requests"`
	StatusCounts         map[string]int `json:"statusCounts"`
	LatencyMs            latencyStats   `json:"latencyMs"`
	CacheHits            int            `json:"cacheHits"`
	RetryAfterValues     []string       `json:"retryAfterValues,omitempty"`
	MinRetryAfterSeconds int            `json:"minRetryAfterSeconds,omitempty"`
	MaxRetryAfterSeconds int            `json:"maxRetryAfterSeconds,omitempty"`
	durations            []float64
}

// newPhaseReport 创建空的阶段统计。
func newPhaseReport() *phaseReport {
	return &phaseReport{StatusCounts: map[string]int{}}
}

// add 记录一次阶段内请求的状态、耗时、缓存标记与退避头。
func (p *phaseReport) add(status int, d time.Duration, cache, retry string) {
	p.Requests++
	p.StatusCounts[strconv.Itoa(status)]++
	p.durations = append(p.durations, float64(d)/float64(time.Millisecond))
	if cache == "HIT" {
		p.CacheHits++
	}
	if retry != "" {
		p.RetryAfterValues = append(p.RetryAfterValues, retry)
		if sec, ok := parseRetryAfter(retry); ok {
			if p.MinRetryAfterSeconds == 0 || sec < p.MinRetryAfterSeconds {
				p.MinRetryAfterSeconds = sec
			}
			if sec > p.MaxRetryAfterSeconds {
				p.MaxRetryAfterSeconds = sec
			}
		}
	}
}

// finalize 计算阶段耗时统计。
func (p *phaseReport) finalize() *phaseReport {
	sort.Float64s(p.durations)
	p.LatencyMs = summarizeLatency(p.durations)
	return p
}

// parseRetryAfter 解析 Retry-After 秒数，仅接受正整数秒。
func parseRetryAfter(raw string) (int, bool) {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

// coldCounts 汇总冷导出各分类计数与首个被拒绝资源。
type coldCounts struct {
	successes, rejections, badBody, badRetry, unexpected int
	rejectedID, rejectedPrefix                           string
	minRetrySeconds                                      int
}

// observe 归类一次冷导出结果并统计退避头有效性。
func (c *coldCounts) observe(o coldOutcome, nodes int) {
	switch o.status {
	case 200:
		c.successes++
		if o.count != int64(nodes) {
			c.badBody++
		}
	case 503:
		c.rejections++
		sec, ok := parseRetryAfter(o.retry)
		if !ok {
			c.badRetry++
			return
		}
		if c.rejectedID == "" {
			c.rejectedID, c.rejectedPrefix = o.id, o.prefix
		}
		if c.minRetrySeconds == 0 || sec < c.minRetrySeconds {
			c.minRetrySeconds = sec
		}
	default:
		c.unexpected++
	}
}

// coldOutcome 记录一次并发冷导出结果。
type coldOutcome struct {
	status   int
	count    int64
	cache    string
	retry    string
	duration time.Duration
	err      error
	id       string
	prefix   string
}

// scenarioConcurrent 验证 10 并发冷导出的早拒绝与热导出的缓存命中。
func (r *runner) scenarioConcurrent() scenarioResult {
	nodes := 3000
	if r.short {
		nodes = 1000
	}
	s := newScenario("concurrent-10", "concurrency", nodes)
	ids := make([]string, 10)
	prefixes := make([]string, 10)
	for i := 0; i < 10; i++ {
		prefixes[i] = fmt.Sprintf("cold%02d", i)
		name := fmt.Sprintf("stress-cold-%02d", i)
		res, status, err := r.createSubscription(specPayload{Name: name, Source: "local", Content: buildClashContent(prefixes[i], nodes)})
		s.addStatus(status)
		if err != nil || status != http.StatusCreated || res.ID == "" {
			s.addCheck("创建并发订阅", false, fmt.Sprintf("i=%d status=%d err=%v", i, status, err))
			s.finalize()
			return s
		}
		ids[i] = res.ID
		r.created++
	}
	s.addCheck("创建 10 个并发订阅", true, fmt.Sprintf("nodes=%d", nodes))
	cold := r.launchCold(ids, prefixes, nodes)
	counts := r.recordCold(&s, cold, nodes)
	hot := r.launchHot(cold)
	r.recordHot(&s, hot, nodes)
	r.retryAfterBackoff(&s, counts, nodes)
	s.finalize()
	return s
}

// launchCold 同时发起 10 个不同资源的冷导出。
func (r *runner) launchCold(ids, prefixes []string, nodes int) []coldOutcome {
	out := make([]coldOutcome, len(ids))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			res, err := r.api.doStream(r.ctx, "/api/v1/subscriptions/"+ids[i]+"/export?target=clash", countNeedle(prefixes[i]+"-node-"))
			out[i] = coldOutcome{status: res.Status, count: res.Count, cache: res.Cache, retry: res.RetryAfter, duration: res.Duration, err: err, id: ids[i], prefix: prefixes[i]}
		}(i)
	}
	close(start)
	wg.Wait()
	return out
}

// recordCold 汇总冷导出状态码分布并校验正确性与 503 早拒绝。
func (r *runner) recordCold(s *scenarioResult, out []coldOutcome, nodes int) coldCounts {
	p := newPhaseReport()
	var c coldCounts
	for _, o := range out {
		s.addStatus(o.status)
		s.addDuration(o.duration)
		p.add(o.status, o.duration, o.cache, o.retry)
		c.observe(o, nodes)
		if o.err != nil {
			s.addCheck("冷导出传输", false, o.err.Error())
		}
	}
	s.Cold = p.finalize()
	s.addCheck("冷导出至少 1 个成功且正文正确", c.successes >= 1 && c.badBody == 0, fmt.Sprintf("successes=%d badBody=%d", c.successes, c.badBody))
	s.addCheck("冷导出队列早拒绝为 503 且带 Retry-After", c.rejections >= 1 && c.badRetry == 0, fmt.Sprintf("rejections=%d missingRetryAfter=%d minRetryAfter=%d", c.rejections, c.badRetry, c.minRetrySeconds))
	s.addCheck("冷导出无其他状态码", c.unexpected == 0, fmt.Sprintf("unexpected=%d", c.unexpected))
	return c
}

// retryAfterBackoff 按 Retry-After 退避后重试被拒绝的冷导出，验证退避后可成功。
func (r *runner) retryAfterBackoff(s *scenarioResult, c coldCounts, nodes int) {
	if c.rejectedID == "" {
		s.addCheck("冷导出 503 退避后重试成功", false, "没有可重试的 503 资源")
		return
	}
	delay := time.Duration(c.minRetrySeconds) * time.Second
	if delay <= 0 {
		delay = time.Second
	}
	time.Sleep(delay)
	path := "/api/v1/subscriptions/" + c.rejectedID + "/export?target=clash"
	res, err := r.api.doStream(r.ctx, path, countNeedle(c.rejectedPrefix+"-node-"))
	s.recordStream(res)
	ok := err == nil && res.Status == 200 && res.Count == int64(nodes)
	s.addCheck("冷导出 503 退避后重试成功", ok, fmt.Sprintf("wait=%s status=%d count=%d expected=%d err=%v", delay, res.Status, res.Count, nodes, err))
}

// launchHot 对已缓存的资源同时发起 10 个热导出。
func (r *runner) launchHot(cold []coldOutcome) []coldOutcome {
	var target coldOutcome
	for _, o := range cold {
		if o.status == 200 {
			target = o
			break
		}
	}
	if target.id == "" {
		return nil
	}
	out := make([]coldOutcome, 10)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range out {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			res, err := r.api.doStream(r.ctx, "/api/v1/subscriptions/"+target.id+"/export?target=clash", countNeedle(target.prefix+"-node-"))
			out[i] = coldOutcome{status: res.Status, count: res.Count, cache: res.Cache, retry: res.RetryAfter, duration: res.Duration, err: err, id: target.id, prefix: target.prefix}
		}(i)
	}
	close(start)
	wg.Wait()
	return out
}

// recordHot 校验热导出全部 200、缓存命中且节点数正确。
func (r *runner) recordHot(s *scenarioResult, out []coldOutcome, nodes int) {
	if len(out) == 0 {
		s.addCheck("热导出预热资源", false, "冷导出没有成功项")
		return
	}
	p := newPhaseReport()
	okCount, rejections := 0, 0
	for _, o := range out {
		s.addStatus(o.status)
		s.addDuration(o.duration)
		p.add(o.status, o.duration, o.cache, o.retry)
		if o.err == nil && o.status == 200 && o.count == int64(nodes) {
			okCount++
		}
		if o.status == 503 {
			rejections++
		}
	}
	s.Hot = p.finalize()
	s.addCheck("热导出 10 个全部 200 且节点数正确", okCount == 10, fmt.Sprintf("ok=%d", okCount))
	s.addCheck("热导出全部缓存命中", p.CacheHits == 10, fmt.Sprintf("hit=%d requests=%d", p.CacheHits, p.Requests))
	s.addCheck("热导出无 503 退避拒绝", rejections == 0, fmt.Sprintf("rejections=%d", rejections))
}

// scenarioSustained 持续循环执行导出、组合与刷新，检查无累积错误。
func (r *runner) scenarioSustained() scenarioResult {
	iterations := 20
	if r.short {
		iterations = 5
	}
	if r.sustained > 0 {
		iterations = r.sustained
	}
	s := newScenario("sustained-loop", "loop", 0)
	s.Note = fmt.Sprintf("iterations=%d", iterations)
	r.sustainedRecords = r.sustainedRecords[:0]
	failures := 0
	for i := 0; i < iterations; i++ {
		if ok, detail := r.sustainedIteration(i); !ok {
			failures++
			if failures <= 3 {
				s.addCheck("循环第 "+strconv.Itoa(i+1)+" 轮", false, detail)
			}
		}
	}
	for _, res := range r.sustainedRecords {
		s.recordStream(res)
	}
	s.addCheck("持续循环全部请求正确", failures == 0, fmt.Sprintf("iterations=%d failures=%d", iterations, failures))
	s.finalize()
	return s
}

// sustainedIteration 执行一轮持续循环请求并累计状态与耗时。
func (r *runner) sustainedIteration(iter int) (bool, string) {
	a, b := 500, 1000
	if r.short {
		a, b = 100, 500
	}
	checks := []struct {
		path   string
		needle string
		want   int64
	}{
		{"/api/v1/subscriptions/" + r.resources[a].ID + "/export?target=clash", "s" + strconv.Itoa(a) + "-node-", int64(a)},
		{"/api/v1/subscriptions/" + r.resources[b].ID + "/export?target=uri", "s" + strconv.Itoa(b) + "-node-", int64(b)},
		{"/api/v1/download/collection/stress-col?target=clash", "s" + strconv.Itoa(a) + "-node-", int64(a)},
		{"/api/v1/subscriptions/" + r.resources[-a].ID + "/export?target=clash", "js-jsbase-node-", int64(a)},
	}
	for _, c := range checks {
		res, err := r.api.doStream(r.ctx, c.path, countNeedle(c.needle))
		r.sustainedRecords = append(r.sustainedRecords, res)
		if err != nil || res.Status != 200 || res.Count != c.want {
			return false, fmt.Sprintf("iter=%d path=%s status=%d count=%d want=%d err=%v", iter+1, c.path, res.Status, res.Count, c.want, err)
		}
	}
	if iter%5 == 4 {
		if ok, detail := r.sustainedRefresh(a); !ok {
			return false, detail
		}
	}
	return true, ""
}

// sustainedRefresh 在循环中触发刷新并重新导出。
func (r *runner) sustainedRefresh(nodes int) (bool, string) {
	id := r.resources[nodes].ID
	status, _, _, _, err := r.api.doJSON(r.ctx, http.MethodPost, "/api/v1/subscriptions/"+id+"/refresh", map[string]any{})
	if err != nil || status != 200 {
		return false, fmt.Sprintf("refresh status=%d err=%v", status, err)
	}
	res, err := r.api.doStream(r.ctx, "/api/v1/subscriptions/"+id+"/export?target=clash", countNeedle("s"+strconv.Itoa(nodes)+"-node-"))
	r.sustainedRecords = append(r.sustainedRecords, res)
	if err != nil || res.Status != 200 || res.Count != int64(nodes) {
		return false, fmt.Sprintf("refresh export status=%d count=%d err=%v", res.Status, res.Count, err)
	}
	return true, ""
}

// scenarioRefreshBackup 覆盖本地/远程刷新、备份下载与恢复。
func (r *runner) scenarioRefreshBackup() scenarioResult {
	s := newScenario("refresh-backup-restore", "refresh-backup", 0)
	r.refreshLocal(&s)
	r.refreshRemote(&s)
	r.backupRestore(&s)
	s.finalize()
	return s
}

// refreshLocal 刷新本地订阅并重新导出。
func (r *runner) refreshLocal(s *scenarioResult) {
	a := 500
	if r.short {
		a = 100
	}
	id := r.resources[a].ID
	status, body, _, dur, err := r.api.doJSON(r.ctx, http.MethodPost, "/api/v1/subscriptions/"+id+"/refresh", map[string]any{})
	s.addStatus(status)
	s.addDuration(dur)
	s.addCheck("本地刷新 200", err == nil && status == 200, fmt.Sprintf("status=%d body=%s err=%v", status, truncate(string(body), 120), err))
	r.checkExport(s, id, "clash", "s"+strconv.Itoa(a)+"-node-", a)
}

// refreshRemote 使用回环 mock 源验证远程刷新真正更新内容。
func (r *runner) refreshRemote(s *scenarioResult) {
	baseN := 300
	if r.short {
		baseN = 100
	}
	prefix := "remote" + strconv.Itoa(baseN)
	url := r.mock.URL() + "/sub/" + strconv.Itoa(baseN)
	spec := specPayload{Name: "stress-remote", Source: "remote", URLs: []string{url}, Refresh: map[string]any{"targets": []string{"clash"}}}
	res, status, err := r.createSubscription(spec)
	s.addStatus(status)
	if err != nil || status != http.StatusCreated || res.ID == "" {
		s.addCheck("创建远程订阅", false, fmt.Sprintf("status=%d err=%v", status, err))
		return
	}
	r.created++
	s.addCheck("创建远程订阅", true, "id="+res.ID)
	r.checkExport(s, res.ID, "clash", prefix+"-node-", baseN)
	before := r.mock.Hits()
	status2, body2, _, dur2, err2 := r.api.doJSON(r.ctx, http.MethodPost, "/api/v1/subscriptions/"+res.ID+"/refresh", map[string]any{})
	s.addStatus(status2)
	s.addDuration(dur2)
	s.addCheck("远程刷新 200", err2 == nil && status2 == 200, fmt.Sprintf("status=%d body=%s err=%v", status2, truncate(string(body2), 120), err2))
	after := r.mock.Hits()
	s.addCheck("远程刷新触发源抓取", after >= before+1, fmt.Sprintf("hitsBefore=%d hitsAfter=%d", before, after))
	r.checkExport(s, res.ID, "clash", prefix+"-node-", baseN+1)
}

// backupRestore 创建备份、校验 tar.gz 内容并执行恢复。
func (r *runner) backupRestore(s *scenarioResult) {
	expected := r.created
	name, ok := r.createBackup(s)
	if !ok {
		return
	}
	r.checkBackupList(s, name)
	r.downloadBackup(s, name)
	manifest, resources, err := inspectBackup(r.backupTmp)
	s.addCheck("备份 tar.gz 含 manifest 与资源", err == nil && manifest && resources == expected, fmt.Sprintf("manifest=%v resources=%d expected=%d err=%v", manifest, resources, expected, err))
	r.restoreBackup(s, expected)
	_ = os.Remove(r.backupTmp)
}

// createBackup 创建快照并解析响应中的名称与字节数。
func (r *runner) createBackup(s *scenarioResult) (string, bool) {
	status, body, _, dur, err := r.api.doJSON(r.ctx, http.MethodPost, "/api/v1/backups", map[string]any{})
	s.addStatus(status)
	s.addDuration(dur)
	if err != nil || status != http.StatusCreated {
		s.addCheck("创建备份 201", false, fmt.Sprintf("status=%d err=%v body=%s", status, err, truncate(string(body), 160)))
		return "", false
	}
	var info struct {
		Name  string `json:"name"`
		Bytes int64  `json:"bytes"`
	}
	if err := json.Unmarshal(body, &info); err != nil || info.Name == "" {
		s.addCheck("解析备份响应", false, fmt.Sprintf("err=%v body=%s", err, truncate(string(body), 160)))
		return "", false
	}
	s.addCheck("创建备份 201", true, fmt.Sprintf("name=%s bytes=%d", info.Name, info.Bytes))
	return info.Name, true
}

// checkBackupList 校验备份列表包含刚创建的快照。
func (r *runner) checkBackupList(s *scenarioResult, name string) {
	listStatus, listBody, _, dur, err := r.api.doJSON(r.ctx, http.MethodGet, "/api/v1/backups", nil)
	s.addStatus(listStatus)
	s.addDuration(dur)
	s.addCheck("备份列表包含新快照", err == nil && listStatus == 200 && strings.Contains(string(listBody), name), fmt.Sprintf("status=%d err=%v", listStatus, err))
}

// downloadBackup 下载快照并校验 gzip 内容类型与状态码。
func (r *runner) downloadBackup(s *scenarioResult, name string) {
	dl, err := r.downloadToFile("/api/v1/backups/"+name, r.backupTmp)
	s.addStatus(dl.Status)
	s.addDuration(dl.Duration)
	s.addCheck("下载备份 200", err == nil && dl.Status == 200 && strings.Contains(dl.ContentType, "application/gzip"), fmt.Sprintf("status=%d type=%s bytes=%d err=%v", dl.Status, dl.ContentType, dl.Bytes, err))
}

// restoreBackup 上传快照恢复并验证资源仍可导出。
func (r *runner) restoreBackup(s *scenarioResult, expected int) {
	status, body, err := r.api.postFile(r.ctx, "/api/v1/restore", r.backupTmp, "application/gzip")
	s.addStatus(status)
	var out struct {
		Restored int `json:"restored"`
	}
	_ = json.Unmarshal(body, &out)
	s.addCheck("恢复快照 200", err == nil && status == 200 && out.Restored == expected, fmt.Sprintf("status=%d restored=%d expected=%d err=%v body=%s", status, out.Restored, expected, err, truncate(string(body), 120)))
	a := 500
	if r.short {
		a = 100
	}
	r.checkExport(s, r.resources[a].ID, "clash", "s"+strconv.Itoa(a)+"-node-", a)
}

// scenarioErrorResponses 校验鉴权、未知资源、方法、内容类型与非法 JSON 的错误响应。
func (r *runner) scenarioErrorResponses() scenarioResult {
	s := newScenario("error-responses", "errors", 0)
	r.checkBasicErrorResponses(&s)
	s.finalize()
	return s
}

// checkBasicErrorResponses 执行基础错误响应断言，供常规与长模式复用。
func (r *runner) checkBasicErrorResponses(s *scenarioResult) {
	r.checkErrorCase(s, "未鉴权返回 401", http.MethodGet, "/api/v1/subscriptions", "", "", false, http.StatusUnauthorized)
	r.checkErrorCase(s, "未知资源返回 404", http.MethodGet, "/api/v1/subscriptions/does-not-exist", "", "", true, http.StatusNotFound)
	r.checkErrorCase(s, "导出方法不允许返回 405", http.MethodPost, "/api/v1/subscriptions/does-not-exist/export", "{}", "application/json", true, http.StatusMethodNotAllowed)
	r.checkErrorCase(s, "错误内容类型返回 415", http.MethodPost, "/api/v1/subscriptions", "{}", "text/plain", true, http.StatusUnsupportedMediaType)
	r.checkErrorCase(s, "非法 JSON 返回 400", http.MethodPost, "/api/v1/subscriptions", "{", "application/json", true, http.StatusBadRequest)
}

// checkErrorCase 发送单个错误用例并断言状态码。
func (r *runner) checkErrorCase(s *scenarioResult, name, method, path, body, contentType string, withAuth bool, want int) {
	status, resp, _, err := r.api.doRaw(r.ctx, method, path, body, contentType, withAuth)
	s.addStatus(status)
	s.addCheck(name, err == nil && status == want, fmt.Sprintf("status=%d want=%d body=%s err=%v", status, want, truncate(string(resp), 120), err))
}

// createSubscription 创建本地/远程订阅并解析 ID。
func (r *runner) createSubscription(spec specPayload) (createdResource, int, error) {
	status, body, _, _, err := r.api.doJSON(r.ctx, http.MethodPost, "/api/v1/subscriptions", spec)
	if err != nil {
		return createdResource{}, status, err
	}
	if status != http.StatusCreated {
		return createdResource{}, status, fmt.Errorf("unexpected status %d: %s", status, truncate(string(body), 160))
	}
	var res createdResource
	if err := json.Unmarshal(body, &res); err != nil {
		return createdResource{}, status, err
	}
	return res, status, nil
}

// newAPIClient 构造复用连接的 HTTP 客户端。
func newAPIClient(base, key string) *apiClient {
	tr := &http.Transport{MaxIdleConns: 32, MaxIdleConnsPerHost: 32, IdleConnTimeout: 30 * time.Second}
	return &apiClient{base: base, key: key, http: &http.Client{Transport: tr}}
}

// newRequest 构造带鉴权头的请求。
func (c *apiClient) newRequest(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return req, nil
}

// doJSON 发送 JSON 请求并读取受限响应体。
func (c *apiClient) doJSON(ctx context.Context, method, path string, payload any) (int, []byte, http.Header, time.Duration, error) {
	var body io.Reader
	contentType := ""
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, nil, 0, err
		}
		body = bytes.NewReader(data)
		contentType = "application/json"
	}
	req, err := c.newRequest(ctx, method, path, body, contentType)
	if err != nil {
		return 0, nil, nil, 0, err
	}
	started := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, time.Since(started), err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, data, resp.Header, time.Since(started), err
}

// doRaw 发送自定义方法、正文与内容类型的请求，可选择是否带鉴权头。
func (c *apiClient) doRaw(ctx context.Context, method, path, body, contentType string, withAuth bool) (int, []byte, http.Header, error) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return 0, nil, nil, err
	}
	if withAuth {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, data, resp.Header, err
}

// doStream 发送 GET 请求并用 consume 流式处理响应体。
func (c *apiClient) doStream(ctx context.Context, path string, consume func(io.Reader) (int64, error)) (streamResult, error) {
	req, err := c.newRequest(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return streamResult{}, err
	}
	started := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		return streamResult{Duration: time.Since(started)}, err
	}
	defer resp.Body.Close()
	res := streamResult{Status: resp.StatusCode, Cache: resp.Header.Get("X-ScriptHub-Cache"), RetryAfter: resp.Header.Get("Retry-After"), ContentType: resp.Header.Get("Content-Type"), Header: resp.Header.Clone()}
	cr := &countingReader{r: resp.Body}
	if consume != nil {
		res.Count, err = consume(cr)
	} else {
		_, err = io.Copy(io.Discard, cr)
	}
	res.Bytes = cr.n
	res.Duration = time.Since(started)
	return res, err
}

// postFile 以文件内容作为请求体发送 POST。
func (c *apiClient) postFile(ctx context.Context, path, filePath, contentType string) (int, []byte, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, nil, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, path, f, contentType)
	if err != nil {
		return 0, nil, err
	}
	req.ContentLength = info.Size()
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, data, err
}

// downloadToFile 流式下载到本地文件。
func (r *runner) downloadToFile(path, dst string) (streamResult, error) {
	consume := func(src io.Reader) (int64, error) {
		f, err := os.Create(dst)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		return io.Copy(f, src)
	}
	return r.api.doStream(r.ctx, path, consume)
}

// countingReader 统计读取字节数。
type countingReader struct {
	r io.Reader
	n int64
}

// Read 读取并累计字节数。
func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// needleCounter 跨数据块统计多个固定子串出现次数。
type needleCounter struct {
	needles [][]byte
	counts  []int64
	tails   [][]byte
}

// newNeedleCounter 构造子串计数器。
func newNeedleCounter(needles []string) *needleCounter {
	n := &needleCounter{counts: make([]int64, len(needles)), tails: make([][]byte, len(needles))}
	for _, s := range needles {
		n.needles = append(n.needles, []byte(s))
	}
	return n
}

// feed 处理新数据块并保持跨块边界。
func (n *needleCounter) feed(p []byte) {
	for i, needle := range n.needles {
		chunk := make([]byte, len(n.tails[i])+len(p))
		copy(chunk, n.tails[i])
		copy(chunk[len(n.tails[i]):], p)
		n.counts[i] += countAll(chunk, needle)
		keep := len(needle) - 1
		if keep <= 0 {
			n.tails[i] = n.tails[i][:0]
			continue
		}
		if len(chunk) > keep {
			n.tails[i] = append(n.tails[i][:0], chunk[len(chunk)-keep:]...)
		} else {
			n.tails[i] = append(n.tails[i][:0], chunk...)
		}
	}
}

// total 返回所有子串命中总数。
func (n *needleCounter) total() int64 {
	var total int64
	for _, c := range n.counts {
		total += c
	}
	return total
}

// consume 读取整个流并返回命中总数。
func (n *needleCounter) consume(r io.Reader) (int64, error) {
	buf := make([]byte, 32*1024)
	for {
		m, err := r.Read(buf)
		if m > 0 {
			n.feed(buf[:m])
		}
		if err == io.EOF {
			return n.total(), nil
		}
		if err != nil {
			return n.total(), err
		}
	}
}

// countNeedle 返回单子串流式计数器。
func countNeedle(needle string) func(io.Reader) (int64, error) {
	c := newNeedleCounter([]string{needle})
	return c.consume
}

// countAll 统计非重叠子串出现次数。
func countAll(b, sep []byte) int64 {
	if len(sep) == 0 {
		return 0
	}
	var n int64
	for {
		i := bytes.Index(b, sep)
		if i < 0 {
			return n
		}
		n++
		b = b[i+len(sep):]
	}
}

// newScenario 初始化场景结果。
func newScenario(name, category string, nodes int) scenarioResult {
	return scenarioResult{Name: name, Category: category, NodeCount: nodes, StatusCounts: map[string]int{}, Checks: []checkResult{}}
}

// addCheck 追加检查结果。
func (s *scenarioResult) addCheck(name string, passed bool, detail string) {
	s.Checks = append(s.Checks, checkResult{Name: name, Passed: passed, Detail: detail})
}

// addStatus 记录状态码分布。
func (s *scenarioResult) addStatus(status int) {
	s.Requests++
	s.StatusCounts[strconv.Itoa(status)]++
}

// addDuration 记录请求耗时毫秒。
func (s *scenarioResult) addDuration(d time.Duration) {
	s.durations = append(s.durations, float64(d)/float64(time.Millisecond))
}

// recordStream 记录流式请求状态与耗时。
func (s *scenarioResult) recordStream(res streamResult) {
	s.addStatus(res.Status)
	s.addDuration(res.Duration)
}

// finalize 计算耗时统计并汇总场景通过状态。
func (s *scenarioResult) finalize() {
	sort.Float64s(s.durations)
	s.LatencyMs = summarizeLatency(s.durations)
	s.Passed = true
	for _, c := range s.Checks {
		if !c.Passed {
			s.Passed = false
		}
	}
}

// summarizeLatency 从已排序耗时计算分位数。
func summarizeLatency(v []float64) latencyStats {
	if len(v) == 0 {
		return latencyStats{}
	}
	var sum float64
	for _, x := range v {
		sum += x
	}
	return latencyStats{
		MinMs: round2(v[0]), P50Ms: round2(percentile(v, 0.50)), P95Ms: round2(percentile(v, 0.95)),
		MaxMs: round2(v[len(v)-1]), AvgMs: round2(sum / float64(len(v))),
	}
}

// percentile 返回最近秩分位数。
func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

// round2 保留两位小数。
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// truncate 截断长文本用于检查详情。
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// buildClashContent 生成合成 Clash 节点文本。
func buildClashContent(prefix string, nodes int) string {
	var b strings.Builder
	b.Grow(nodes*120 + 16)
	b.WriteString("proxies:\n")
	for i := 1; i <= nodes; i++ {
		fmt.Fprintf(&b, "  - name: %s-node-%04d\n    type: ss\n    server: 192.0.2.%d\n    port: %d\n    cipher: aes-128-gcm\n    password: stress\n", prefix, i, i%250+1, 10000+i%50000)
	}
	return b.String()
}

// buildRules 生成合成规则集文本。
func buildRules(n int) string {
	var b strings.Builder
	b.Grow(n * 40)
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "DOMAIN-SUFFIX,host%04d.stress.test,DIRECT\n", i)
	}
	return b.String()
}

// mockSource 是仅监听回环的合成订阅源，用于验证远程抓取与刷新。
type mockSource struct {
	ln   net.Listener
	srv  *http.Server
	hits atomic.Int64
}

// startMockSource 启动回环 mock 源。
func startMockSource() (*mockSource, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	m := &mockSource{ln: ln}
	mux := http.NewServeMux()
	mux.HandleFunc("/sub/", m.handle)
	m.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go m.srv.Serve(ln)
	return m, nil
}

// handle 按请求次数返回逐步增加的合成节点，便于验证刷新生效。
func (m *mockSource) handle(w http.ResponseWriter, r *http.Request) {
	baseN, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/sub/"))
	if err != nil || baseN <= 0 {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	hits := m.hits.Add(1)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, buildClashContent("remote"+strconv.Itoa(baseN), baseN+int(hits)-1))
}

// URL 返回 mock 源基础地址。
func (m *mockSource) URL() string {
	return "http://" + m.ln.Addr().String()
}

// Hits 返回累计请求次数。
func (m *mockSource) Hits() int64 {
	return m.hits.Load()
}

// Close 关闭 mock 源。
func (m *mockSource) Close() {
	_ = m.srv.Close()
}

// serviceProc 管理服务子进程生命周期。
type serviceProc struct {
	cmd    *exec.Cmd
	exited chan struct{}
	err    error
}

// startService 启动服务进程并接管输出。
func startService(bin string, env []string, out io.Writer) (*serviceProc, error) {
	cmd := exec.Command(bin)
	cmd.Env = env
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &serviceProc{cmd: cmd, exited: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		close(p.exited)
	}()
	return p, nil
}

// PID 返回服务进程号。
func (p *serviceProc) PID() int {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

// Alive 判断服务进程是否仍在运行。
func (p *serviceProc) Alive() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

// Stop 优雅停止服务进程，超时后强杀。
func (p *serviceProc) Stop() {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return
	}
	select {
	case <-p.exited:
		return
	default:
	}
	_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-p.exited:
		return
	case <-time.After(5 * time.Second):
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		<-p.exited
	}
}

// ReadStatus 读取服务进程 /proc 状态。
func (p *serviceProc) ReadStatus() map[string]int64 {
	return readProcStatus("/proc/" + strconv.Itoa(p.PID()) + "/status")
}

// waitForHealth 轮询 /healthz 直到服务可用或超时。
func waitForHealth(ctx context.Context, base string, proc *serviceProc, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	for time.Now().Before(deadline) {
		if !proc.Alive() {
			return fmt.Errorf("服务进程提前退出: %v", proc.err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		resp, err := client.Get(base + "/healthz")
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("健康检查超时")
}

// checkFinalHealth 在全部场景后再次检查健康。
func checkFinalHealth(ctx context.Context, api *apiClient) bool {
	res, err := api.doStream(ctx, "/healthz", nil)
	return err == nil && res.Status == 200
}

// sampler 周期性采样 cgroup 当前内存与服务进程 RSS。
type sampler struct {
	stop          chan struct{}
	wg            sync.WaitGroup
	cgroupRoot    string
	pid           int
	maxMemCurrent atomic.Int64
	maxServiceRSS atomic.Int64
	maxServiceHWM atomic.Int64
}

// startSampler 启动后台采样。
func startSampler(cgroupRoot string, pid int) *sampler {
	s := &sampler{stop: make(chan struct{}), cgroupRoot: cgroupRoot, pid: pid}
	s.wg.Add(1)
	go s.loop()
	return s
}

// loop 每 100ms 采样一次。
func (s *sampler) loop() {
	defer s.wg.Done()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.sampleOnce()
		}
	}
}

// sampleOnce 采集一次当前值并更新峰值。
func (s *sampler) sampleOnce() {
	if v, ok := readCgroupInt(s.cgroupRoot, "memory.current"); ok {
		updateMax(&s.maxMemCurrent, v)
	}
	st := readProcStatus("/proc/" + strconv.Itoa(s.pid) + "/status")
	updateMax(&s.maxServiceRSS, st["VmRSS"])
	updateMax(&s.maxServiceHWM, st["VmHWM"])
}

// Stop 停止采样并等待退出。
func (s *sampler) Stop() {
	close(s.stop)
	s.wg.Wait()
}

// updateMax 原子更新最大值。
func updateMax(dst *atomic.Int64, v int64) {
	for {
		old := dst.Load()
		if v <= old || dst.CompareAndSwap(old, v) {
			return
		}
	}
}

// readProcStatus 解析 /proc/<pid>/status 中的数值字段（单位 kB）。
func readProcStatus(path string) map[string]int64 {
	out := map[string]int64{}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		if v, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
			out[key] = v
		}
	}
	return out
}

// readSelfStatus 读取驱动自身 /proc 指标。
func readSelfStatus(field string) int64 {
	return readProcStatus("/proc/self/status")[field]
}

// maxInt64 返回较大值。
func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// readCgroupInt 读取单个 cgroup 整数字段。
func readCgroupInt(root, name string) (int64, bool) {
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// readMemoryEvents 解析 memory.events。
func readMemoryEvents(root string) map[string]int64 {
	out := map[string]int64{}
	data, err := os.ReadFile(filepath.Join(root, "memory.events"))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		v, err := strconv.ParseInt(fields[1], 10, 64)
		if err == nil {
			out[fields[0]] = v
		}
	}
	return out
}

// readCPUStat 解析 cpu.stat。
func readCPUStat(root string) map[string]int64 {
	out := map[string]int64{}
	data, err := os.ReadFile(filepath.Join(root, "cpu.stat"))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		v, err := strconv.ParseInt(fields[1], 10, 64)
		if err == nil {
			out[fields[0]] = v
		}
	}
	return out
}

// readCgroup 汇总 cgroup v2 指标。
func readCgroup(root string, before map[string]int64, sampledMax int64) cgroupReport {
	r := cgroupReport{Root: root, SampledCurrentMaxBytes: sampledMax, MemoryEventsBefore: before, CPUStat: readCPUStat(root)}
	_, err := os.Stat(filepath.Join(root, "memory.max"))
	r.Present = err == nil
	if v, ok := readCgroupInt(root, "memory.max"); ok {
		r.MemoryMaxBytes = &v
	}
	if v, ok := readCgroupInt(root, "memory.peak"); ok {
		r.MemoryPeakBytes = &v
	}
	if v, ok := readCgroupInt(root, "memory.current"); ok {
		r.MemoryCurrentBytes = &v
	}
	if v, ok := readCgroupInt(root, "memory.swap.max"); ok {
		r.MemorySwapMaxBytes = &v
		r.SwapMaxZero = v == 0
	}
	if v, ok := readCgroupInt(root, "memory.swap.current"); ok {
		r.MemorySwapCurrentBytes = &v
	}
	if data, err := os.ReadFile(filepath.Join(root, "cpu.max")); err == nil {
		r.CPUMax = strings.TrimSpace(string(data))
	}
	r.MemoryEventsAfter = readMemoryEvents(root)
	r.MemoryEventsDelta = diffEvents(r.MemoryEventsBefore, r.MemoryEventsAfter)
	r.OOMKillsDelta = r.MemoryEventsDelta["oom_kill"]
	return r
}

// diffEvents 计算事件计数增量。
func diffEvents(before, after map[string]int64) map[string]int64 {
	out := map[string]int64{}
	for k, v := range after {
		out[k] = v - before[k]
	}
	return out
}

// diskSnapshot 记录目录与文件系统快照。
type diskSnapshot struct {
	bytes  int64
	files  int
	fsTot  int64
	fsFree int64
}

// measureDisk 统计目录逻辑字节与文件系统可用空间。
func measureDisk(dir string) diskSnapshot {
	var snap diskSnapshot
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		snap.bytes += info.Size()
		snap.files++
		return nil
	})
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err == nil {
		bsize := int64(st.Bsize)
		snap.fsTot = bsize * int64(st.Blocks)
		snap.fsFree = bsize * int64(st.Bavail)
	}
	return snap
}

// measureDiskDelta 计算压测前后磁盘差异。
func measureDiskDelta(dir string, before diskSnapshot) diskReport {
	after := measureDisk(dir)
	return diskReport{DataDir: dir, BytesBefore: before.bytes, BytesAfter: after.bytes, DeltaBytes: after.bytes - before.bytes, FilesBefore: before.files, FilesAfter: after.files, FSTotalBytes: after.fsTot, FSFreeBefore: before.fsFree, FSFreeAfter: after.fsFree}
}

// inspectBackup 流式检查 tar.gz 备份的 manifest 与资源条目数。
func inspectBackup(path string) (bool, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, 0, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return false, 0, err
	}
	defer gz.Close()
	return scanBackupTar(tar.NewReader(gz))
}

// scanBackupTar 遍历 tar 条目并统计 manifest 与 JSON 资源数。
func scanBackupTar(tr *tar.Reader) (bool, int, error) {
	manifest := false
	resources := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return manifest, resources, nil
		}
		if err != nil {
			return manifest, resources, err
		}
		if h.Name == "manifest.json" {
			ok, err := manifestValid(tr)
			if err != nil {
				return manifest, resources, err
			}
			manifest = ok
			continue
		}
		if strings.HasSuffix(h.Name, ".json") {
			resources++
		}
	}
}

// manifestValid 校验 manifest.json 内容格式为版本 1。
func manifestValid(tr io.Reader) (bool, error) {
	data, err := io.ReadAll(io.LimitReader(tr, 4096))
	if err != nil {
		return false, err
	}
	var m struct {
		Format int `json:"format"`
	}
	if json.Unmarshal(data, &m) != nil || m.Format != 1 {
		return false, nil
	}
	return true, nil
}

// buildGlobalChecks 生成跨场景全局检查。
func buildGlobalChecks(rep *report, ctx context.Context, opt options, serviceAlive, finalHealth bool) []checkResult {
	var checks []checkResult
	checks = append(checks, checkResult{Name: "全部场景通过", Passed: scenariosPassed(rep.Scenarios), Detail: scenarioFailureSummary(rep.Scenarios)})
	checks = append(checks, checkResult{Name: "结束时服务仍存活", Passed: serviceAlive, Detail: strconv.FormatBool(serviceAlive)})
	checks = append(checks, checkResult{Name: "结束时 healthz 200", Passed: finalHealth, Detail: strconv.FormatBool(finalHealth)})
	checks = append(checks, checkResult{Name: "未触发整体超时", Passed: ctx.Err() == nil, Detail: errString(ctx.Err())})
	checks = append(checks, checkResult{Name: "无 OOM 击杀", Passed: rep.Cgroup.OOMKillsDelta == 0, Detail: fmt.Sprintf("oom_kill_delta=%d", rep.Cgroup.OOMKillsDelta)})
	skip := func(ok bool, detail string) (bool, string) {
		if !opt.requireCgroup {
			return true, "skipped (require-cgroup=false): " + detail
		}
		return ok, detail
	}
	ok, detail := skip(rep.Cgroup.SwapMaxZero, fmt.Sprintf("swapMax=%s", ptrString(rep.Cgroup.MemorySwapMaxBytes)))
	checks = append(checks, checkResult{Name: "memory.swap.max 为 0", Passed: ok, Detail: detail})
	ok, detail = skip(rep.Cgroup.MemoryMaxBytes != nil && *rep.Cgroup.MemoryMaxBytes == 256<<20, fmt.Sprintf("memoryMax=%s", ptrString(rep.Cgroup.MemoryMaxBytes)))
	checks = append(checks, checkResult{Name: "内存上限 256MiB", Passed: ok, Detail: detail})
	ok, detail = skip(cpuQuotaIsOne(rep.Cgroup.CPUMax), rep.Cgroup.CPUMax)
	checks = append(checks, checkResult{Name: "CPU 配额 1 核", Passed: ok, Detail: detail})
	ok, detail = skip(cgroupMetricsPresent(rep.Cgroup), cgroupPresence(rep.Cgroup))
	checks = append(checks, checkResult{Name: "cgroup 指标可读", Passed: ok, Detail: detail})
	return checks
}

// scenariosPassed 判断全部场景是否通过。
func scenariosPassed(scenarios []scenarioResult) bool {
	if len(scenarios) == 0 {
		return false
	}
	for _, s := range scenarios {
		if !s.Passed {
			return false
		}
	}
	return true
}

// scenarioFailureSummary 汇总失败场景与检查。
func scenarioFailureSummary(scenarios []scenarioResult) string {
	var names []string
	for _, s := range scenarios {
		if !s.Passed {
			names = append(names, s.Name)
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return "failed scenarios: " + strings.Join(names, ", ")
}

// cpuQuotaIsOne 判断 cpu.max 配额是否等于 1 核。
func cpuQuotaIsOne(raw string) bool {
	fields := strings.Fields(raw)
	if len(fields) != 2 || fields[0] == "max" {
		return false
	}
	quota, err1 := strconv.ParseInt(fields[0], 10, 64)
	period, err2 := strconv.ParseInt(fields[1], 10, 64)
	return err1 == nil && err2 == nil && period > 0 && quota == period
}

// cgroupMetricsPresent 检查必需 cgroup 指标是否存在。
func cgroupMetricsPresent(c cgroupReport) bool {
	return c.Present && c.MemoryPeakBytes != nil && c.MemoryCurrentBytes != nil && c.MemoryMaxBytes != nil && c.MemorySwapMaxBytes != nil && c.CPUMax != ""
}

// cgroupPresence 返回指标缺失详情。
func cgroupPresence(c cgroupReport) string {
	return fmt.Sprintf("present=%v peak=%v current=%v max=%v swapMax=%v cpuMax=%q", c.Present, ptrString(c.MemoryPeakBytes), ptrString(c.MemoryCurrentBytes), ptrString(c.MemoryMaxBytes), ptrString(c.MemorySwapMaxBytes), c.CPUMax)
}

// ptrString 格式化可选整数。
func ptrString(v *int64) string {
	if v == nil {
		return "missing"
	}
	return strconv.FormatInt(*v, 10)
}

// errString 格式化错误。
func errString(err error) string {
	if err == nil {
		return "none"
	}
	return err.Error()
}

// finalizeReport 汇总全局状态码、失败项与缺口。
func finalizeReport(rep *report) {
	for _, s := range rep.Scenarios {
		for k, v := range s.StatusCounts {
			rep.OverallStatusCounts[k] += v
		}
	}
	rep.Failures = append(rep.Failures, collectFailures(rep.Checks)...)
	for _, s := range rep.Scenarios {
		for _, c := range s.Checks {
			if !c.Passed {
				rep.Failures = append(rep.Failures, s.Name+"/"+c.Name+": "+c.Detail)
			}
		}
	}
	rep.Gaps = append(rep.Gaps, defaultGaps()...)
	if rep.Mode != "long" {
		rep.Gaps = append(rep.Gaps, "本次未启用长模式（--long），未执行 ≥120 秒刷新/导出/快照并发重叠、周期采样与恢复一致性校验。")
	}
	rep.Passed = len(rep.Failures) == 0
}

// collectFailures 收集全局失败检查。
func collectFailures(checks []checkResult) []string {
	var out []string
	for _, c := range checks {
		if !c.Passed {
			out = append(out, c.Name+": "+c.Detail)
		}
	}
	return out
}

// defaultGaps 返回本次压测的已知缺口说明。
func defaultGaps() []string {
	return []string{
		"cgroup memory.peak 包含服务、负载驱动与页缓存；服务独立内存以 /proc/<pid>/status VmHWM 近似，非 Go 堆指标。",
		"仅使用 --network none 回环与合成数据，未覆盖真实外网源、Gist、WebAuthn、设备健康上报等外部路径。",
		"SSRF_BLOCK_PRIVATE=false 仅为容器内 127.0.0.1 mock 源验证远程刷新；生产默认 true 未在本次压测中验证。",
		"10 并发冷请求按 1 并发 + 4 队列预期出现 503 早拒绝；503 仅作为合规拒绝核验，不计为成功。",
		"磁盘增量为 /data 逻辑字节与容器文件系统可用空间差值，不是块级写入量。",
		"未覆盖 10000 节点上限、备份超限拒绝与人工 OOM 场景；OOM 计数为 0 仅表示本次未发生。",
		"长模式采样间隔 1 秒，峰值取采样点最大值而非瞬时精确峰值；磁盘增长为 /data 逻辑字节差值。",
	}
}

// writeReports 写出 JSON 报告与中文摘要。
func writeReports(rep *report, opt options) error {
	if err := os.MkdirAll(filepath.Dir(opt.reportPath), 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(opt.summaryPath), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(opt.reportPath, append(data, '\n'), 0644); err != nil {
		return err
	}
	return os.WriteFile(opt.summaryPath, []byte(renderSummary(rep)), 0644)
}

// renderSummary 生成中文 Markdown 摘要。
func renderSummary(rep *report) string {
	var b strings.Builder
	verdict := "FAIL"
	if rep.Passed {
		verdict = "PASS"
	}
	fmt.Fprintf(&b, "# Stepout 第15批隔离压测报告\n\n")
	fmt.Fprintf(&b, "**结论：%s**（模式 %s，用时 %.2f ms）\n\n", verdict, rep.Mode, rep.DurationMs)
	b.WriteString("## 环境与整机指标\n\n| 指标 | 值 |\n|---|---|\n")
	fmt.Fprintf(&b, "| memory.max | %s |\n", ptrString(rep.Cgroup.MemoryMaxBytes))
	fmt.Fprintf(&b, "| memory.peak（整容器） | %s |\n", ptrString(rep.Cgroup.MemoryPeakBytes))
	fmt.Fprintf(&b, "| memory.current（结束） | %s |\n", ptrString(rep.Cgroup.MemoryCurrentBytes))
	fmt.Fprintf(&b, "| memory.swap.max | %s |\n", ptrString(rep.Cgroup.MemorySwapMaxBytes))
	fmt.Fprintf(&b, "| cpu.max | %s |\n", rep.Cgroup.CPUMax)
	fmt.Fprintf(&b, "| oom_kill 增量 | %d |\n", rep.Cgroup.OOMKillsDelta)
	fmt.Fprintf(&b, "| memory.events 增量 | %s |\n", formatEventMap(rep.Cgroup.MemoryEventsDelta))
	fmt.Fprintf(&b, "| 服务 VmHWM | %d kB |\n", rep.Processes.ServiceVmHWMKB)
	fmt.Fprintf(&b, "| 服务采样最大 VmRSS | %d kB |\n", rep.Processes.ServiceSampledRSSKB)
	fmt.Fprintf(&b, "| 驱动 VmHWM | %d kB |\n", rep.Processes.DriverVmHWMKB)
	fmt.Fprintf(&b, "| /data 逻辑字节增量 | %d（%d -> %d） |\n", rep.Disk.DeltaBytes, rep.Disk.BytesBefore, rep.Disk.BytesAfter)
	fmt.Fprintf(&b, "| 文件系统可用空间变化 | %d 字节 |\n\n", rep.Disk.FSFreeAfter-rep.Disk.FSFreeBefore)
	b.WriteString("## 场景结果\n\n| 场景 | 节点 | 请求数 | 状态码分布 | P95(ms) | 结果 |\n|---|---|---|---|---|---|\n")
	for _, s := range rep.Scenarios {
		fmt.Fprintf(&b, "| %s | %d | %d | %s | %.2f | %s |\n", s.Name, s.NodeCount, s.Requests, formatStatusCounts(s.StatusCounts), s.LatencyMs.P95Ms, passLabel(s.Passed))
	}
	renderPhaseSection(&b, rep.Scenarios)
	renderLongSection(&b, rep.Long)
	b.WriteString("\n## 全局检查\n\n")
	for _, c := range rep.Checks {
		fmt.Fprintf(&b, "- [%s] %s：%s\n", passLabel(c.Passed), c.Name, c.Detail)
	}
	if len(rep.Failures) > 0 {
		b.WriteString("\n## 失败项\n\n")
		for _, f := range rep.Failures {
			fmt.Fprintf(&b, "- %s\n", f)
		}
	}
	if len(rep.Gaps) > 0 {
		b.WriteString("\n## 已知缺口\n\n")
		for _, g := range rep.Gaps {
			fmt.Fprintf(&b, "- %s\n", g)
		}
	}
	return b.String()
}

// renderPhaseSection 分别展示并发冷/热阶段的状态码分布、缓存命中与退避头。
func renderPhaseSection(b *strings.Builder, scenarios []scenarioResult) {
	var rows []string
	for _, s := range scenarios {
		if s.Cold != nil {
			rows = append(rows, fmt.Sprintf("| %s 冷 | %d | %s | %d | %s | %d | %.2f |", s.Name, s.Cold.Requests, formatStatusCounts(s.Cold.StatusCounts), s.Cold.CacheHits, formatRetryValues(s.Cold), s.Cold.MinRetryAfterSeconds, s.Cold.LatencyMs.P95Ms))
		}
		if s.Hot != nil {
			rows = append(rows, fmt.Sprintf("| %s 热 | %d | %s | %d | %s | %d | %.2f |", s.Name, s.Hot.Requests, formatStatusCounts(s.Hot.StatusCounts), s.Hot.CacheHits, formatRetryValues(s.Hot), s.Hot.MinRetryAfterSeconds, s.Hot.LatencyMs.P95Ms))
		}
	}
	if len(rows) == 0 {
		return
	}
	b.WriteString("\n## 并发冷/热分相\n\n| 阶段 | 请求数 | 状态码分布 | 缓存命中 | Retry-After | 最小退避(s) | P95(ms) |\n|---|---|---|---|---|---|---|\n")
	for _, row := range rows {
		b.WriteString(row + "\n")
	}
}

// formatRetryValues 格式化退避头取值列表。
func formatRetryValues(p *phaseReport) string {
	if len(p.RetryAfterValues) == 0 {
		return "-"
	}
	return strings.Join(p.RetryAfterValues, ",")
}

// renderLongSection 展示长模式重叠压测的时长、采样、增长与各阶段统计。
func renderLongSection(b *strings.Builder, lr *longReport) {
	if lr == nil || !lr.Enabled {
		return
	}
	b.WriteString("\n## 长模式重叠结果\n\n| 指标 | 值 |\n|---|---|\n")
	fmt.Fprintf(b, "| 运行时长 | %.2f s（下限 %d s） |\n", lr.ActualDurationSeconds, lr.MinDurationSeconds)
	fmt.Fprintf(b, "| 工作协程重叠 | %d ms |\n", lr.OverlapMs)
	fmt.Fprintf(b, "| 周期采样数 | %d |\n", len(lr.Samples))
	fmt.Fprintf(b, "| memory.current 采样峰值 | %d |\n", lr.PeakMemoryCurrentBytes)
	fmt.Fprintf(b, "| 服务 VmRSS 采样峰值 | %d kB |\n", lr.PeakServiceRssKb)
	fmt.Fprintf(b, "| /data 起始/结束/增长 | %d / %d / %d 字节 |\n", lr.DataBytesStart, lr.DataBytesEnd, lr.DataBytesGrowth)
	fmt.Fprintf(b, "| 文件数起始/结束 | %d / %d |\n", lr.DataFilesStart, lr.DataFilesEnd)
	b.WriteString("\n| 阶段 | 请求数 | 状态码分布 | 缓存命中 | P95(ms) |\n|---|---|---|---|---|\n")
	for _, row := range []struct {
		name string
		p    *phaseReport
	}{{"导出", lr.Export}, {"刷新", lr.Refresh}, {"快照", lr.Snapshot}, {"拥塞", lr.Saturation}} {
		if row.p == nil {
			continue
		}
		fmt.Fprintf(b, "| %s | %d | %s | %d | %.2f |\n", row.name, row.p.Requests, formatStatusCounts(row.p.StatusCounts), row.p.CacheHits, row.p.LatencyMs.P95Ms)
	}
}

// passLabel 返回 PASS/FAIL 文本。
func passLabel(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}

// formatStatusCounts 稳定格式化状态码分布。
func formatStatusCounts(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, _ := strconv.Atoi(keys[i])
		b, _ := strconv.Atoi(keys[j])
		return a < b
	})
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+":"+strconv.Itoa(m[k]))
	}
	return strings.Join(parts, " ")
}

// formatEventMap 格式化 memory.events 增量。
func formatEventMap(m map[string]int64) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+strconv.FormatInt(m[k], 10))
	}
	return strings.Join(parts, " ")
}
