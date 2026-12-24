// 长模式压测：并发重叠导出/刷新/快照、周期采样、错误响应与恢复一致性校验。
// 仅使用 Go 标准库，仅访问回环服务与容器内 /data。
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

// longSample 是一次周期性采样的整机与进程指标。
type longSample struct {
	OffsetMs           int64 `json:"offsetMs"`
	MemoryCurrentBytes int64 `json:"memoryCurrentBytes,omitempty"`
	ServiceRssKb       int64 `json:"serviceRssKb,omitempty"`
	DataBytes          int64 `json:"dataBytes"`
	DataFiles          int   `json:"dataFiles"`
}

// longReport 汇总长模式重叠压测的时长、采样、增长与各阶段统计。
type longReport struct {
	Enabled                bool         `json:"enabled"`
	MinDurationSeconds     int          `json:"minDurationSeconds"`
	ActualDurationSeconds  float64      `json:"actualDurationSeconds"`
	OverlapMs              int64        `json:"overlapMs"`
	Samples                []longSample `json:"samples"`
	PeakMemoryCurrentBytes int64        `json:"peakMemoryCurrentBytes"`
	PeakServiceRssKb       int64        `json:"peakServiceRssKb"`
	DataBytesStart         int64        `json:"dataBytesStart"`
	DataBytesEnd           int64        `json:"dataBytesEnd"`
	DataBytesGrowth        int64        `json:"dataBytesGrowth"`
	DataFilesStart         int          `json:"dataFilesStart"`
	DataFilesEnd           int          `json:"dataFilesEnd"`
	Export                 *phaseReport `json:"export"`
	Refresh                *phaseReport `json:"refresh"`
	Snapshot               *phaseReport `json:"snapshot"`
	Saturation             *phaseReport `json:"saturation"`
}

// longCounters 记录长模式单个工作协程的迭代、失败与运行区间。
type longCounters struct {
	iterations int
	failures   int
	firstErr   string
	started    time.Time
	ended      time.Time
}

// recordFailure 记录首次失败详情并累计失败次数。
func (c *longCounters) recordFailure(detail string) {
	c.failures++
	if c.firstErr == "" {
		c.firstErr = detail
	}
}

// longOutcome 是单个长模式工作协程的阶段结果。
type longOutcome struct {
	phase    *phaseReport
	counters longCounters
}

// longTarget 描述一个导出目标路径、节点计数子串与期望节点数。
type longTarget struct {
	path   string
	needle string
	want   int64
}

// summarize 根据采样计算峰值与磁盘增长。
func (l *longReport) summarize(samples []longSample) {
	if len(samples) == 0 {
		return
	}
	l.DataBytesStart = samples[0].DataBytes
	l.DataFilesStart = samples[0].DataFiles
	l.DataBytesEnd = samples[len(samples)-1].DataBytes
	l.DataFilesEnd = samples[len(samples)-1].DataFiles
	for _, s := range samples {
		if s.MemoryCurrentBytes > l.PeakMemoryCurrentBytes {
			l.PeakMemoryCurrentBytes = s.MemoryCurrentBytes
		}
		if s.ServiceRssKb > l.PeakServiceRssKb {
			l.PeakServiceRssKb = s.ServiceRssKb
		}
	}
	l.DataBytesGrowth = l.DataBytesEnd - l.DataBytesStart
}

// scenarioLong 在长模式中并发重叠运行导出、刷新与快照，并周期采样与校验错误响应。
func (r *runner) scenarioLong() scenarioResult {
	s := newScenario("long-overlap", "long", 0)
	started := time.Now()
	deadline := started.Add(r.longMin)
	s.Note = fmt.Sprintf("minDuration=%s", r.longMin)
	exportOut := make([]longOutcome, 2)
	var refreshOut, snapshotOut longOutcome
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p, c := r.longExportWorker(deadline, i)
			exportOut[i] = longOutcome{phase: p, counters: c}
		}(i)
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		p, c := r.longRefreshWorker(deadline)
		refreshOut = longOutcome{phase: p, counters: c}
	}()
	go func() {
		defer wg.Done()
		p, c := r.longSnapshotWorker(deadline)
		snapshotOut = longOutcome{phase: p, counters: c}
	}()
	samplesCh := make(chan []longSample, 1)
	go func() { samplesCh <- r.collectLongSamples(deadline, started) }()
	wg.Wait()
	samples := <-samplesCh
	lr := &longReport{Enabled: true, MinDurationSeconds: int(r.longMin / time.Second), ActualDurationSeconds: round2(time.Since(started).Seconds()), Samples: samples, Export: mergeOutcomes(exportOut), Refresh: refreshOut.phase, Snapshot: snapshotOut.phase}
	lr.OverlapMs = outcomeOverlap([]longOutcome{exportOut[0], exportOut[1], refreshOut, snapshotOut})
	lr.summarize(samples)
	r.longReport = lr
	r.longChecks(&s, lr, exportOut, refreshOut, snapshotOut)
	r.checkBasicErrorResponses(&s)
	r.verifyLongSaturation(&s)
	r.verifyRestoreConsistency(&s)
	s.finalize()
	return s
}

