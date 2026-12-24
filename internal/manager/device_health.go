package manager

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// 设备健康反馈存储的边界与格式常量。
const (
	deviceHealthDirName       = "device-health"
	deviceHealthFileName      = "devices.json"
	deviceHealthVersion       = 1
	deviceHealthMaxDevices    = 128
	deviceHealthMaxFileBytes  = 2 << 20
	deviceHealthMaxNameBytes  = 128
	deviceHealthMaxSamples    = 128
	deviceHealthMaxDaySamples = 64
	deviceHealthMaxDays       = 7
	deviceHealthMaxLatencyMs  = 600000
	deviceHealthReportLimit   = 20
	deviceHealthReportWindow  = time.Minute
	deviceHealthTokenPrefix   = "dvc_"
	deviceHealthMaxStores     = 16
	deviceHealthLockStripes   = 32
	deviceHealthMaxBodyBytes  = 1 << 10
	deviceHealthIDBytes       = 16
)

// 设备健康反馈的哨兵错误，用于映射管理端与客户端响应状态。
var (
	errDeviceHealthUnknown     = errors.New("device health: unknown device token")
	errDeviceHealthRateLimited = errors.New("device health: report rate limited")
	errDeviceHealthStorage     = errors.New("device health: storage unavailable")
)

// deviceHealthRecord 是磁盘与内存中保存的单个设备健康记录，只含令牌摘要与统计。
type deviceHealthRecord struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Digest     string            `json:"digest"`
	CreatedAt  int64             `json:"createdAt"`
	LastSeenAt int64             `json:"lastSeenAt"`
	Checks     int               `json:"checks"`
	Successes  int               `json:"successes"`
	Samples    []int             `json:"samples"`
	Days       []deviceHealthDay `json:"days"`
}

// deviceHealthDay 是按 UTC 自然日聚合的设备健康统计。
type deviceHealthDay struct {
	Day       string `json:"day"`
	Checks    int    `json:"checks"`
	Successes int    `json:"successes"`
	Samples   []int  `json:"samples"`
}

// deviceHealthFile 是设备健康存储的磁盘文件结构。
type deviceHealthFile struct {
	Version int                   `json:"version"`
	Devices []*deviceHealthRecord `json:"devices"`
}

// deviceHealthView 是对管理端返回的脱敏设备视图。
type deviceHealthView struct {
	ID         string                `json:"id"`
	Name       string                `json:"name"`
	LastSeenAt string                `json:"lastSeenAt"`
	Checks     int                   `json:"checks"`
	Successes  int                   `json:"successes"`
	MedianMs   int                   `json:"medianMs"`
	History    []deviceHealthDayView `json:"history"`
}

// deviceHealthDayView 是对管理端返回的按天统计视图。
type deviceHealthDayView struct {
	Day       string `json:"day"`
	Checks    int    `json:"checks"`
	Successes int    `json:"successes"`
	MedianMs  int    `json:"medianMs"`
}

// deviceHealthWindow 是内存中的每设备固定窗口限频状态。
type deviceHealthWindow struct {
	Start time.Time
	Count int
}

// deviceHealthStore 是并发安全、持久化的设备健康反馈存储。
type deviceHealthStore struct {
	mu      sync.Mutex
	dir     string
	path    string
	devices []*deviceHealthRecord
	windows map[string]*deviceHealthWindow
}

// deviceHealthStripeLocks 按存储文件路径分片，固定数量的同步对象实现有界按路径同步。
var deviceHealthStripeLocks [deviceHealthLockStripes]sync.Mutex

// deviceHealthFileLock 返回指定存储路径对应的分片锁。
func deviceHealthFileLock(path string) *sync.Mutex {
	sum := sha256.Sum256([]byte(path))
	return &deviceHealthStripeLocks[int(sum[0])%deviceHealthLockStripes]
}

// deviceHealthRegistry 按数据目录复用存储实例，避免重复打开同一文件。
var deviceHealthRegistry = struct {
	mu    sync.Mutex
	order []string
	items map[string]*deviceHealthStore
}{items: map[string]*deviceHealthStore{}}

