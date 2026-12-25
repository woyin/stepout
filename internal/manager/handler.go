package manager

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/script-hub-org/script-hub/internal/cache"
	"github.com/script-hub-org/script-hub/internal/grants"
	"github.com/script-hub-org/script-hub/internal/groups"
	"github.com/script-hub-org/script-hub/internal/subextras"
	"github.com/script-hub-org/script-hub/internal/subscription"
	"github.com/script-hub-org/script-hub/internal/types"
)

type FetchFunc func(context.Context, string, map[string]string, io.Writer) error
type Config struct {
	Gate                chan struct{}
	MaxQueue            int
	GistToken           string
	BackendKey          string
	DataDir             string
	CacheDir            string
	MaxBytes            int64
	SourceMaxBytes      int64
	SourceRetryCooldown time.Duration
	Concurrency         int
	Timeout             time.Duration
	Version             string
	Cache               *cache.Cache
	Fetch               FetchFunc
	FetchConditional    ConditionalFetchFunc
	CacheTTL            time.Duration
	StaleTTL            time.Duration
}
type flight struct {
	forced bool
	done   chan struct{}
	err    error
	body   types.ResponseData
}
type Handler struct {
	groups            *groups.Store
	grants            *grants.Store
	extras            *subextras.Store
	accessLog         accessLog
	jobs              sync.WaitGroup
	scheduled         map[string]*scheduledJob
	prepMu            sync.Mutex
	preparations      map[string]*preparation
	cfg               Config
	store             *Store
	key               [32]byte
	slots             chan struct{}
	readSlots         chan struct{}
	compatSlots       chan struct{}
	foregroundWaiters atomic.Int64
	wake              chan struct{}
	mu                sync.Mutex
	flights           map[string]*flight
	sourceMu          sync.Mutex
	sourceFlights     map[string]*sourceFlight
	sourceFailures    map[string]time.Time
	stats             managerStats
	runtime           *runtimeState
	bgMu              sync.Mutex
	bgCancel          context.CancelFunc
	bgDone            chan struct{}
	nextBackup        time.Time
	refreshFlights    map[string]*flight
	notifications     *notificationStore
	notifyCh          chan notifyEvent
	notifyDone        chan struct{}
	notifyClient      *http.Client
	notifyDedupe      notifyDeduper
	personalLinks     *PersonalLinks
}

func New(cfg Config) (*Handler, error) {
	if len(cfg.BackendKey) < 32 || len(cfg.BackendKey) > 128 || strings.Trim(cfg.BackendKey, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		return nil, errors.New("MANAGER_BACKEND_KEY must contain 32–128 random URL-safe characters")
	}
	data, err := canonicalPath(cfg.DataDir)
	if err != nil || cfg.DataDir == "" {
		return nil, errors.New("invalid management data directory")
	}
	if cfg.CacheDir != "" {
		c, err := canonicalPath(cfg.CacheDir)
		if err != nil {
			return nil, err
		}
		if data == c || strings.HasPrefix(data, c+string(filepath.Separator)) || strings.HasPrefix(c, data+string(filepath.Separator)) {
			return nil, errors.New("management data directory and cache directory must not overlap")
		}
	}
	if err := applyConfigDefaults(&cfg); err != nil {
		return nil, err
	}
	store, err := NewStore(data, cfg.MaxBytes)
	if err != nil {
		return nil, err
	}
	h := &Handler{
		cfg: cfg, store: store, key: sha256.Sum256([]byte(cfg.BackendKey)),
		slots:       make(chan struct{}, cfg.Concurrency),
		readSlots:   make(chan struct{}, max(16, min(128, cfg.Concurrency*8))),
		compatSlots: make(chan struct{}, min(2, cfg.Concurrency)),
		wake:        make(chan struct{}, 1),
		scheduled:   map[string]*scheduledJob{}, preparations: map[string]*preparation{},
		flights: map[string]*flight{}, refreshFlights: map[string]*flight{},
		sourceFlights: map[string]*sourceFlight{}, sourceFailures: map[string]time.Time{},
		notifications: newNotificationStore(filepath.Join(data, "notify", "settings.json")),
		notifyCh:      make(chan notifyEvent, notifyQueueSize),
	}
	if err = h.initStepout(cfg.Gate, data); err != nil {
		return nil, err
	}
	h.nextBackup = store.nextBackupCheck()
	h.runtime, err = newRuntimeState(data)
	if err != nil {
		return nil, err
	}
	return h, nil
}