// longChecks 汇总长模式时长、重叠、各阶段成功率与指标增长断言。
func (r *runner) longChecks(s *scenarioResult, lr *longReport, exportOut []longOutcome, refreshOut, snapshotOut longOutcome) {
	s.addCheck("长模式运行时长达到下限", lr.ActualDurationSeconds >= r.longMin.Seconds(), fmt.Sprintf("actual=%.2fs min=%.2fs", lr.ActualDurationSeconds, r.longMin.Seconds()))
	s.addCheck("导出/刷新/快照并发重叠", lr.OverlapMs > 0, fmt.Sprintf("overlapMs=%d", lr.OverlapMs))
	exportFailures, exportIters := 0, 0
	for _, o := range exportOut {
		exportFailures += o.counters.failures
		exportIters += o.counters.iterations
	}
	s.addCheck("导出持续成功", exportFailures == 0 && exportIters > 0, fmt.Sprintf("iterations=%d failures=%d first=%s", exportIters, exportFailures, firstFailure(exportOut)))
	s.addCheck("刷新持续成功", refreshOut.counters.failures == 0 && refreshOut.counters.iterations > 0, fmt.Sprintf("iterations=%d failures=%d first=%s", refreshOut.counters.iterations, refreshOut.counters.failures, refreshOut.counters.firstErr))
	s.addCheck("快照持续成功且含 manifest 与资源", snapshotOut.counters.failures == 0 && snapshotOut.counters.iterations > 0, fmt.Sprintf("iterations=%d failures=%d first=%s", snapshotOut.counters.iterations, snapshotOut.counters.failures, snapshotOut.counters.firstErr))
	s.addCheck("周期采样数量足够", len(lr.Samples) >= int(r.longMin/time.Second), fmt.Sprintf("samples=%d min=%d", len(lr.Samples), int(r.longMin/time.Second)))
	s.addCheck("内存采样峰值未超过 256MiB", lr.PeakMemoryCurrentBytes > 0 && lr.PeakMemoryCurrentBytes <= 256<<20, fmt.Sprintf("peakMemory=%d peakRss=%dKB", lr.PeakMemoryCurrentBytes, lr.PeakServiceRssKb))
	s.addCheck("磁盘增长受控", lr.DataBytesGrowth >= 0 && lr.DataBytesGrowth <= 128<<20, fmt.Sprintf("growth=%d bytes files=%d->%d", lr.DataBytesGrowth, lr.DataFilesStart, lr.DataFilesEnd))
}

// firstFailure 返回导出工作协程的首次失败详情。
func firstFailure(outs []longOutcome) string {
	for _, o := range outs {
		if o.counters.firstErr != "" {
			return o.counters.firstErr
		}
	}
	return ""
}

// mergeOutcomes 合并多个导出工作协程的阶段统计。
func mergeOutcomes(outs []longOutcome) *phaseReport {
	dst := newPhaseReport()
	for _, o := range outs {
		mergePhase(dst, o.phase)
	}
	return dst.finalize()
}

// mergePhase 将一个阶段的请求、状态码、命中与耗时合并进目标阶段。
func mergePhase(dst, src *phaseReport) {
	dst.Requests += src.Requests
	for k, v := range src.StatusCounts {
		dst.StatusCounts[k] += v
	}
	dst.CacheHits += src.CacheHits
	dst.durations = append(dst.durations, src.durations...)
	dst.RetryAfterValues = append(dst.RetryAfterValues, src.RetryAfterValues...)
}