// deviceHealthStoreFor 返回数据目录对应的存储实例，首次使用时打开并载入磁盘数据。
func deviceHealthStoreFor(dataDir string) (*deviceHealthStore, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errDeviceHealthStorage
	}
	dir := filepath.Join(dataDir, deviceHealthDirName)
	deviceHealthRegistry.mu.Lock()
	defer deviceHealthRegistry.mu.Unlock()
	if s, ok := deviceHealthRegistry.items[dir]; ok {
		return s, nil
	}
	s, err := openDeviceHealthStore(dir)
	if err != nil {
		return nil, err
	}
	deviceHealthRegistry.items[dir] = s
	deviceHealthRegistry.order = append(deviceHealthRegistry.order, dir)
	if len(deviceHealthRegistry.order) > deviceHealthMaxStores {
		oldest := deviceHealthRegistry.order[0]
		deviceHealthRegistry.order = deviceHealthRegistry.order[1:]
		delete(deviceHealthRegistry.items, oldest)
	}
	return s, nil
}

// openDeviceHealthStore 创建 0700 存储目录并载入既有设备健康数据。
func openDeviceHealthStore(dir string) (*deviceHealthStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("%w: 创建目录失败", errDeviceHealthStorage)
	}
	s := &deviceHealthStore{dir: dir, path: filepath.Join(dir, deviceHealthFileName), windows: map[string]*deviceHealthWindow{}}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// load 在分片锁内读取磁盘文件并校验边界，缺失文件视为空存储。
func (s *deviceHealthStore) load() error {
	lock := deviceHealthFileLock(s.path)
	lock.Lock()
	defer lock.Unlock()
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: 读取失败", errDeviceHealthStorage)
	}
	if len(data) > deviceHealthMaxFileBytes {
		return fmt.Errorf("%w: 文件过大", errDeviceHealthStorage)
	}
	var file deviceHealthFile
	if err := json.Unmarshal(data, &file); err != nil {
		return fmt.Errorf("%w: 数据损坏", errDeviceHealthStorage)
	}
	if file.Version != deviceHealthVersion || len(file.Devices) > deviceHealthMaxDevices {
		return fmt.Errorf("%w: 数据版本或数量异常", errDeviceHealthStorage)
	}
	s.devices = file.Devices
	return nil
}

// persistLocked 在持锁状态下原子写回磁盘文件，保持 0600 权限与大小上限。
func (s *deviceHealthStore) persistLocked() error {
	data, err := json.Marshal(deviceHealthFile{Version: deviceHealthVersion, Devices: s.devices})
	if err != nil {
		return fmt.Errorf("%w: 编码失败", errDeviceHealthStorage)
	}
	if len(data) > deviceHealthMaxFileBytes {
		return fmt.Errorf("%w: 数据超过上限", errDeviceHealthStorage)
	}
	lock := deviceHealthFileLock(s.path)
	lock.Lock()
	defer lock.Unlock()
	return deviceHealthWriteAtomic(s.dir, s.path, data)
}

// deviceHealthWriteAtomic 写入临时文件并原子替换目标文件，随后同步目录元数据。
func deviceHealthWriteAtomic(dir, path string, data []byte) error {
	tmp, err := os.CreateTemp(dir, ".device-health-*.tmp")
	if err != nil {
		return fmt.Errorf("%w: 创建临时文件失败", errDeviceHealthStorage)
	}
	name := tmp.Name()
	if err := deviceHealthWriteTemp(tmp, data, name); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("%w: 替换文件失败", errDeviceHealthStorage)
	}
	return deviceHealthSyncDir(dir)
}

// deviceHealthWriteTemp 设置 0600 权限后写入并同步临时文件。
func deviceHealthWriteTemp(f *os.File, data []byte, name string) error {
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		_ = os.Remove(name)
		return fmt.Errorf("%w: 设置权限失败", errDeviceHealthStorage)
	}
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(name)
		return fmt.Errorf("%w: 写入失败", errDeviceHealthStorage)
	}
	return nil
}

// deviceHealthSyncDir 同步目录元数据，平台不支持时忽略。
func deviceHealthSyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("%w: 打开目录失败", errDeviceHealthStorage)
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ENOTSUP) {
		return fmt.Errorf("%w: 同步目录失败", errDeviceHealthStorage)
	}
	return nil
}

