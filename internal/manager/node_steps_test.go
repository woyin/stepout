package manager_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// stepsPreviewResponse 是包含步骤信息的节点预览响应。
type stepsPreviewResponse struct {
	Raw      int `json:"raw"`
	Filtered int `json:"filtered"`
	Final    int `json:"final"`
	Total    int `json:"total"`
	Nodes    []struct {
		Index  int    `json:"index"`
		Name   string `json:"name"`
		Source int    `json:"source"`
	} `json:"nodes"`
	Steps []struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
		Before  int    `json:"before"`
		After   int    `json:"after"`
	} `json:"steps"`
}

// stepsPreviewContent 提供过滤、去重、重命名、模板与脚本测试所需节点。
const stepsPreviewContent = `proxies:
  - {name: "US alpha", type: ss, server: a.example, port: 443, cipher: aes-128-gcm, password: p1}
  - {name: "US alpha", type: ss, server: a.example, port: 443, cipher: aes-128-gcm, password: p1}
  - {name: "DE beta", type: trojan, server: b.example, port: 443, password: p2}
  - {name: "JP drop", type: ss, server: d.example, port: 443, cipher: aes-128-gcm, password: p4}
`

// stepsScript 为脚本步骤追加标记节点，便于验证是否执行。
const stepsScript = `function operator(proxies) { proxies.push({name:"ZZ added", type:"ss", server:"z.example", port:443, cipher:"aes-128-gcm", password:"p"}); return proxies; }`

// stepsDecode 解析步骤预览响应并校验状态码。
func stepsDecode(t *testing.T, rec *httptest.ResponseRecorder) stepsPreviewResponse {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status = %d %s", rec.Code, rec.Body.String())
	}
	var out stepsPreviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode preview: %v %s", err, rec.Body.String())
	}
	return out
}

// stepsProcessing 返回测试用完整处理选项。
func stepsProcessing() map[string]any {
	return map[string]any{
		"include": "US|DE", "deduplicate": true, "sort": true,
		"rename":       []map[string]string{{"pattern": "^US ", "replacement": "United "}},
		"nameTemplate": "{index}-{name}",
	}
}

// TestNodeStepsDefaultAndStage 验证默认完整执行、阶段截止与脚本开关。
func TestNodeStepsDefaultAndStage(t *testing.T) {
	srv := nodesPreviewServer(t)
	id := nodesPreviewCreate(t, srv, nodesPreviewServerKey, "", map[string]any{
		"name": "steps", "source": "local", "content": stepsPreviewContent,
		"processing": stepsProcessing(), "script": stepsScript,
	})
	path := "/api/v1/subscriptions/" + id + "/nodes"
	full := stepsDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path, nodesPreviewServerKey, "", nil, ""))
	if full.Raw != 4 || full.Filtered != 1 || full.Final != 3 || full.Total != 3 || len(full.Steps) != 6 {
		t.Fatalf("default full = %+v", full)
	}
	wantIDs := []string{"filter", "rename", "deduplicate", "template", "sort", "script"}
	for i, step := range full.Steps {
		if step.ID != wantIDs[i] || !step.Enabled {
			t.Fatalf("step %d = %+v", i, step)
		}
	}
	if full.Steps[0].Before != 4 || full.Steps[0].After != 3 || full.Steps[2].After != 2 || full.Steps[5].Before != 2 || full.Steps[5].After != 3 {
		t.Fatalf("default step counts = %+v", full.Steps)
	}
	if len(full.Nodes) != 3 || full.Nodes[2].Name != "ZZ added" || full.Nodes[2].Source != 0 || full.Nodes[0].Source != 1 || full.Nodes[1].Source != 1 {
		t.Fatalf("default nodes = %+v", full.Nodes)
	}

	filtered := stepsDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path+"?stage=filter", nodesPreviewServerKey, "", nil, ""))
	if filtered.Final != 3 || filtered.Total != 3 || len(filtered.Nodes) != 3 || filtered.Nodes[0].Name != "US alpha" || filtered.Nodes[1].Name != "US alpha" || filtered.Nodes[2].Source != 1 {
		t.Fatalf("filter stage = %+v", filtered)
	}
	if filtered.Steps[1].Before != 3 || filtered.Steps[1].After != 3 || filtered.Steps[5].After != 3 {
		t.Fatalf("filter stage steps = %+v", filtered.Steps)
	}

	sorted := stepsDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path+"?stage=sort", nodesPreviewServerKey, "", nil, ""))
	if sorted.Final != 2 || sorted.Total != 2 || len(sorted.Nodes) != 2 || sorted.Nodes[0].Name != "01-United alpha" || sorted.Nodes[1].Name != "02-DE beta" {
		t.Fatalf("sort stage = %+v", sorted)
	}
	for _, node := range sorted.Nodes {
		if node.Name == "ZZ added" {
			t.Fatalf("script ran before stage: %+v", sorted)
		}
	}
	rec := nodesPreviewRequest(t, srv, http.MethodGet, path+"?stage=bogus", nodesPreviewServerKey, "", nil, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid stage = %d %s", rec.Code, rec.Body.String())
	}
	paged := stepsDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path+"?stage=filter&page=2&pageSize=2", nodesPreviewServerKey, "", nil, ""))
	if paged.Total != 3 || len(paged.Nodes) != 1 || paged.Nodes[0].Index != 3 || paged.Nodes[0].Name != "DE beta" {
		t.Fatalf("stage pagination = %+v", paged)
	}
}