// applyConfigDefaults 为未显式配置的限额与超时补充默认值，并拒绝超出上限的取值。
func applyConfigDefaults(cfg *Config) error {
	if cfg.SourceMaxBytes <= 0 {
		cfg.SourceMaxBytes = MaxDocumentBytes
	}
	if cfg.SourceMaxBytes > MaxDocumentBytes {
		return errors.New("management sources cannot exceed 8 MiB")
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 2
	}
	if cfg.Concurrency > 35 {
		return errors.New("management concurrency cannot exceed 35")
	}
	if cfg.SourceRetryCooldown <= 0 {
		cfg.SourceRetryCooldown = 30 * time.Second
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 60 * time.Second
	}
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = 24 * time.Hour
	}
	if cfg.StaleTTL < 0 {
		cfg.StaleTTL = 0
	} else if cfg.StaleTTL == 0 {
		cfg.StaleTTL = 24 * time.Hour
	}
	return nil
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", strictContentSecurityPolicy)
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) > 0 && parts[0] == "share" {
		h.routeShare(w, r, parts)
		return
	}
	// The original Sub-Store namespace has a different /api/files contract.
	// Keep it under /<Backend Key>, separate from the existing native UI API.
	if len(parts) > 0 && parts[0] != "manage" {
		key := sha256.Sum256([]byte(parts[0]))
		if subtle.ConstantTimeCompare(key[:], h.key[:]) != 1 {
			http.NotFound(w, r)
			return
		}
		if !h.validOrigin(w, r) {
			return
		}
		h.compat(w, r, 1)
		return
	}
	if len(parts) < 2 || parts[0] != "manage" {
		http.NotFound(w, r)
		return
	}
	key := sha256.Sum256([]byte(parts[1]))
	if subtle.ConstantTimeCompare(key[:], h.key[:]) != 1 {
		http.NotFound(w, r)
		return
	}
	if !h.validOrigin(w, r) {
		return
	}
	if h.compatAlias(w, r, parts) {
		return
	}
	if len(parts) == 2 {
		h.redirectLegacyPage(w, r)
		return
	}
	if len(parts) < 4 || parts[2] != "api" {
		http.NotFound(w, r)
		return
	}
	if h.adminExtra(w, r, parts) {
		return
	}
	if parts[3] == "capabilities" && len(parts) == 4 && r.Method == http.MethodGet {
		h.json(w, http.StatusOK, subscription.Capabilities())
		return
	}
	kind := parts[3]
	if kind != "subscriptions" && kind != "files" {
		http.NotFound(w, r)
		return
	}
	if len(parts) == 4 {
		switch r.Method {
		case http.MethodGet:
			rows, err := h.store.List(kind)
			if err != nil {
				h.storeError(w, err)
				return
			}
			h.json(w, http.StatusOK, rows)
		case http.MethodPost:
			var spec Spec
			if !h.decode(w, r, &spec) {
				return
			}
			record, err := h.store.Save(kind, "", spec)
			if err != nil {
				h.storeError(w, err)
				return
			}
			h.json(w, http.StatusCreated, publicRecord(record))
		default:
			h.method(w)
		}
		return
	}
	if !h.dispatchVersionOrReject(w, r, kind, parts) {
		return
	}
	id := parts[4]
	if len(parts) == 6 {
		switch parts[5] {
		case "refresh":
			if r.Method != http.MethodPost {
				h.method(w)
				return
			}
			if !h.jsonRequest(w, r) {
				return
			}
			gated, release, ok := h.acquire(w, r)
			if !ok {
				return
			}
			defer release()
			r = gated
			record, err := h.store.Get(kind, id)
			if err != nil {
				h.storeError(w, err)
				return
			}
			if err = h.refreshResource(r.Context(), record); err != nil {
				h.error(w, 422, "one or more refresh targets failed")
				return
			}
			h.current(record, func() {
				var before int
				_ = h.runtime.update(record, func(status *ResourceStatus) {
					before = status.Failures
					status.Failures = 0
					if record.Spec.Refresh.Enabled {
						delay := interval(record)
						status.NextRun = time.Now().UTC().Add(delay + jitter(record, delay))
					}
				})
				h.notifyRefreshOutcome(record, before, 0)
			})
			h.json(w, 200, h.runtime.get(record))

		case "export":
			if r.Method != http.MethodGet {
				h.method(w)
				return
			}
			r = r.WithContext(withManagementExport(r.Context()))
			h.handleExport(w, r, kind, id, "", r.URL.Query().Get("refresh") == "true")
		case "share":
			if r.Method != http.MethodPost && r.Method != http.MethodDelete {
				h.method(w)
				return
			}
			if !h.jsonRequest(w, r) {
				return
			}
			token, err := h.store.Share(kind, id, r.Method == http.MethodDelete)
			if err != nil {
				h.storeError(w, err)
				return
			}
			if token == "" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			h.json(w, http.StatusOK, map[string]string{"path": "/share/" + kind + "/" + id + "/" + token})
		default:
			http.NotFound(w, r)
		}
		return
	}
	switch r.Method {
	case http.MethodGet:
		record, err := h.store.Get(kind, id)
		if err != nil {
			h.storeError(w, err)
			return
		}
		w.Header().Set("ETag", `"`+revision(record)+`"`)
		h.json(w, http.StatusOK, publicRecord(record))
	case http.MethodPut:
		var spec Spec
		if !h.decodeScopedUpdate(w, r, kind, id, &spec) {
			return
		}
		expected := strings.Trim(r.Header.Get("If-Match"), "\"")
		if expected == "" {
			h.error(w, http.StatusPreconditionRequired, "If-Match resource version is required")
			return
		}
		record, err := h.store.SaveVersion(kind, id, spec, expected)
		if err != nil {
			h.storeError(w, err)
			return
		}
		w.Header().Set("ETag", `"`+revision(record)+`"`)
		h.json(w, http.StatusOK, publicRecord(record))
	case http.MethodDelete:
		if !h.jsonRequest(w, r) {
			return
		}
		if err := h.store.Delete(kind, id); err != nil {
			h.storeError(w, err)
			return
		}
		if kind == "subscriptions" {
			h.invalidatePersonalSubscriptions(id)
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		h.method(w)
	}
}