// deviceHealthID 生成独立的随机设备标识。
func deviceHealthID() (string, error) {
	var buf [deviceHealthIDBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

// create 生成高熵设备令牌并只保存其摘要，明文仅在返回值中交付一次。
func (s *deviceHealthStore) create(name string, now time.Time) (deviceHealthView, string, error) {
	raw, err := randomToken()
	if err != nil {
		return deviceHealthView{}, "", errDeviceHealthStorage
	}
	id, err := deviceHealthID()
	if err != nil {
		return deviceHealthView{}, "", errDeviceHealthStorage
	}
	token := deviceHealthTokenPrefix + raw
	rec := &deviceHealthRecord{ID: id, Name: name, Digest: digest(token), CreatedAt: now.Unix()}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.devices) >= deviceHealthMaxDevices {
		return deviceHealthView{}, "", fmt.Errorf("%w: 设备数量已达上限", errDeviceHealthStorage)
	}
	s.devices = append(s.devices, rec)
	if err := s.persistLocked(); err != nil {
		s.devices = s.devices[:len(s.devices)-1]
		return deviceHealthView{}, "", err
	}
	return deviceHealthViewOf(rec, now), token, nil
}

// revoke 按设备 ID 撤销记录并删除其摘要，持久化失败时回滚内存状态。
func (s *deviceHealthStore) revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, rec := range s.devices {
		if rec.ID != id {
			continue
		}
		original := append([]*deviceHealthRecord(nil), s.devices...)
		win, hadWin := s.windows[id]
		s.devices = append(s.devices[:i], s.devices[i+1:]...)
		delete(s.windows, id)
		if err := s.persistLocked(); err != nil {
			s.devices = original
			if hadWin {
				s.windows[id] = win
			}
			return err
		}
		return nil
	}
	return ErrNotFound
}