// TestNodeStepsDisabledAndExport 验证禁用步骤保留配置、脚本不执行并与真实导出一致。
func TestNodeStepsDisabledAndExport(t *testing.T) {
	srv := nodesPreviewServer(t)
	id := nodesPreviewCreate(t, srv, nodesPreviewServerKey, "", map[string]any{
		"name": "disabled-steps", "source": "local", "content": stepsPreviewContent,
		"processing": map[string]any{
			"include": "US|DE", "deduplicate": true, "sort": true,
			"rename":        []map[string]string{{"pattern": "^US ", "replacement": "United "}},
			"nameTemplate":  "{index}-{name}",
			"disabledSteps": []string{"deduplicate", "template", "script"},
		},
		"script": stepsScript,
	})
	path := "/api/v1/subscriptions/" + id + "/nodes"
	out := stepsDecode(t, nodesPreviewRequest(t, srv, http.MethodGet, path, nodesPreviewServerKey, "", nil, ""))
	if out.Raw != 4 || out.Filtered != 1 || out.Final != 3 || out.Total != 3 {
		t.Fatalf("disabled stats = %+v", out)
	}
	want := []string{"DE beta", "United alpha", "United alpha"}
	for i, name := range want {
		if out.Nodes[i].Name != name {
			t.Fatalf("disabled node %d = %q want %q", i, out.Nodes[i].Name, name)
		}
	}
	disabled := map[string]bool{"deduplicate": true, "template": true, "script": true}
	for _, step := range out.Steps {
		if step.Enabled == disabled[step.ID] {
			t.Fatalf("step enabled mismatch: %+v", step)
		}
	}
	exportID := nodesPreviewCreate(t, srv, nodesPreviewServerKey, "", map[string]any{
		"name": "export-disabled-script", "source": "local", "content": stepsPreviewContent,
		"processing": map[string]any{
			"include": "US|DE", "deduplicate": true, "sort": true,
			"rename":        []map[string]string{{"pattern": "^US ", "replacement": "United "}},
			"nameTemplate":  "{index}-{name}",
			"disabledSteps": []string{"script"},
		},
		"script": stepsScript,
	})
	export := nodesPreviewRequest(t, srv, http.MethodGet, "/manage/"+nodesPreviewServerKey+"/api/subscriptions/"+exportID+"/export?target=clash", nodesPreviewServerKey, "", nil, "")
	if export.Code != http.StatusOK {
		t.Fatalf("export = %d %s", export.Code, export.Body.String())
	}
	if strings.Contains(export.Body.String(), "ZZ added") {
		t.Fatalf("disabled script executed in export: %s", export.Body.String())
	}
	if !strings.Contains(export.Body.String(), "01-United alpha") || !strings.Contains(export.Body.String(), "02-DE beta") {
		t.Fatalf("export mismatch: %s", export.Body.String())
	}
}
