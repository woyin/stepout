package manager_test

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/script-hub-org/script-hub/internal/config"
	"github.com/script-hub-org/script-hub/internal/server"
)

// collectionStepsServer 在指定数据目录上构造真实服务器，便于模拟重启。
func collectionStepsServer(t *testing.T, root string) *server.Server {
	t.Helper()
	cfg := config.LoadConfig()
	cfg.CacheDir = filepath.Join(root, "cache")
	cfg.ManagerDataDir = filepath.Join(root, "manager")
	cfg.ManagerBackendKey = nodesPreviewServerKey
	cfg.SubStoreKey = ""
	cfg.SubStoreHost = ""
	cfg.StudioHost = ""
	cfg.HubHost = ""
	cfg.RefreshJobs = nil
	cfg.MaxConcurrentConversions = 1
	cfg.ManagerConcurrency = 1
	cfg.ManagerMaxQueue = 4
	return server.New(cfg)
}

// collectionStepsCreateSource 创建本地订阅源并返回名称。
func collectionStepsCreateSource(t *testing.T, srv *server.Server) {
	t.Helper()
	nodesPreviewCreate(t, srv, nodesPreviewServerKey, "", map[string]any{
		"name": "steps-src", "source": "local", "content": stepsPreviewContent,
	})
}

// collectionStepsCreateGroup 通过真实 HTTP 接口创建组合订阅。
func collectionStepsCreateGroup(t *testing.T, srv *server.Server, group map[string]any) {
	t.Helper()
	body, err := json.Marshal(group)
	if err != nil {
		t.Fatal(err)
	}
	rec := nodesPreviewRequest(t, srv, http.MethodPost, "/api/v1/collections", nodesPreviewServerKey, "", nil, string(body))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create collection = %d %s", rec.Code, rec.Body.String())
	}
}

// collectionStepsExport 请求真实组合导出并返回响应体。
func collectionStepsExport(t *testing.T, srv *server.Server, name string) string {
	t.Helper()
	rec := nodesPreviewRequest(t, srv, http.MethodGet, "/api/v1/download/collection/"+name+"?target=clash", nodesPreviewServerKey, "", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("collection export %s = %d %s", name, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

// collectionStepsPatch 通过真实 HTTP 接口局部更新组合订阅。
func collectionStepsPatch(t *testing.T, srv *server.Server, name string, patch map[string]any) {
	t.Helper()
	body, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	rec := nodesPreviewRequest(t, srv, http.MethodPatch, "/api/v1/collection/"+name, nodesPreviewServerKey, "", nil, string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch collection %s = %d %s", name, rec.Code, rec.Body.String())
	}
}

// collectionStepsProcessing 返回带模板与重命名的组合处理配置。
func collectionStepsProcessing(disabled []string) map[string]any {
	proc := map[string]any{
		"include": "US|DE", "deduplicate": true, "sort": true,
		"rename":       []map[string]string{{"pattern": "^US ", "replacement": "United "}},
		"nameTemplate": "{index}-{name}",
	}
	if disabled != nil {
		proc["disabledSteps"] = disabled
	}
	return proc
}

// TestCollectionDisabledScriptExportAndRestart 验证组合导出遵守禁用脚本、启用后执行且跨重启保持。
func TestCollectionDisabledScriptExportAndRestart(t *testing.T) {
	root := t.TempDir()
	srv := collectionStepsServer(t, root)
	collectionStepsCreateSource(t, srv)
	collectionStepsCreateGroup(t, srv, map[string]any{
		"name": "mix-disabled", "subscriptions": []string{"steps-src"},
		"processing": collectionStepsProcessing([]string{"script"}), "script": stepsScript,
	})
	disabledBody := collectionStepsExport(t, srv, "mix-disabled")
	if strings.Contains(disabledBody, "ZZ added") {
		t.Fatalf("disabled script executed in collection export: %s", disabledBody)
	}
	if !strings.Contains(disabledBody, "01-United alpha") || !strings.Contains(disabledBody, "02-DE beta") {
		t.Fatalf("collection export mismatch: %s", disabledBody)
	}

	collectionStepsCreateGroup(t, srv, map[string]any{
		"name": "mix-enabled", "subscriptions": []string{"steps-src"},
		"processing": collectionStepsProcessing(nil), "script": stepsScript,
	})
	if enabledBody := collectionStepsExport(t, srv, "mix-enabled"); !strings.Contains(enabledBody, "ZZ added") {
		t.Fatalf("enabled script missing in collection export: %s", enabledBody)
	}

	// 启用禁用中的脚本步骤，并验证组合导出立即执行脚本。
	collectionStepsPatch(t, srv, "mix-disabled", map[string]any{"processing": collectionStepsProcessing(nil)})
	if patched := collectionStepsExport(t, srv, "mix-disabled"); !strings.Contains(patched, "ZZ added") {
		t.Fatalf("re-enabled script missing after patch: %s", patched)
	}
	// 再次禁用并跨重启校验持久状态。
	collectionStepsPatch(t, srv, "mix-enabled", map[string]any{"processing": collectionStepsProcessing([]string{"script"})})
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	restarted := collectionStepsServer(t, root)
	t.Cleanup(func() { _ = restarted.Shutdown(context.Background()) })
	if restartedDisabled := collectionStepsExport(t, restarted, "mix-enabled"); strings.Contains(restartedDisabled, "ZZ added") {
		t.Fatalf("disabled script executed after restart: %s", restartedDisabled)
	}
	if restartedEnabled := collectionStepsExport(t, restarted, "mix-disabled"); !strings.Contains(restartedEnabled, "ZZ added") {
		t.Fatalf("enabled script missing after restart: %s", restartedEnabled)
	}
	// 重启后重新启用脚本，确认可正确执行。
	collectionStepsPatch(t, restarted, "mix-enabled", map[string]any{"processing": collectionStepsProcessing(nil)})
	if reenabled := collectionStepsExport(t, restarted, "mix-enabled"); !strings.Contains(reenabled, "ZZ added") {
		t.Fatalf("script missing after restart re-enable: %s", reenabled)
	}
	// 保留 processing 中未提交字段：仅提交 disabledSteps 不应丢失 nameTemplate。
	rec := nodesPreviewRequest(t, restarted, http.MethodGet, "/api/v1/collection/mix-enabled", nodesPreviewServerKey, "", nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "{index}-{name}") {
		t.Fatalf("collection read = %d %s", rec.Code, rec.Body.String())
	}
}