// list 返回按 ID 排序的脱敏设备视图快照。
func (s *deviceHealthStore) list(now time.Time) []deviceHealthView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]deviceHealthView, 0, len(s.devices))
	for _, rec := range s.devices {
		out = append(out, deviceHealthViewOf(rec, now))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// deviceHealthViewOf 将记录转换为含最近 7 天按天统计的管理端视图。
func deviceHealthViewOf(rec *deviceHealthRecord, now time.Time) deviceHealthView {
	return deviceHealthView{
		ID:         rec.ID,
		Name:       rec.Name,
		LastSeenAt: deviceHealthTime(rec.LastSeenAt),
		Checks:     rec.Checks,
		Successes:  rec.Successes,
		MedianMs:   deviceHealthMedian(rec.Samples),
		History:    deviceHealthHistory(rec.Days, now),
	}
}

// deviceHealthHistory 返回最近 7 天（UTC）按天升序统计，无数据的天补零。
func deviceHealthHistory(days []deviceHealthDay, now time.Time) []deviceHealthDayView {
	byDay := make(map[string]deviceHealthDay, len(days))
	for _, d := range days {
		byDay[d.Day] = d
	}
	today := now.UTC().Truncate(24 * time.Hour)
	out := make([]deviceHealthDayView, 0, deviceHealthMaxDays)
	for i := deviceHealthMaxDays - 1; i >= 0; i-- {
		key := today.AddDate(0, 0, -i).Format("2006-01-02")
		d := byDay[key]
		out = append(out, deviceHealthDayView{Day: key, Checks: d.Checks, Successes: d.Successes, MedianMs: deviceHealthMedian(d.Samples)})
	}
	return out
}

// deviceHealthMedian 计算整数样本中位数，空样本返回 0。
func deviceHealthMedian(samples []int) int {
	if len(samples) == 0 {
		return 0
	}
	sorted := append([]int(nil), samples...)
	sort.Ints(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

// deviceHealthTime 将 Unix 秒转换为 RFC3339 字符串，零值返回空串。
func deviceHealthTime(unix int64) string {
	if unix <= 0 {
		return ""
	}
	return time.Unix(unix, 0).UTC().Format(time.RFC3339)
}

// report 按设备令牌定位记录、执行限频并累加统计，持久化失败时回滚统计与限频窗口。
func (s *deviceHealthStore) report(token string, ok bool, latencyMs int, now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.findByTokenLocked(token)
	if rec == nil {
		return 0, errDeviceHealthUnknown
	}
	snapshot := deviceHealthCloneRecord(rec)
	win, hadWin := s.windows[rec.ID]
	retry := s.limitLocked(rec.ID, now)
	if retry > 0 {
		if hadWin {
			s.windows[rec.ID] = win
		} else {
			delete(s.windows, rec.ID)
		}
		return retry, errDeviceHealthRateLimited
	}
	deviceHealthApply(rec, ok, latencyMs, now)
	if err := s.persistLocked(); err != nil {
		*rec = *snapshot
		if hadWin {
			s.windows[rec.ID] = win
		} else {
			delete(s.windows, rec.ID)
		}
		return 0, err
	}
	return 0, nil
}

// deviceHealthCloneRecord 深拷贝设备记录，用于持久化失败时恢复内存统计。
func deviceHealthCloneRecord(rec *deviceHealthRecord) *deviceHealthRecord {
	clone := *rec
	clone.Samples = append([]int(nil), rec.Samples...)
	clone.Days = make([]deviceHealthDay, len(rec.Days))
	for i, d := range rec.Days {
		d.Samples = append([]int(nil), d.Samples...)
		clone.Days[i] = d
	}
	return &clone
}

// findByTokenLocked 以常量时间比较令牌摘要定位设备记录。
func (s *deviceHealthStore) findByTokenLocked(token string) *deviceHealthRecord {
	want := []byte(digest(token))
	for _, rec := range s.devices {
		if subtle.ConstantTimeCompare(want, []byte(rec.Digest)) == 1 {
			return rec
		}
	}
	return nil
}

// limitLocked 执行每设备固定窗口限频，超限时返回建议重试秒数。
func (s *deviceHealthStore) limitLocked(id string, now time.Time) int {
	win := s.windows[id]
	if win == nil || now.Sub(win.Start) >= deviceHealthReportWindow {
		s.windows[id] = &deviceHealthWindow{Start: now, Count: 1}
		return 0
	}
	if win.Count >= deviceHealthReportLimit {
		secs := int((deviceHealthReportWindow - now.Sub(win.Start)) / time.Second)
		if secs < 1 {
			secs = 1
		}
		return secs
	}
	win.Count++
	return 0
}

// deviceHealthApply 将一次上报累加到总量、最近样本与当天按天统计。
func deviceHealthApply(rec *deviceHealthRecord, ok bool, latencyMs int, now time.Time) {
	latency := deviceHealthClampLatency(latencyMs)
	rec.Checks++
	if ok {
		rec.Successes++
	}
	rec.LastSeenAt = now.Unix()
	rec.Samples = deviceHealthAppendSample(rec.Samples, latency, deviceHealthMaxSamples)
	rec.Days = deviceHealthUpdateDay(rec.Days, now, ok, latency)
}

// deviceHealthClampLatency 将延迟限制在 0 到上限之间。
func deviceHealthClampLatency(v int) int {
	if v < 0 {
		return 0
	}
	if v > deviceHealthMaxLatencyMs {
		return deviceHealthMaxLatencyMs
	}
	return v
}

// deviceHealthAppendSample 追加样本并保留最新的上限条数。
func deviceHealthAppendSample(samples []int, v, max int) []int {
	samples = append(samples, v)
	if len(samples) > max {
		samples = append([]int(nil), samples[len(samples)-max:]...)
	}
	return samples
}

// deviceHealthUpdateDay 更新当天统计并裁剪超过 7 天的历史。
func deviceHealthUpdateDay(days []deviceHealthDay, now time.Time, ok bool, latency int) []deviceHealthDay {
	key := now.UTC().Format("2006-01-02")
	cutoff := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -(deviceHealthMaxDays - 1)).Format("2006-01-02")
	out := make([]deviceHealthDay, 0, len(days)+1)
	found := false
	for _, d := range days {
		if d.Day < cutoff {
			continue
		}
		if d.Day == key {
			d.Checks++
			if ok {
				d.Successes++
			}
			d.Samples = deviceHealthAppendSample(d.Samples, latency, deviceHealthMaxDaySamples)
			found = true
		}
		out = append(out, d)
	}
	if !found {
		day := deviceHealthDay{Day: key, Checks: 1, Samples: []int{latency}}
		if ok {
			day.Successes = 1
		}
		out = append(out, day)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day < out[j].Day })
	return out
}

// isDeviceHealthAdminPath 判断工作台路径是否属于设备健康管理端点或其子路径。
func isDeviceHealthAdminPath(path string) bool {
	if path == "/api/v1/health-devices" {
		return true
	}
	return strings.HasPrefix(path, "/api/v1/health-devices/")
}

// deviceHealthAdminRouteValid 仅接受集合路径或单 ID 路径，拒绝尾斜杠与多级路径。
func deviceHealthAdminRouteValid(path string) bool {
	if path == "/api/v1/health-devices" {
		return true
	}
	id, found := strings.CutPrefix(path, "/api/v1/health-devices/")
	return found && deviceHealthIDValid(id)
}

// deviceHealthIDValid 校验单个设备 ID 只含安全字符且长度受限。
func deviceHealthIDValid(id string) bool {
	if id == "" || len(id) > 128 || strings.ContainsAny(id, "/\\") {
		return false
	}
	for _, c := range id {
		if !deviceHealthIDRune(c) {
			return false
		}
	}
	return true
}

// deviceHealthIDRune 判断字符是否为字母数字、下划线或连字符。
func deviceHealthIDRune(c rune) bool {
	if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
		return true
	}
	return c == '_' || c == '-'
}