// outcomeOverlap 计算一组工作协程运行区间的重叠毫秒数。
func outcomeOverlap(outs []longOutcome) int64 {
	starts := make([]time.Time, len(outs))
	ends := make([]time.Time, len(outs))
	for i, o := range outs {
		starts[i] = o.counters.started
		ends[i] = o.counters.ended
	}
	return overlapMillis(starts, ends)
}

// overlapMillis 计算多个工作协程运行区间的重叠毫秒数，无重叠返回负值。
func overlapMillis(starts, ends []time.Time) int64 {
	if len(starts) == 0 || len(starts) != len(ends) {
		return -1
	}
	maxStart := starts[0]
	minEnd := ends[0]
	for i := range starts {
		if starts[i].After(maxStart) {
			maxStart = starts[i]
		}
		if ends[i].Before(minEnd) {
			minEnd = ends[i]
		}
	}
	return minEnd.Sub(maxStart).Milliseconds()
}

// longExportTargets 返回长模式导出目标，覆盖订阅、JS 与组合订阅。
func (r *runner) longExportTargets() []longTarget {
	a, b := 500, 1000
	if r.short {
		a, b = 100, 500
	}
	return []longTarget{
		{"/api/v1/subscriptions/" + r.resources[a].ID + "/export?target=clash", "s" + strconv.Itoa(a) + "-node-", int64(a)},
		{"/api/v1/subscriptions/" + r.resources[b].ID + "/export?target=uri", "s" + strconv.Itoa(b) + "-node-", int64(b)},
		{"/api/v1/subscriptions/" + r.resources[-a].ID + "/export?target=clash", "js-jsbase-node-", int64(a)},
		{"/api/v1/download/collection/stress-col?target=clash", "s" + strconv.Itoa(a) + "-node-", int64(a)},
	}
}

// longExportWorker 在长模式中持续导出订阅与组合，统计阶段结果与失败。
func (r *runner) longExportWorker(deadline time.Time, idx int) (*phaseReport, longCounters) {
	p := newPhaseReport()
	c := longCounters{started: time.Now()}
	targets := r.longExportTargets()
	for time.Now().Before(deadline) && r.ctx.Err() == nil {
		t := targets[(c.iterations+idx)%len(targets)]
		res, err := r.api.doStream(r.ctx, t.path, countNeedle(t.needle))
		p.add(res.Status, res.Duration, res.Cache, res.RetryAfter)
		c.iterations++
		if err != nil || res.Status != 200 || res.Count != t.want {
			c.recordFailure(fmt.Sprintf("path=%s status=%d count=%d want=%d err=%v", t.path, res.Status, res.Count, t.want, err))
		}
	}
	c.ended = time.Now()
	return p.finalize(), c
}

// longRefreshWorker 在长模式中周期性刷新本地订阅并统计结果。
func (r *runner) longRefreshWorker(deadline time.Time) (*phaseReport, longCounters) {
	p := newPhaseReport()
	c := longCounters{started: time.Now()}
	a := 500
	if r.short {
		a = 100
	}
	id := r.resources[a].ID
	for time.Now().Before(deadline) && r.ctx.Err() == nil {
		status, body, _, dur, err := r.api.doJSON(r.ctx, http.MethodPost, "/api/v1/subscriptions/"+id+"/refresh", map[string]any{})
		p.add(status, dur, "", "")
		c.iterations++
		if err != nil || status != 200 {
			c.recordFailure(fmt.Sprintf("refresh status=%d err=%v body=%s", status, err, truncate(string(body), 120)))
		}
		time.Sleep(1500 * time.Millisecond)
	}
	c.ended = time.Now()
	return p.finalize(), c
}

// longSnapshotWorker 在长模式中周期性创建、下载并检查备份快照。
func (r *runner) longSnapshotWorker(deadline time.Time) (*phaseReport, longCounters) {
	p := newPhaseReport()
	c := longCounters{started: time.Now()}
	dst := r.backupTmp + ".long"
	for time.Now().Before(deadline) && r.ctx.Err() == nil {
		status, body, _, dur, err := r.api.doJSON(r.ctx, http.MethodPost, "/api/v1/backups", map[string]any{})
		p.add(status, dur, "", "")
		c.iterations++
		name := parseBackupName(body)
		if err != nil || status != http.StatusCreated || name == "" {
			c.recordFailure(fmt.Sprintf("backup status=%d err=%v body=%s", status, err, truncate(string(body), 120)))
			time.Sleep(2 * time.Second)
			continue
		}
		if detail := r.downloadInspect(dst, name); detail != "" {
			c.recordFailure(detail)
		}
		time.Sleep(3 * time.Second)
	}
	c.ended = time.Now()
	return p.finalize(), c
}

