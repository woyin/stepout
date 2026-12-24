package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/script-hub-org/script-hub/internal/config"
	"github.com/script-hub-org/script-hub/internal/httpclient"
	"github.com/script-hub-org/script-hub/internal/manager"
)

// spaceState 保存可热更新的子站配置，字段均由全局互斥锁保护。
type spaceState struct {
	key  string
	host string
}

// spaceStore 是 Server 外部状态表，用于在不改 Server 结构体的前提下扩展字段。
var (
	spaceMu     sync.RWMutex
	spaceStates = map[*Server]*spaceState{}
)

// spaceFile 描述持久化到磁盘的空间配置文件结构。
type spaceFile struct {
	SubStoreKey  string `json:"subStoreKey"`
	SubStoreHost string `json:"subStoreHost"`
}

// spacePayload 描述 GET /api/v1/spaces 的响应结构。
type spacePayload struct {
	Main     spaceEndpoint `json:"main"`
	Substore spaceEndpoint `json:"substore"`
}

// spaceEndpoint 描述单个站点的访问入口配置。
type spaceEndpoint struct {
	Host           string  `json:"host"`
	BackendURLPath string  `json:"backendUrlPath"`
	Enabled        *bool   `json:"enabled,omitempty"`
	Key            *string `json:"key,omitempty"`
}

// spacesPath 返回空间配置文件在管理数据目录下的完整路径。
func spacesPath(cfg *config.Config) string {
	return filepath.Join(cfg.ManagerDataDir, "stepout-spaces.json")
}

// loadSpaceSettings 读取持久化空间配置，文件存在时覆盖环境变量初始值。
func loadSpaceSettings(cfg *config.Config) (string, string, error) {
	key, host := cfg.SubStoreKey, cfg.SubStoreHost
	raw, err := os.ReadFile(spacesPath(cfg))
	if err != nil {
		if os.IsNotExist(err) {
			return key, host, nil
		}
		return "", "", err
	}
	var saved spaceFile
	if err := json.Unmarshal(raw, &saved); err != nil {
		return "", "", err
	}
	return saved.SubStoreKey, saved.SubStoreHost, nil
}

// saveSpaceSettings 以 0600 权限和原子替换方式持久化空间配置。
func saveSpaceSettings(cfg *config.Config, key, host string) error {
	path := spacesPath(cfg)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".stepout-spaces-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	data, err := json.Marshal(spaceFile{SubStoreKey: key, SubStoreHost: host})
	if err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// spaceSnapshot 在锁内返回当前子站密钥、主机与处理器快照。
func (s *Server) spaceSnapshot() (string, string, *manager.Handler) {
	spaceMu.RLock()
	defer spaceMu.RUnlock()
	state := spaceStates[s]
	key, host := "", ""
	if state != nil {
		key, host = state.key, state.host
	}
	return key, host, s.secondary
}

// setSpaceState 在写锁内更新子站密钥、主机与处理器引用。
func (s *Server) setSpaceState(key, host string, secondary *manager.Handler) {
	spaceMu.Lock()
	defer spaceMu.Unlock()
	state := spaceStates[s]
	if state == nil {
		state = &spaceState{}
		spaceStates[s] = state
	}
	state.key, state.host = key, host
	s.secondary = secondary
}

// validSpaceKey 校验子站密钥长度、URL-safe 字符集以及与主密钥的隔离。
func validSpaceKey(key, mainKey string) bool {
	if len(key) < 32 || len(key) > 128 || key == mainKey {
		return false
	}
	return strings.Trim(key, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") == ""
}

// randomSpaceKey 生成 48 字符 URL-safe 随机子站密钥。
func randomSpaceKey() (string, error) {
	buf := make([]byte, 36)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// handleSpaces 分发主管理员的空间查询与子站配置更新请求。
func (s *Server) handleSpaces(w http.ResponseWriter, r *http.Request) bool {
	switch r.URL.Path {
	case "/api/v1/spaces":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return true
		}
		s.writeSpaces(w)
		return true
	case "/api/v1/spaces/substore":
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return true
		}
		s.updateSubstore(w, r)
		return true
	}
	return false
}

// spacesPayload 根据当前配置和处理器状态构造空间接口响应。
func (s *Server) spacesPayload() spacePayload {
	key, host, secondary := s.spaceSnapshot()
	enabled := secondary != nil
	subKey := key
	return spacePayload{
		Main: spaceEndpoint{
			Host:           s.cfg.StudioHost,
			BackendURLPath: "/" + s.cfg.ManagerBackendKey + "/api",
		},
		Substore: spaceEndpoint{
			Host:           host,
			BackendURLPath: substoreBackendPath(key),
			Enabled:        &enabled,
			Key:            &subKey,
		},
	}
}

// substoreBackendPath 在子站密钥存在时返回其兼容 API 前缀。
func substoreBackendPath(key string) string {
	if key == "" {
		return ""
	}
	return "/" + key + "/api"
}

// writeSpaces 输出当前空间配置 JSON。
func (s *Server) writeSpaces(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.spacesPayload())
}