// deviceHealthPathAmbiguous 拒绝带原始路径、查询串或重复鉴权与空间头的请求。
func deviceHealthPathAmbiguous(r *http.Request) bool {
	if r.URL.RawPath != "" || r.URL.Opaque != "" || r.URL.RawQuery != "" {
		return true
	}
	return len(r.Header.Values("Authorization")) > 1 || len(r.Header.Values("X-Stepout-Space")) > 1
}

// deviceHealthStudio 在工作台鉴权后精确分发设备健康管理请求。
func (h *Handler) deviceHealthStudio(w http.ResponseWriter, r *http.Request) {
	if deviceHealthPathAmbiguous(r) {
		h.error(w, http.StatusBadRequest, "ambiguous request")
		return
	}
	if !deviceHealthAdminRouteValid(r.URL.Path) {
		h.subStoreError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "ResourceNotFoundError", "resource does not exist")
		return
	}
	h.DeviceHealth(w, r)
}

// DeviceHealth 分发设备健康反馈的管理端与客户端接口。
func (h *Handler) DeviceHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	parts := deviceHealthPathParts(r.URL.Path)
	switch {
	case len(parts) > 0 && parts[0] == "health-devices":
		h.deviceHealthAdmin(w, r, parts[1:])
	case len(parts) == 1 && parts[0] == "health-report":
		h.deviceHealthReport(w, r)
	default:
		h.subStoreMethod(w)
	}
}

// deviceHealthPathParts 去除 /api/v1 或 /api 前缀后拆分路径片段。
func deviceHealthPathParts(path string) []string {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return nil
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) >= 2 && parts[0] == "api" && parts[1] == "v1" {
		return parts[2:]
	}
	if parts[0] == "api" {
		return parts[1:]
	}
	return parts
}

// deviceHealthAdmin 处理管理端设备列表、签发与撤销。
func (h *Handler) deviceHealthAdmin(w http.ResponseWriter, r *http.Request, rest []string) {
	if !h.validOrigin(w, r) {
		return
	}
	store, err := deviceHealthStoreFor(h.cfg.DataDir)
	if err != nil {
		h.error(w, http.StatusServiceUnavailable, "device health storage unavailable")
		return
	}
	switch {
	case len(rest) == 0 && r.Method == http.MethodGet:
		h.json(w, http.StatusOK, store.list(time.Now().UTC()))
	case len(rest) == 0 && r.Method == http.MethodPost:
		h.deviceHealthCreate(w, r, store)
	case len(rest) == 1 && r.Method == http.MethodDelete:
		h.deviceHealthRevoke(w, store, rest[0])
	default:
		h.subStoreMethod(w)
	}
}