// strictContentSecurityPolicy 是管理接口与旧入口重定向共用的严格 CSP，不再允许内联脚本或样式。
const strictContentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// redirectLegacyPage 把旧 /manage/<key>/ 书签固定跳到同源工作台，不携带密钥或查询串，也不读取请求主机。
func (h *Handler) redirectLegacyPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.method(w)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Location", "/studio/")
	w.WriteHeader(http.StatusTemporaryRedirect)
}

func publicRecord(r Record) any {
	return struct {
		Version   string    `json:"version"`
		ID        string    `json:"id"`
		Kind      string    `json:"kind"`
		Spec      Spec      `json:"spec"`
		UpdatedAt time.Time `json:"updatedAt"`
		Shared    bool      `json:"shared"`
	}{revision(r), r.ID, r.Kind, r.Spec, r.UpdatedAt, r.ShareDigest != ""}
}
func (h *Handler) share(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) != 4 || r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	if r.URL.Query().Get("refresh") != "" {
		h.error(w, http.StatusForbidden, "share links cannot force refresh")
		return
	}
	h.handleExport(w, r, parts[1], parts[2], parts[3], false)
}
func (h *Handler) writeExport(w http.ResponseWriter, r *http.Request, rd types.ResponseData, state string) {
	ctx := r.Context()
	// A slow client must not hold a private export slot indefinitely.
	controller := http.NewResponseController(w)
	if deadline, ok := ctx.Deadline(); ok {
		_ = controller.SetWriteDeadline(deadline)
		defer controller.SetWriteDeadline(time.Time{})
	}
	if rd.File != nil {
		defer rd.File.Close()
	}
	if ct := rd.Headers["Content-Type"]; ct != "" {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	if flow := rd.Headers["Subscription-Userinfo"]; flow != "" {
		w.Header().Set("Subscription-Userinfo", flow)
	}
	w.Header().Set("X-ScriptHub-Cache", state)
	if generated := rd.Headers["Generated-At"]; generated != "" {
		w.Header().Set("X-ScriptHub-Generated-At", generated)
	}
	if state == "STALE" {
		w.Header().Set("X-ScriptHub-Stale", "true")
		w.Header().Set("Warning", `110 - "Response is stale"`)
	}
	// Keep all exports as data; file content is never served as HTML/JavaScript.
	if rd.File != nil {
		io.Copy(w, rd.File.Reader())
	} else {
		io.WriteString(w, rd.Body)
	}
}

// export 按目标、格式与导出选项执行缓存、flight 合并、强刷与 stale 回退；零值选项保持旧语义。
func (h *Handler) export(ctx context.Context, r Record, target string, force bool, format string, opts exportOptions) (types.ResponseData, string, error) {
	key := outputKeyMode(r, target, format, opts)
	started := time.Now()
	defer func() { h.stats.observe("export", time.Since(started)) }()
	ctx = withSourceValidation(ctx)
	if force {
		ctx = context.WithValue(ctx, refreshSourceKey{}, time.Now())
	}
	if !force {
		if rd, ok := h.cfg.Cache.Get(key); ok {
			h.stats.outputHits.Add(1)
			return rd, "HIT", nil
		}
	}
	h.mu.Lock()
	if existing := h.flights[key]; existing != nil {
		h.mu.Unlock()
		select {
		case <-ctx.Done():
			return types.ResponseData{}, "", ctx.Err()
		case <-existing.done:
		}
		// A force request may share another force, but must revalidate after an
		// ordinary conversion that only reused a fresh source file.
		if force && !existing.forced {
			return h.export(ctx, r, target, true, format, opts)
		}
		if existing.err != nil {
			return h.exportFailureModeWith(r, target, format, force, existing.err, opts)
		}
		rd, err := h.result(key, existing)
		state := "MISS"
		if force {
			state = "REFRESH"
		}
		if h.cfg.Cache == nil {
			state = "BYPASS"
		}
		return rd, state, err
	}
	h.stats.outputMisses.Add(1)
	f := &flight{done: make(chan struct{}), forced: force}
	h.flights[key] = f
	h.mu.Unlock()
	if r.Kind == "subscriptions" {
		if _, prepared := ctx.Value(preparedNodesKey{}).([]subscription.Node); !prepared {
			nodes, release, err := h.prepare(ctx, r, force)
			if err != nil {
				f.err = err
				h.note(r, target, started, err)
			} else {
				ctx = context.WithValue(ctx, preparedNodesKey{}, nodes)
				f.body, f.err = h.produce(ctx, r, key, target, format, opts)
				release()
			}
		} else {
			f.body, f.err = h.produce(ctx, r, key, target, format, opts)
		}
	} else {
		f.body, f.err = h.produce(ctx, r, key, target, format, opts)
	}
	h.mu.Lock()
	delete(h.flights, key)
	close(f.done)
	h.mu.Unlock()
	if f.err != nil {
		return h.exportFailureModeWith(r, target, format, force, f.err, opts)
	}
	rd, err := h.result(key, f)
	state := "MISS"
	if force {
		state = "REFRESH"
	}
	if h.cfg.Cache == nil {
		state = "BYPASS"
	}
	return rd, state, err
}
func (h *Handler) result(key string, f *flight) (types.ResponseData, error) {
	if h.cfg.Cache == nil || f.body.Headers != nil || f.body.File != nil || f.body.Body != "" {
		return f.body, nil
	}
	rd, ok := h.cfg.Cache.Get(key)
	if !ok {
		rd, ok = h.cfg.Cache.GetRetained(key)
	}
	if !ok {
		return types.ResponseData{}, cache.ErrUnavailable
	}
	return rd, nil
}

// produce 按目标、格式与导出选项生成内容并通过既有发布策略写入缓存；零值选项保持旧语义。
func (h *Handler) produce(ctx context.Context, r Record, key, target, format string, opts exportOptions) (out types.ResponseData, err error) {
	started := time.Now().UTC()
	defer func() { h.note(r, target, started, err) }()
	if err := ctx.Err(); err != nil {
		return types.ResponseData{}, err
	}

	rd := types.ResponseData{Status: http.StatusOK, Headers: map[string]string{"Content-Type": "text/plain; charset=utf-8"}}
	if r.Kind == "files" {
		if r.Spec.Source == "local" {
			rd.Body = r.Spec.Content
		} else if h.cfg.Cache != nil {
			ws, err := h.cfg.Cache.Workspace(key)
			if err != nil {
				return types.ResponseData{}, err
			}
			f, err := ws.Create()
			if err != nil {
				ws.Close()
				return types.ResponseData{}, err
			}
			if err := h.fetch(ctx, r.Spec.URLs[0], r.Spec.Headers, f); err != nil {
				f.Close()
				ws.Close()
				return types.ResponseData{}, err
			}
			info, err := f.Stat()
			if err != nil {
				f.Close()
				ws.Close()
				return types.ResponseData{}, err
			}
			rd.File = types.NewFileBody(f.File, 0, info.Size(), ws.Close)
		} else {
			var b bytes.Buffer
			if err := h.fetch(ctx, r.Spec.URLs[0], r.Spec.Headers, &b); err != nil {
				return types.ResponseData{}, err
			}
			rd.Body = b.String()
		}
	} else {
		all, err := h.readNodes(ctx, r)
		if err != nil {
			return types.ResponseData{}, err
		}
		if err := ctx.Err(); err != nil {
			return types.ResponseData{}, err
		}
		rd, err = h.renderWith(r, all, key, target, format, opts)
		if err != nil {
			return types.ResponseData{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		closeBody(rd)
		return types.ResponseData{}, err
	}
	return h.publishOutput(ctx, r, key, rd)
}

type budgetWriter struct {
	dst  io.Writer
	left int64
}

func (w *budgetWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.left {
		return 0, errors.New("source data limit exceeded")
	}
	n, err := w.dst.Write(p)
	w.left -= int64(n)
	return n, err
}
func (h *Handler) fetchRaw(ctx context.Context, source string, headers map[string]string, dst io.Writer) error {
	if h.cfg.Fetch == nil {
		return errors.New("remote source fetching is unavailable")
	}
	limit := &budgetWriter{dst: dst, left: h.cfg.SourceMaxBytes}
	if err := h.cfg.Fetch(ctx, source, headers, limit); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, cache.ErrCapacity) || errors.Is(err, cache.ErrUnavailable) {
			return err
		}
		return errors.New("remote source failed or exceeded size limit")
	}
	return nil
}
func (h *Handler) decode(w http.ResponseWriter, r *http.Request, value any) bool {
	if !h.jsonRequest(w, r) {
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxDocumentBytes)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil {
		h.error(w, http.StatusBadRequest, "invalid JSON request or body exceeds 8 MiB")
		return false
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		h.error(w, http.StatusBadRequest, "exactly one JSON document is required")
		return false
	}
	return true
}
func (h *Handler) jsonRequest(w http.ResponseWriter, r *http.Request) bool {
	if strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]) != "application/json" {
		h.error(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return false
	}
	return true
}
func (h *Handler) json(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func (h *Handler) error(w http.ResponseWriter, status int, message string) {
	h.json(w, status, map[string]string{"error": message})
}
func (h *Handler) method(w http.ResponseWriter) {
	h.error(w, http.StatusMethodNotAllowed, "method not allowed")
}
func (h *Handler) storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrConflict):
		h.error(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrNotFound):
		http.NotFound(w, nil)
	case errors.Is(err, ErrInvalid):
		h.error(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrLimit):
		h.error(w, http.StatusInsufficientStorage, "management data limit exceeded")
	default:
		h.error(w, http.StatusInternalServerError, "management storage operation failed")
	}
}