// substoreUpdate 描述 PUT /api/v1/spaces/substore 的请求体。
type substoreUpdate struct {
	Key    *string `json:"key"`
	Host   *string `json:"host"`
	Rotate bool    `json:"rotate"`
}

// decodeSubstoreUpdate 解析并限制请求体大小，拒绝非法 JSON。
func decodeSubstoreUpdate(r *http.Request) (substoreUpdate, error) {
	var in substoreUpdate
	body := io.LimitReader(r.Body, 16<<10)
	dec := json.NewDecoder(body)
	if err := dec.Decode(&in); err != nil {
		return in, err
	}
	return in, nil
}

// nextSubstoreSettings 合并旧配置与请求体，生成校验后的新密钥和主机。
func (s *Server) nextSubstoreSettings(r *http.Request) (string, string, error) {
	oldKey, oldHost, _ := s.spaceSnapshot()
	in, err := decodeSubstoreUpdate(r)
	if err != nil {
		return "", "", err
	}
	key, host := oldKey, oldHost
	if in.Rotate {
		key, err = randomSpaceKey()
		if err != nil {
			return "", "", err
		}
	} else if in.Key != nil {
		key = *in.Key
	}
	if in.Host != nil {
		host = *in.Host
	}
	if !validSpaceKey(key, s.cfg.ManagerBackendKey) {
		return "", "", fmt.Errorf("invalid substore key")
	}
	if host == "" || host == s.cfg.StudioHost {
		return "", "", fmt.Errorf("invalid substore host")
	}
	return key, host, nil
}

// updateSubstore 校验、持久化并热重建子站管理器，最后优雅停止旧实例。
func (s *Server) updateSubstore(w http.ResponseWriter, r *http.Request) {
	key, host, err := s.nextSubstoreSettings(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cfg := s.managerConfigFor(key, filepath.Join(s.cfg.ManagerDataDir, "substore"))
	next, err := manager.New(cfg)
	if err != nil {
		http.Error(w, "invalid substore configuration", http.StatusBadRequest)
		return
	}
	if err := saveSpaceSettings(s.cfg, key, host); err != nil {
		http.Error(w, "failed to persist spaces", http.StatusInternalServerError)
		return
	}
	_, _, old := s.spaceSnapshot()
	next.Start()
	s.setSpaceState(key, host, next)
	if old != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = old.Stop(ctx)
	}
	s.writeSpaces(w)
}

// managerConfigFor 复用主服务配置构造子站管理器参数。
func (s *Server) managerConfigFor(key, dataDir string) manager.Config {
	sourceMaxKB := s.cfg.ManagerSourceMaxKB
	if sourceMaxKB <= 0 {
		sourceMaxKB = 8192
	}
	client := httpclient.NewClient(s.cfg.HTTPTimeout, sourceMaxKB)
	cfg := manager.Config{
		BackendKey: key, GistToken: s.cfg.GistToken, DataDir: dataDir,
		CacheDir: s.cfg.CacheDir, MaxBytes: s.cfg.ManagerMaxBytes,
		SourceMaxBytes: int64(sourceMaxKB) * 1024, Concurrency: s.cfg.ManagerConcurrency,
		MaxQueue: s.cfg.ManagerMaxQueue, Timeout: time.Duration(s.cfg.RequestTimeout) * time.Second,
		Version: s.cfg.Version, CacheTTL: time.Duration(s.cfg.CacheTTL) * time.Second,
		Cache: s.cache, FetchConditional: client.GetToWithMetadata,
		Fetch: func(ctx context.Context, source string, headers map[string]string, dst io.Writer) error {
			status, err := client.GetTo(ctx, source, headers, dst)
			if err != nil {
				return err
			}
			if status != http.StatusOK {
				return fmt.Errorf("source HTTP failure")
			}
			return nil
		},
	}
	if cfg.Concurrency == 1 && cap(s.conversions) == 1 {
		cfg.Gate = s.conversions
	}
	return cfg
}
