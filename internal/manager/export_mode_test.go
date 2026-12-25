package manager

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// exportModeDecodeCheck 解码兼容检查的裸 JSON 响应。
type exportModeDecodeCheck struct {
	OK      bool   `json:"ok"`
	Target  string `json:"target"`
	Format  string `json:"format"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// exportModeDecode 解析检查响应 JSON。
func exportModeDecode(t *testing.T, body []byte) exportModeDecodeCheck {
	t.Helper()
	var out exportModeDecodeCheck
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("check JSON decode failed: %v body=%.300s", err, string(body))
	}
	return out
}

// exportModeDo 通过真实 HTTP 服务入口发起 GET 请求。
func exportModeDo(t *testing.T, h http.Handler, path, ua string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestExportModeHelpersAndKeySeparation 验证纯函数解析、UA 与缓存键分离。
func TestExportModeHelpersAndKeySeparation(t *testing.T) {
	cases := map[string]string{
		"surge": "surge", "Mihomo/1.18": "mihomo", "Shadowrocket/2": "shadowrocket",
		"Egern/1": "egern", "Loon/3": "loon", "Stash/2.0": "stash", "Clash/1.19": "clash",
	}
	for ua, want := range cases {
		if got := inferExportTargetFromUA(ua); got != want {
			t.Fatalf("UA %q resolved %q want %q", ua, got, want)
		}
	}
	if got := inferExportTargetFromUA("curl/8"); got != "" {
		t.Fatalf("unknown UA should be empty, got %q", got)
	}
	target, format, err := resolveExportMode("subscriptions", "auto", "nodes", "Surge/5", false, false)
	if err != nil || target != "surge" || format != "nodes" {
		t.Fatalf("auto nodes resolution=%q/%q err=%v", target, format, err)
	}
	if _, _, err := resolveExportMode("subscriptions", "auto", "profile", "Surge/5", false, false); err == nil || err.code != "auto_requires_nodes" {
		t.Fatalf("auto profile should fail with auto_requires_nodes: %v", err)
	}
	if _, _, err := resolveExportMode("collections", "clash", "profile", "", false, true); err == nil || err.code != "profile_unsupported" {
		t.Fatalf("collection clash profile should fail: %v", err)
	}
	if _, _, err := resolveExportMode("subscriptions", "stash", "nodes", "", false, false); err != nil {
		t.Fatalf("stash nodes rejected: %v", err)
	}
	rec := Record{ID: "id-1", Kind: "subscriptions"}
	if got := outputKeyMode(rec, "clash", ""); got != outputKey(rec, "clash") {
		t.Fatalf("legacy output key changed: %q vs %q", got, outputKey(rec, "clash"))
	}
	if outputKeyMode(rec, "clash", "nodes") == outputKeyMode(rec, "clash", "profile") {
		t.Fatal("format keys must differ")
	}
	if outputKeyMode(rec, "stash", "nodes") == outputKeyMode(rec, "clash", "nodes") {
		t.Fatal("target keys must differ for new targets")
	}
}

// TestExportModeHTTPFormatsTemplatesAndCheck 验证真实 HTTP 导出的目标/格式/模板与检查契约。
func TestExportModeHTTPFormatsTemplatesAndCheck(t *testing.T) {
	h := newTestHandler(t, nil)
	id := create(t, h, "subscriptions", Spec{Name: "fmt-sub", Source: "local", Content: stepoutClashNodes})
	base := "/manage/" + testKey + "/api/subscriptions/" + id + "/export"
	targets := []string{"clash", "mihomo", "stash", "surge", "loon", "shadowrocket", "egern", "uri", "base64"}
	for _, target := range targets {
		r := exportModeDo(t, h, base+"?target="+target+"&format=nodes", "")
		if r.Code != 200 || r.Body.Len() == 0 {
			t.Fatalf("nodes target %s status=%d body=%s", target, r.Code, r.Body.String())
		}
		if target == "base64" {
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(r.Body.String()))
			if err != nil || !strings.Contains(string(decoded), "ss://") {
				t.Fatalf("base64 nodes invalid: %v body=%.120s", err, r.Body.String())
			}
		}
		if target == "surge" && (strings.Contains(r.Body.String(), "[General]") || strings.Contains(r.Body.String(), "[Proxy]")) {
			t.Fatalf("surge nodes leaked profile sections: %.200s", r.Body.String())
		}
	}
	legacy := exportModeDo(t, h, base+"?target=surge", "")
	if legacy.Code != 200 || !strings.Contains(legacy.Body.String(), "[Proxy]") {
		t.Fatalf("legacy surge changed: %d %.200s", legacy.Code, legacy.Body.String())
	}
	profile := exportModeDo(t, h, base+"?target=surge&format=profile", "")
	if profile.Code != 200 || !strings.Contains(profile.Body.String(), "[General]") {
		t.Fatalf("surge profile failed: %d %.200s", profile.Code, profile.Body.String())
	}
	if r := exportModeDo(t, h, base+"?target=clash&format=profile", ""); r.Code != 422 {
		t.Fatalf("clash profile without template status=%d body=%s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, h, base+"?target=loon&format=profile", ""); r.Code != 422 {
		t.Fatalf("loon profile status=%d body=%s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, h, base+"?format=bogus", ""); r.Code != 400 {
		t.Fatalf("invalid format status=%d body=%s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, h, base+"?target=bogus", ""); r.Code != 400 {
		t.Fatalf("invalid target status=%d body=%s", r.Code, r.Body.String())
	}
	tplID := create(t, h, "subscriptions", Spec{Name: "tpl-sub", Source: "local", Content: stepoutClashNodes, Template: stepoutMihomoTemplate})
	tplBase := "/manage/" + testKey + "/api/subscriptions/" + tplID + "/export"
	if r := exportModeDo(t, h, tplBase+"?target=mihomo&format=profile", ""); r.Code != 200 || !strings.Contains(r.Body.String(), "mixed-port: 7890") {
		t.Fatalf("mihomo profile template failed: %d %.200s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, h, tplBase+"?target=mihomo&format=nodes", ""); r.Code != 200 || strings.Contains(r.Body.String(), "mixed-port: 7890") {
		t.Fatalf("nodes must ignore template: %d %.200s", r.Code, r.Body.String())
	}
	check := exportModeDo(t, h, base+"?target=auto&format=nodes&check=1", "Mihomo/1.18")
	if check.Code != 200 {
		t.Fatalf("check status=%d body=%s", check.Code, check.Body.String())
	}
	out := exportModeDecode(t, check.Body.Bytes())
	if !out.OK || out.Target != "mihomo" || out.Format != "nodes" {
		t.Fatalf("check result unexpected: %+v", out)
	}
	if _, ok := h.cfg.Cache.Get(outputKeyMode(Record{ID: id}, "mihomo", "nodes")); ok {
		t.Fatal("check must not publish output cache")
	}
	bad := exportModeDo(t, h, base+"?target=clash&format=profile&check=1", "")
	if bad.Code != 422 {
		t.Fatalf("check incompatible status=%d body=%s", bad.Code, bad.Body.String())
	}
	badOut := exportModeDecode(t, bad.Body.Bytes())
	if badOut.OK || badOut.Code == "" || badOut.Message == "" {
		t.Fatalf("check failure schema unexpected: %+v", badOut)
	}
	if strings.Contains(bad.Body.String(), "secret") || strings.Contains(bad.Body.String(), "one") {
		t.Fatalf("check leaked sensitive data: %s", bad.Body.String())
	}
	badAuto := exportModeDo(t, h, base+"?target=auto&format=profile&check=1", "Surge/5")
	if badAuto.Code != 422 || exportModeDecode(t, badAuto.Body.Bytes()).Code != "auto_requires_nodes" {
		t.Fatalf("auto profile check unexpected: %d %s", badAuto.Code, badAuto.Body.String())
	}
	fileID := create(t, h, "files", Spec{Name: "tpl-file", Source: "local", Content: stepoutMihomoTemplate})
	fileSub := create(t, h, "subscriptions", Spec{Name: "file-tpl", Source: "local", Content: stepoutClashNodes, TemplateFileID: fileID})
	if u := request(t, h, http.MethodPut, "/manage/"+testKey+"/api/files/"+fileID, Spec{Name: "tpl-file", Source: "remote", URLs: []string{"https://example.com/tpl"}}); u.Code != http.StatusOK {
		t.Fatalf("make template remote: %d %s", u.Code, u.Body.String())
	}
	fileBase := "/manage/" + testKey + "/api/subscriptions/" + fileSub + "/export"
	if r := exportModeDo(t, h, fileBase+"?target=mihomo&format=nodes", ""); r.Code != 200 {
		t.Fatalf("nodes should ignore invalid template ref: %d %s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, h, fileBase+"?target=mihomo&format=profile", ""); r.Code != 422 {
		t.Fatalf("profile invalid template ref status=%d body=%s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, h, fileBase+"?target=mihomo&format=profile&check=1", ""); r.Code != 422 || exportModeDecode(t, r.Body.Bytes()).Code != "template_missing" {
		t.Fatalf("check invalid template ref unexpected: %d %s", r.Code, r.Body.String())
	}
}

// TestExportModeCacheAndStaleIsolation 验证不同 target/format 的缓存与 stale 互不串味。
func TestExportModeCacheAndStaleIsolation(t *testing.T) {
	h := newTestHandler(t, nil)
	body := "proxies:\n - name: old\n   type: ss\n   server: x.example\n   port: 443\n   cipher: aes-128-gcm\n   password: secret\n"
	h.cfg.Fetch = func(_ context.Context, _ string, _ map[string]string, w io.Writer) error {
		_, err := io.WriteString(w, body)
		return err
	}
	id := create(t, h, "subscriptions", Spec{Name: "cache-mode", Source: "remote", URLs: []string{"https://source.example/cache-mode"}, Refresh: RefreshPolicy{MaxStaleSeconds: 1}})
	base := "/manage/" + testKey + "/api/subscriptions/" + id + "/export"
	nodes := exportModeDo(t, h, base+"?target=surge&format=nodes", "")
	profile := exportModeDo(t, h, base+"?target=surge&format=profile", "")
	if nodes.Code != 200 || profile.Code != 200 {
		t.Fatalf("initial exports failed: nodes=%d profile=%d body=%s/%s", nodes.Code, profile.Code, nodes.Body.String(), profile.Body.String())
	}
	if strings.Contains(nodes.Body.String(), "[General]") || !strings.Contains(profile.Body.String(), "[General]") {
		t.Fatalf("format outputs mixed: nodes=%.120s profile=%.120s", nodes.Body.String(), profile.Body.String())
	}
	hitNodes := exportModeDo(t, h, base+"?target=surge&format=nodes", "")
	hitProfile := exportModeDo(t, h, base+"?target=surge&format=profile", "")
	if hitNodes.Header().Get("X-ScriptHub-Cache") != "HIT" || hitProfile.Header().Get("X-ScriptHub-Cache") != "HIT" {
		t.Fatalf("expected separate cache hits: nodes=%q profile=%q", hitNodes.Header().Get("X-ScriptHub-Cache"), hitProfile.Header().Get("X-ScriptHub-Cache"))
	}
	record, err := h.store.Get("subscriptions", id)
	if err != nil {
		t.Fatal(err)
	}
	nodesStale := exportModeStaleBody(t, h, record, "surge", "nodes")
	profileStale := exportModeStaleBody(t, h, record, "surge", "profile")
	if strings.Contains(nodesStale, "[General]") || !strings.Contains(profileStale, "[General]") {
		t.Fatalf("stale outputs mixed: %.120s / %.120s", nodesStale, profileStale)
	}
}

// exportModeStaleBody 在保留成品上触发指定格式的 stale 回退并读取正文。
func exportModeStaleBody(t *testing.T, h *Handler, record Record, target, format string) string {
	t.Helper()
	rd, state, err := h.exportFailureMode(record, target, format, false, errors.New("upstream failed"))
	if err != nil || state != "STALE" {
		t.Fatalf("stale %s/%s state=%q err=%v", target, format, state, err)
	}
	var buf bytes.Buffer
	if err := copyBody(&buf, rd); err != nil {
		t.Fatal(err)
	}
	closeBody(rd)
	return buf.String()
}