// downloadInspect 下载指定快照并校验 tar.gz 含 manifest 与资源条目。
func (r *runner) downloadInspect(dst, name string) string {
	dl, err := r.downloadToFile("/api/v1/backups/"+name, dst)
	if err != nil || dl.Status != 200 {
		return fmt.Sprintf("download status=%d err=%v", dl.Status, err)
	}
	manifest, resources, ierr := inspectBackup(dst)
	_ = os.Remove(dst)
	if ierr != nil || !manifest || resources < 1 {
		return fmt.Sprintf("inspect manifest=%v resources=%d err=%v", manifest, resources, ierr)
	}
	return ""
}

// parseBackupName 从创建备份响应中解析快照名称。
func parseBackupName(body []byte) string {
	var info struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(body, &info) != nil {
		return ""
	}
	return info.Name
}

// collectLongSamples 在长模式运行期间每秒采集一次整机与磁盘指标。
func (r *runner) collectLongSamples(deadline, started time.Time) []longSample {
	var samples []longSample
	for {
		samples = append(samples, r.captureSample(started))
		if !time.Now().Before(deadline) || r.ctx.Err() != nil {
			return samples
		}
		time.Sleep(time.Second)
	}
}

// captureSample 采集一次 cgroup 内存、服务 RSS 与 /data 磁盘指标。
func (r *runner) captureSample(started time.Time) longSample {
	disk := measureDisk(r.dataDir)
	sample := longSample{OffsetMs: time.Since(started).Milliseconds(), DataBytes: disk.bytes, DataFiles: disk.files}
	if v, ok := readCgroupInt(r.cgroupRoot, "memory.current"); ok {
		sample.MemoryCurrentBytes = v
	}
	sample.ServiceRssKb = readProcStatus("/proc/" + strconv.Itoa(r.pid) + "/status")["VmRSS"]
	return sample
}

// verifyLongSaturation 在长模式中制造冷导出拥塞，校验 503 退避头与退避后重试成功。
func (r *runner) verifyLongSaturation(s *scenarioResult) {
	nodes := 1000
	if r.short {
		nodes = 500
	}
	const count = 8
	ids := make([]string, count)
	prefixes := make([]string, count)
	for i := 0; i < count; i++ {
		prefixes[i] = fmt.Sprintf("sat%02d", i)
		res, status, err := r.createSubscription(specPayload{Name: fmt.Sprintf("stress-sat-%02d", i), Source: "local", Content: buildClashContent(prefixes[i], nodes)})
		s.addStatus(status)
		if err != nil || status != http.StatusCreated || res.ID == "" {
			s.addCheck("创建拥塞订阅", false, fmt.Sprintf("i=%d status=%d err=%v", i, status, err))
			return
		}
		ids[i] = res.ID
		r.created++
	}
	s.addCheck("创建拥塞订阅", true, fmt.Sprintf("count=%d nodes=%d", count, nodes))
	out := r.launchCold(ids, prefixes, nodes)
	p := newPhaseReport()
	var c coldCounts
	for _, o := range out {
		s.addStatus(o.status)
		s.addDuration(o.duration)
		p.add(o.status, o.duration, o.cache, o.retry)
		c.observe(o, nodes)
	}
	r.longReport.Saturation = p.finalize()
	s.addCheck("长模式拥塞早拒绝为 503 且带 Retry-After", c.rejections >= 1 && c.badRetry == 0, fmt.Sprintf("rejections=%d missingRetryAfter=%d minRetryAfter=%d", c.rejections, c.badRetry, c.minRetrySeconds))
	s.addCheck("长模式拥塞无其他状态码", c.unexpected == 0 && c.badBody == 0, fmt.Sprintf("unexpected=%d badBody=%d", c.unexpected, c.badBody))
	r.retryAfterBackoff(s, c, nodes)
}