// deviceHealthCreate 校验设备名称后签发仅交付一次的令牌。
func (h *Handler) deviceHealthCreate(w http.ResponseWriter, r *http.Request, store *deviceHealthStore) {
	var in struct {
		Name string `json:"name"`
	}
	if !h.deviceHealthDecode(w, r, &in, deviceHealthMaxBodyBytes) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if !deviceHealthValidName(name) {
		h.error(w, http.StatusBadRequest, "invalid device name")
		return
	}
	view, token, err := store.create(name, time.Now().UTC())
	if err != nil {
		h.error(w, http.StatusServiceUnavailable, "device health storage unavailable")
		return
	}
	h.json(w, http.StatusOK, map[string]string{"id": view.ID, "token": token})
}

// deviceHealthRevoke 按设备 ID 撤销授权，未知 ID 返回 404。
func (h *Handler) deviceHealthRevoke(w http.ResponseWriter, store *deviceHealthStore, id string) {
	err := store.revoke(id)
	if errors.Is(err, ErrNotFound) {
		h.error(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		h.error(w, http.StatusServiceUnavailable, "device health storage unavailable")
		return
	}
	h.json(w, http.StatusOK, map[string]string{"status": "success"})
}

// deviceHealthReport 仅接受独立设备令牌上报自身状态，拒绝未知字段与超限请求。
func (h *Handler) deviceHealthReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.subStoreMethod(w)
		return
	}
	token, ok := deviceHealthBearer(r)
	if !ok {
		h.deviceHealthUnauthorized(w)
		return
	}
	store, err := deviceHealthStoreFor(h.cfg.DataDir)
	if err != nil {
		h.error(w, http.StatusServiceUnavailable, "device health storage unavailable")
		return
	}
	var in struct {
		Ok        *bool `json:"ok"`
		LatencyMs *int  `json:"latencyMs"`
	}
	if !h.deviceHealthDecode(w, r, &in, deviceHealthMaxBodyBytes) {
		return
	}
	if in.Ok == nil || in.LatencyMs == nil {
		h.error(w, http.StatusBadRequest, "ok and latencyMs are required")
		return
	}
	h.deviceHealthApplyReport(w, store, token, *in.Ok, *in.LatencyMs)
}

// deviceHealthApplyReport 执行上报并把存储错误映射为对应响应。
func (h *Handler) deviceHealthApplyReport(w http.ResponseWriter, store *deviceHealthStore, token string, ok bool, latencyMs int) {
	retry, err := store.report(token, ok, latencyMs, time.Now().UTC())
	switch {
	case errors.Is(err, errDeviceHealthRateLimited):
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		h.error(w, http.StatusTooManyRequests, "too many reports")
	case errors.Is(err, errDeviceHealthUnknown):
		h.deviceHealthUnauthorized(w)
	case err != nil:
		h.error(w, http.StatusServiceUnavailable, "device health storage unavailable")
	default:
		h.json(w, http.StatusOK, map[string]string{"status": "success"})
	}
}

// deviceHealthUnauthorized 返回缺少或无效设备令牌的 401 响应。
func (h *Handler) deviceHealthUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	h.error(w, http.StatusUnauthorized, "device token required")
}

// deviceHealthBearer 提取并校验 Authorization 中的独立设备 Bearer 令牌。
func deviceHealthBearer(r *http.Request) (string, bool) {
	header := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	if token == "" || len(token) > 256 || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}

// deviceHealthValidName 校验设备名称长度并拒绝控制字符。
func deviceHealthValidName(name string) bool {
	if name == "" || len(name) > deviceHealthMaxNameBytes {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// deviceHealthDecode 以严格模式解析单个 JSON 文档，拒绝未知字段与超限正文。
func (h *Handler) deviceHealthDecode(w http.ResponseWriter, r *http.Request, out any, limit int64) bool {
	if strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]) != "application/json" {
		h.error(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		h.deviceHealthDecodeError(w, err)
		return false
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		h.error(w, http.StatusBadRequest, "exactly one JSON document is required")
		return false
	}
	return true
}

// deviceHealthDecodeError 区分正文超限与格式错误。
func (h *Handler) deviceHealthDecodeError(w http.ResponseWriter, err error) {
	var limitErr *http.MaxBytesError
	if errors.As(err, &limitErr) {
		h.error(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	h.error(w, http.StatusBadRequest, "invalid JSON request body")
}