// Resolve existing parent symlinks before checking directory separation.
func canonicalPath(path string) (string, error) {
	if path == "" {
		return "", errors.New("empty path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(abs)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return "", err
		}
		tail = append(tail, filepath.Base(abs))
		abs = parent
	}
}

// Gate before loading records and constructing cache keys: local subscription bodies
// must not be duplicated by an unbounded number of concurrent share requests.
func (h *Handler) acquire(w http.ResponseWriter, r *http.Request) (*http.Request, func(), bool) {
	ctx, cancel := context.WithTimeout(r.Context(), h.cfg.Timeout)
	if waiters := h.foregroundWaiters.Add(1); h.cfg.MaxQueue > 0 && int(waiters) > h.cfg.MaxQueue {
		h.foregroundWaiters.Add(-1)
		cancel()
		w.Header().Set("Retry-After", "2")
		h.error(w, 503, "queue full")
		return r, func() {}, false
	}
	defer func() { h.foregroundWaiters.Add(-1); h.signal() }()
	if ctx.Err() != nil {
		cancel()
		h.error(w, http.StatusRequestTimeout, "export cancelled")
		return r, func() {}, false
	}
	select {
	case h.slots <- struct{}{}:
		return r.WithContext(ctx), func() { <-h.slots; cancel(); h.signal() }, true
	case <-ctx.Done():
		cancel()
		status := http.StatusGatewayTimeout
		if errors.Is(ctx.Err(), context.Canceled) {
			status = http.StatusRequestTimeout
		}
		h.error(w, status, "export queue timed out or cancelled")
		return r, func() {}, false
	}
}