// verifyRestoreConsistency 在长模式末尾校验备份恢复前后导出内容完全一致。
func (r *runner) verifyRestoreConsistency(s *scenarioResult) {
	targets := r.longExportTargets()
	before, ok := r.digestTargets(s, targets, "恢复前导出摘要")
	if !ok {
		return
	}
	name, expected, ok := r.createLongBackup(s)
	if !ok {
		return
	}
	dst := r.backupTmp + ".restore"
	defer os.Remove(dst)
	if !r.downloadAndInspect(s, name, dst, expected) {
		return
	}
	r.restoreAndCompare(s, dst, targets, before, expected)
}

// digestTargets 计算一组导出目标的 sha256 摘要与节点数，并断言计数正确。
func (r *runner) digestTargets(s *scenarioResult, targets []longTarget, label string) ([]string, bool) {
	out := make([]string, len(targets))
	for i, t := range targets {
		digest, count, err := r.exportDigest(t.path, t.needle)
		if err != nil || count != t.want {
			s.addCheck(label, false, fmt.Sprintf("path=%s count=%d want=%d err=%v", t.path, count, t.want, err))
			return nil, false
		}
		out[i] = digest
	}
	s.addCheck(label, true, fmt.Sprintf("targets=%d", len(targets)))
	return out, true
}

// createLongBackup 创建恢复用快照并返回名称与期望资源数。
func (r *runner) createLongBackup(s *scenarioResult) (string, int, bool) {
	expected := r.created
	status, body, _, dur, err := r.api.doJSON(r.ctx, http.MethodPost, "/api/v1/backups", map[string]any{})
	s.addStatus(status)
	s.addDuration(dur)
	if err != nil || status != http.StatusCreated {
		s.addCheck("恢复前创建快照 201", false, fmt.Sprintf("status=%d err=%v", status, err))
		return "", expected, false
	}
	name := parseBackupName(body)
	if name == "" {
		s.addCheck("解析快照名称", false, truncate(string(body), 120))
		return "", expected, false
	}
	s.addCheck("恢复前创建快照 201", true, "name="+name)
	return name, expected, true
}

// downloadAndInspect 下载恢复快照并校验 tar.gz 含 manifest 与期望资源数。
func (r *runner) downloadAndInspect(s *scenarioResult, name, dst string, expected int) bool {
	dl, derr := r.downloadToFile("/api/v1/backups/"+name, dst)
	s.addStatus(dl.Status)
	s.addDuration(dl.Duration)
	manifest, resources, ierr := inspectBackup(dst)
	ok := derr == nil && dl.Status == 200 && ierr == nil && manifest && resources == expected
	s.addCheck("恢复快照 tar.gz 含 manifest 与资源", ok, fmt.Sprintf("status=%d manifest=%v resources=%d expected=%d err=%v/%v", dl.Status, manifest, resources, expected, derr, ierr))
	return ok
}

// restoreAndCompare 上传快照恢复并逐目标比对恢复前后导出摘要。
func (r *runner) restoreAndCompare(s *scenarioResult, dst string, targets []longTarget, before []string, expected int) {
	status, body, err := r.api.postFile(r.ctx, "/api/v1/restore", dst, "application/gzip")
	s.addStatus(status)
	var out struct {
		Restored int `json:"restored"`
	}
	_ = json.Unmarshal(body, &out)
	ok := err == nil && status == 200 && out.Restored == expected
	s.addCheck("恢复快照 200 且资源数一致", ok, fmt.Sprintf("status=%d restored=%d expected=%d err=%v", status, out.Restored, expected, err))
	for i, t := range targets {
		digest, count, e := r.exportDigest(t.path, t.needle)
		match := e == nil && count == t.want && digest == before[i]
		s.addCheck("恢复后导出内容一致-"+strconv.Itoa(i), match, fmt.Sprintf("count=%d want=%d digestMatch=%v err=%v", count, t.want, digest == before[i], e))
	}
}

// exportDigest 流式计算导出内容的 sha256 摘要与节点计数。
func (r *runner) exportDigest(path, needle string) (string, int64, error) {
	h := sha256.New()
	counter := newNeedleCounter([]string{needle})
	consume := func(src io.Reader) (int64, error) {
		return counter.consume(io.TeeReader(src, h))
	}
	res, err := r.api.doStream(r.ctx, path, consume)
	if err != nil {
		return "", res.Count, err
	}
	if res.Status != 200 {
		return "", res.Count, fmt.Errorf("status %d", res.Status)
	}
	return hex.EncodeToString(h.Sum(nil)), res.Count, nil
}