type preparedNodesKey struct{}

func (h *Handler) readNodes(ctx context.Context, r Record) ([]subscription.Node, error) {
	nodes, _, err := h.readNodesTracked(ctx, r, false)
	return nodes, err
}

// outputKey 返回缺省格式下的旧输出缓存键，保持旧缓存行为不变。
func outputKey(r Record, target string) string {
	return outputKeyMode(r, target, exportFormatLegacy)
}

// exportFailure 保留旧签名，按缺省格式处理导出失败与 stale 回退。
func (h *Handler) exportFailure(r Record, target string, force bool, err error) (types.ResponseData, string, error) {
	return h.exportFailureMode(r, target, exportFormatLegacy, force, err)
}

// exportFailureMode 按目标与格式独立回退保留的旧成品，避免不同格式串用。
func (h *Handler) exportFailureMode(r Record, target, format string, force bool, err error) (types.ResponseData, string, error) {
	return h.exportFailureModeWith(r, target, format, force, err, exportOptions{})
}

// exportFailureModeWith 按选项隔离 stale 回退成品，避免不同选项共用旧输出。
func (h *Handler) exportFailureModeWith(r Record, target, format string, force bool, err error, opts exportOptions) (types.ResponseData, string, error) {
	h.stats.exportErrors.Add(1)
	if !force && !r.Spec.Refresh.DisableStale && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrConflict) {
		if current, e := h.store.Meta(r.Kind, r.ID); e == nil && revision(current.record()) == revision(r) {
			if rd, ok := h.cfg.Cache.GetRetained(outputKeyMode(r, target, format, opts)); ok {
				if h.staleOutputAllowed(rd, r) {
					h.stats.staleResponses.Add(1)
					return rd, "STALE", nil
				}
				closeBody(rd)
			}
		}
	}
	return types.ResponseData{}, "", err
}

func (h *Handler) validOrigin(w http.ResponseWriter, r *http.Request) bool {
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		if err != nil || u.Host != r.Host || u.Scheme != scheme || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			h.error(w, http.StatusForbidden, "cross-origin management request rejected")
			return false
		}
	}
	return true
}
