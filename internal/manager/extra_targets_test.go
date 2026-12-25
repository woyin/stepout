package manager

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// extraTargetsClashNodes 是第35批六种新目标均可渲染的合成最小节点集。
const extraTargetsClashNodes = "proxies:\n - name: X1\n   type: ss\n   server: x1.example\n   port: 443\n   cipher: aes-256-gcm\n   password: xsecret\n - name: X2\n   type: trojan\n   server: x2.example\n   port: 443\n   password: ysecret\n   tls: true\n   sni: tls.example\n"

// extraTargetsBadClashNodes 含 Surfboard 不支持的 ss tfo 字段，用于错误隔离回归。
const extraTargetsBadClashNodes = "proxies:\n - name: B1\n   type: ss\n   server: b1.example\n   port: 443\n   cipher: aes-256-gcm\n   password: topsecretvalue\n   tfo: true\n"

// extraClientTargets 列出第35批新增六种规范纯节点目标。
var extraClientTargets = []string{"surfboard", "quantumultx", "singbox", "json", "surgemac", "v2ray"}

// extraClientMarkers 给出各目标节点正文的稳定特征片段。
var extraClientMarkers = map[string]string{
	"surfboard":   "X1=ss,x1.example,443,",
	"quantumultx": "shadowsocks=x1.example:443,",
	"surgemac":    "X1=ss,x1.example,443,",
	"v2ray":       "trojan://",
	"json":        "\"name\": \"X1\"",
	"singbox":     "\"outbounds\": [",
}

// TestExtraTargetsResolutionAliasesAndHelpers 验证目标枚举、旧别名、UA、签发枚举与扩展名辅助。
func TestExtraTargetsResolutionAliasesAndHelpers(t *testing.T) {
	for _, target := range extraClientTargets {
		if !exportTargetAllowed[target] {
			t.Fatalf("规范目标 %s 未加入允许表", target)
		}
		if _, ok := grantTargets[target]; !ok || !validGrantTarget(target) {
			t.Fatalf("规范目标 %s 未加入签发枚举", target)
		}
		for _, format := range []string{"nodes", ""} {
			gotTarget, gotFormat, err := resolveExportMode("subscriptions", target, format, "", false, false)
			if err != nil || gotTarget != target || gotFormat != "nodes" {
				t.Fatalf("%s/%q 原生解析应归一为 nodes: %q/%q %v", target, format, gotTarget, gotFormat, err)
			}
		}
		if _, _, err := resolveExportMode("subscriptions", target, "profile", "", false, false); err == nil || err.code != "profile_unsupported" {
			t.Fatalf("%s profile 应返回 profile_unsupported: %v", target, err)
		}
		if _, _, err := resolveExportMode("collections", target, "profile", "", true, true); err == nil || err.code != "profile_unsupported" {
			t.Fatalf("组合 %s profile 应返回 profile_unsupported: %v", target, err)
		}
		if err := validateSignedExportMode("sub", target, "profile"); err == nil || err.code != "profile_unsupported" {
			t.Fatalf("%s 签发 profile 应被拒绝: %v", target, err)
		}
		if err := validateSignedExportMode("sub", target, "nodes"); err != nil {
			t.Fatalf("%s 签发 nodes 不应失败: %v", target, err)
		}
	}
	if _, _, err := resolveExportMode("subscriptions", "auto", "profile", "Surge/5", false, false); err == nil || err.code != "auto_requires_nodes" {
		t.Fatalf("auto profile 应保持 auto_requires_nodes: %v", err)
	}
	if _, _, err := resolveExportMode("subscriptions", "Surfboard", "nodes", "", false, false); err == nil || err.code != "target_unsupported" {
		t.Fatalf("原生入口应保持严格大小写: %v", err)
	}
	compatCases := map[string]string{
		"V2Ray": "v2ray", "v2ray": "v2ray", "ClashMeta": "clash",
		"Surfboard": "surfboard", "Quantumultx": "quantumultx", "singbox": "singbox", "JSON": "json",
	}
	for raw, want := range compatCases {
		got, _, err := resolveExportMode("subscriptions", raw, "", "", true, false)
		if err != nil || got != want {
			t.Fatalf("兼容别名 %q 解析为 %q 期望 %q err=%v", raw, got, want, err)
		}
	}
	if got, _, err := resolveExportMode("subscriptions", "v2ray", "nodes", "", false, false); err != nil || got != "v2ray" {
		t.Fatalf("原生 v2ray 应保留规范目标: %q %v", got, err)
	}
	uaCases := map[string]string{
		"surge": "surge", "Mihomo/1.18": "mihomo", "Shadowrocket/2": "shadowrocket", "Egern/1": "egern",
		"Loon/3": "loon", "Stash/2.0": "stash", "Clash/1.19": "clash", "curl/8": "",
		"Surfboard/2.1": "surfboard", "Quantumult X/1.5": "quantumultx", "Quantumult%20X/1.4": "quantumultx",
		"SFA/1.11 (sing-box 1.11)": "singbox", "v2rayN/6.0": "v2ray", "Surge/5.0": "surge",
	}
	for ua, want := range uaCases {
		if got := inferExportTargetFromUA(ua); got != want {
			t.Fatalf("UA %q 推断为 %q 期望 %q", ua, got, want)
		}
	}
	for _, target := range []string{"clash", "mihomo", "surge", "loon", "shadowrocket", "egern", "uri"} {
		if _, ok := exportTarget("subscriptions", target); !ok {
			t.Fatalf("旧目标 %s 不应从 exportTarget 移除", target)
		}
	}
	for _, target := range extraClientTargets {
		if got, ok := exportTarget("subscriptions", target); !ok || got != target {
			t.Fatalf("exportTarget 未接入新目标 %s", target)
		}
	}
	if _, ok := exportTarget("subscriptions", "bogus"); ok {
		t.Fatal("exportTarget 不应接受未知目标")
	}
	if artifactTarget("surfboard") != "surfboard" || artifactTarget("bogus") != "clash" {
		t.Fatalf("产物目标解析异常: %q", artifactTarget("surfboard"))
	}
	extCases := map[string]string{
		"clash": "yaml", "mihomo": "yaml", "stash": "yaml", "egern": "yaml",
		"surfboard": "conf", "surge": "conf", "surgemac": "conf", "loon": "conf",
		"shadowrocket": "conf", "quantumultx": "conf", "singbox": "json", "json": "json",
		"auto": "txt", "uri": "txt", "base64": "txt", "v2ray": "txt", "bogus": "txt",
	}
	for target, want := range extCases {
		if got := exportFileExtension(target); got != want {
			t.Fatalf("扩展名 %s 得到 %q 期望 %q", target, got, want)
		}
	}
	if got := exportDownloadFilename("../bad/name\x00", "singbox", "", "nodes"); got != "_bad_name-singbox-nodes.json" {
		t.Fatalf("下载文件名清洗异常: %q", got)
	}
	if got := exportDownloadFilename("", "auto", "mihomo", "profile"); got != "stepout-export-mihomo-profile.yaml" {
		t.Fatalf("缺省下载文件名异常: %q", got)
	}
	if got := exportDownloadFilename("a\tb\n c", "UPPER", "", "nodes"); got != "ab c-auto-nodes.txt" {
		t.Fatalf("非法目标与空白归一处理异常: %q", got)
	}
	if got := exportDownloadFilename("name", strings.Repeat("a", 33), "", "nodes"); got != "name-auto-nodes.txt" {
		t.Fatalf("过长目标应回落 auto: %q", got)
	}
	// 规范目标（含 v2ray 等带数字标识）必须原样进入下载文件名，不得退化为 auto。
	for _, target := range extraClientTargets {
		want := "name-" + target + "-nodes." + exportFileExtension(target)
		if got := exportDownloadFilename("name", target, "", "nodes"); got != want {
			t.Fatalf("规范目标下载文件名异常 %s: %q 期望 %q", target, got, want)
		}
	}
	if got := exportDownloadFilename("name", "v2ray", "", "profile"); got != "name-v2ray-profile.txt" {
		t.Fatalf("v2ray profile 下载文件名异常: %q", got)
	}
	if got := exportDownloadFilename("name", "auto", "v2ray", "nodes"); got != "name-v2ray-nodes.txt" {
		t.Fatalf("auto 解析为 v2ray 的下载文件名异常: %q", got)
	}
}

// TestExtraTargetsManagementExportMatrixAndCache 验证六种目标管理导出、检查、内容类型与缓存隔离。
func TestExtraTargetsManagementExportMatrixAndCache(t *testing.T) {
	h := newTestHandler(t, nil)
	id := create(t, h, "subscriptions", Spec{Name: "extra-sub", Source: "local", Content: extraTargetsClashNodes})
	created := stepoutStudioJSON(t, h, http.MethodPost, "/api/v1/collections", map[string]any{"name": "extra-col", "subscriptions": []string{"extra-sub"}})
	if created.Code != http.StatusCreated {
		t.Fatalf("create collection: %d %s", created.Code, created.Body.String())
	}
	base := basePath() + "/subscriptions/" + id + "/export"
	keys := map[string]bool{}
	for _, target := range extraClientTargets {
		nodes := exportModeDo(t, h, base+"?target="+target+"&format=nodes", "")
		if nodes.Code != http.StatusOK || nodes.Body.Len() == 0 {
			t.Fatalf("%s nodes 导出失败: %d %s", target, nodes.Code, nodes.Body.String())
		}
		body := nodes.Body.String()
		marker := extraClientMarkers[target]
		if target == "v2ray" {
			if !strings.Contains(decodeV2RayBody(t, body), marker) {
				t.Fatalf("v2ray 解码后缺少 URI: %.200s", body)
			}
		} else if !strings.Contains(body, marker) {
			t.Fatalf("%s 输出缺少特征 %q: %.200s", target, marker, body)
		}
		wantType := "text/plain; charset=utf-8"
		if target == "json" || target == "singbox" {
			wantType = "application/json; charset=utf-8"
		}
		if got := nodes.Header().Get("Content-Type"); got != wantType {
			t.Fatalf("%s Content-Type=%q 期望 %q", target, got, wantType)
		}
		legacy := exportModeDo(t, h, base+"?target="+target, "")
		if legacy.Code != http.StatusOK || legacy.Body.String() != body {
			t.Fatalf("%s 无 format 应按节点并保持一致: %d", target, legacy.Code)
		}
		hit := exportModeDo(t, h, base+"?target="+target+"&format=nodes", "")
		if hit.Code != http.StatusOK || hit.Header().Get("X-ScriptHub-Cache") != "HIT" {
			t.Fatalf("%s 第二次导出应命中独立缓存: %q", target, hit.Header().Get("X-ScriptHub-Cache"))
		}
		profile := exportModeDo(t, h, base+"?target="+target+"&format=profile", "")
		if profile.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s profile 应被拒绝: %d %s", target, profile.Code, profile.Body.String())
		}
		profileCheck := exportModeDo(t, h, base+"?target="+target+"&format=profile&check=1", "")
		if profileCheck.Code != http.StatusUnprocessableEntity || exportModeDecode(t, profileCheck.Body.Bytes()).Code != "profile_unsupported" {
			t.Fatalf("%s profile check 分类错误: %d %s", target, profileCheck.Code, profileCheck.Body.String())
		}
		check := exportModeDo(t, h, base+"?target="+target+"&format=nodes&check=1", "")
		out := exportModeDecode(t, check.Body.Bytes())
		if check.Code != http.StatusOK || !out.OK || out.Target != target || out.Format != "nodes" {
			t.Fatalf("%s check 结果异常: %d %+v", target, check.Code, out)
		}
		collection := stepoutStudioDo(t, h, http.MethodGet, "/api/v1/download/collection/extra-col?target="+target+"&format=nodes", "", "")
		if collection.Code != http.StatusOK || collection.Body.Len() == 0 {
			t.Fatalf("组合 %s 导出失败: %d %s", target, collection.Code, collection.Body.String())
		}
		keys[outputKeyMode(Record{ID: id}, target, "nodes")] = true
	}
	if len(keys) != len(extraClientTargets) {
		t.Fatalf("不同目标缓存键必须互不相同: %d", len(keys))
	}
	auto := exportModeDo(t, h, base+"?target=auto&format=nodes", "Surfboard/2.1")
	if auto.Code != http.StatusOK || !strings.Contains(auto.Body.String(), extraClientMarkers["surfboard"]) {
		t.Fatalf("auto UA 未解析到 surfboard: %d %.200s", auto.Code, auto.Body.String())
	}
	autoCheck := exportModeDo(t, h, base+"?target=auto&format=nodes&check=1", "v2rayN/6.0")
	if ac := exportModeDecode(t, autoCheck.Body.Bytes()); autoCheck.Code != http.StatusOK || ac.Target != "v2ray" {
		t.Fatalf("auto UA check 异常: %d %+v", autoCheck.Code, ac)
	}
	record, err := h.store.Get("subscriptions", id)
	if err != nil {
		t.Fatal(err)
	}
	jsonRD, ok := h.cfg.Cache.Get(outputKeyMode(record, "json", "nodes"))
	if !ok {
		t.Fatal("json 目标未写入缓存")
	}
	jsonBody, _ := readResponseBytes(jsonRD)
	boxRD, ok := h.cfg.Cache.Get(outputKeyMode(record, "singbox", "nodes"))
	if !ok {
		t.Fatal("singbox 目标未写入缓存")
	}
	boxBody, _ := readResponseBytes(boxRD)
	if strings.HasPrefix(string(jsonBody), "{\"outbounds\"") || strings.HasPrefix(string(boxBody), "[") {
		t.Fatalf("目标缓存正文串用")
	}
}

// decodeV2RayBody 解码 v2ray 目标的标准 Base64 URI 列表。
func decodeV2RayBody(t *testing.T, body string) string {
	t.Helper()
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
	if err != nil {
		t.Fatalf("v2ray Base64 解码失败: %v", err)
	}
	return string(decoded)
}

// TestExtraTargetsCompatShareGrantAndAuto 验证旧兼容入口、分享、签发与 UA 对新目标的接入及旧别名保持。
func TestExtraTargetsCompatShareGrantAndAuto(t *testing.T) {
	h := newTestHandler(t, nil)
	create(t, h, "subscriptions", Spec{Name: "extra-share", Source: "local", Content: extraTargetsClashNodes})
	compatBase := "/" + testKey + "/download/extra-share"
	legacyV2Ray := exportModeDo(t, h, compatBase+"?target=V2Ray", "")
	canonical := exportModeDo(t, h, basePath()+"/subscriptions/"+mustSubID(t, h, "extra-share")+"/export?target=v2ray&format=nodes", "")
	if legacyV2Ray.Code != http.StatusOK || canonical.Code != http.StatusOK || legacyV2Ray.Body.String() != canonical.Body.String() {
		t.Fatalf("旧 V2Ray 别名输出应保持: legacy=%d canonical=%d", legacyV2Ray.Code, canonical.Code)
	}
	if r := exportModeDo(t, h, compatBase+"?target=Surfboard&format=nodes", ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), extraClientMarkers["surfboard"]) {
		t.Fatalf("兼容入口新目标失败: %d %s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, h, compatBase+"?target=singbox&format=nodes", ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), extraClientMarkers["singbox"]) {
		t.Fatalf("兼容入口 singbox 失败: %d %s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, h, compatBase+"?target=json&format=profile", ""); r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), "UNSUPPORTED_FEATURE") {
		t.Fatalf("兼容入口应拒绝新目标 profile: %d %s", r.Code, r.Body.String())
	}
	path, id := issueModeGrant(t, h, map[string]any{
		"type": "sub", "name": "extra-share", "count": 1, "target": "singbox", "format": "nodes",
		"options": map[string]any{"mode": "count", "count": 1},
	})
	if !strings.Contains(path, "target=singbox") || !strings.Contains(path, "format=nodes") {
		t.Fatalf("签发路径缺少新目标参数: %q", path)
	}
	if r := stepoutShareGet(t, h, path, ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), extraClientMarkers["singbox"]) {
		t.Fatalf("分享 singbox 访问失败: %d %.200s", r.Code, r.Body.String())
	}
	if used := modeGrantUsed(h, id); used != 1 {
		t.Fatalf("分享访问核销次数错误: %d", used)
	}
	shortPath, shortID := issueModeGrant(t, h, map[string]any{
		"type": "sub", "name": "extra-share", "alias": "extra-alias", "count": 2, "target": "json", "format": "nodes",
		"options": map[string]any{"mode": "count", "count": 2},
	})
	if r := stepoutShareGet(t, h, shortPath, ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), extraClientMarkers["json"]) {
		t.Fatalf("短链 json 访问失败: %d %.200s", r.Code, r.Body.String())
	}
	if used := modeGrantUsed(h, shortID); used != 1 {
		t.Fatalf("短链核销次数错误: %d", used)
	}
	autoPath, _ := issueModeGrant(t, h, map[string]any{
		"type": "sub", "name": "extra-share", "count": 1, "target": "auto", "format": "nodes",
		"options": map[string]any{"mode": "count", "count": 1},
	})
	if r := stepoutShareGet(t, h, autoPath, "Quantumult X/1.5"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), extraClientMarkers["quantumultx"]) {
		t.Fatalf("自动 UA 分享未解析到 quantumultx: %d %.200s", r.Code, r.Body.String())
	}
	for _, bad := range []map[string]any{
		{"type": "sub", "name": "extra-share", "target": "json", "format": "profile"},
		{"type": "sub", "name": "extra-share", "target": "surfboard", "format": "profile"},
		{"type": "sub", "name": "extra-share", "target": "bogus", "format": "nodes"},
	} {
		if r := stepoutStudioJSON(t, h, http.MethodPost, "/api/v1/token", bad); r.Code != http.StatusBadRequest {
			t.Fatalf("非法签发组合应 400: %d %s", r.Code, r.Body.String())
		}
	}
	legacyPath, legacyID := issueModeGrant(t, h, map[string]any{
		"type": "sub", "name": "extra-share", "count": 1, "options": map[string]any{"mode": "count", "count": 1},
	})
	if r := stepoutShareGet(t, h, legacyPath+"&target=surfboard&format=profile", ""); r.Code == http.StatusOK || modeGrantUsed(h, legacyID) != 0 {
		t.Fatalf("旧分享新目标 profile 应在核销前拒绝: code=%d used=%d", r.Code, modeGrantUsed(h, legacyID))
	}
	if r := stepoutShareGet(t, h, legacyPath+"&target=bogus", ""); r.Code == http.StatusOK || modeGrantUsed(h, legacyID) != 0 {
		t.Fatalf("旧分享非法目标应在核销前拒绝: code=%d used=%d", r.Code, modeGrantUsed(h, legacyID))
	}
	real := stepoutShareGet(t, h, legacyPath+"&target=surfboard", "")
	if real.Code != http.StatusOK || !strings.Contains(real.Body.String(), extraClientMarkers["surfboard"]) || modeGrantUsed(h, legacyID) != 1 {
		t.Fatalf("旧分享无 format 新目标应只按节点导出并核销一次: %d %.200s used=%d", real.Code, real.Body.String(), modeGrantUsed(h, legacyID))
	}
}

// mustSubID 按资源名读取订阅 ID。
func mustSubID(t *testing.T, h *Handler, name string) string {
	t.Helper()
	rec, err := h.store.subStoreGet("subscriptions", name)
	if err != nil {
		t.Fatalf("subscription %q 不存在: %v", name, err)
	}
	return rec.ID
}

// TestExtraTargetsErrorIsolationAndStale 验证错误隔离、脱敏、模板忽略与按目标/格式隔离的 stale 回退。
func TestExtraTargetsErrorIsolationAndStale(t *testing.T) {
	h := newTestHandler(t, nil)
	badID := create(t, h, "subscriptions", Spec{Name: "extra-bad", Source: "local", Content: extraTargetsBadClashNodes})
	base := basePath() + "/subscriptions/" + badID + "/export"
	failed := exportModeDo(t, h, base+"?target=surfboard&format=nodes", "")
	if failed.Code != http.StatusUnprocessableEntity || strings.Contains(failed.Body.String(), "topsecretvalue") || strings.Contains(failed.Body.String(), "B1") {
		t.Fatalf("surfboard 不支持字段应失败且脱敏: %d %s", failed.Code, failed.Body.String())
	}
	check := exportModeDo(t, h, base+"?target=surfboard&format=nodes&check=1", "")
	decoded := exportModeDecode(t, check.Body.Bytes())
	if check.Code != http.StatusUnprocessableEntity || decoded.OK || decoded.Code != "field_or_protocol_unsupported" {
		t.Fatalf("surfboard 检查分类错误: %d %s", check.Code, check.Body.String())
	}
	if strings.Contains(check.Body.String(), "topsecretvalue") || strings.Contains(check.Body.String(), "B1") {
		t.Fatalf("检查响应泄露敏感内容: %s", check.Body.String())
	}
	for _, target := range []string{"json", "singbox", "quantumultx"} {
		if r := exportModeDo(t, h, base+"?target="+target+"&format=nodes", ""); r.Code != http.StatusOK {
			t.Fatalf("%s 不应被 surfboard 失败影响: %d %s", target, r.Code, r.Body.String())
		}
		if r := exportModeDo(t, h, base+"?target="+target+"&format=nodes", ""); r.Header().Get("X-ScriptHub-Cache") != "HIT" {
			t.Fatalf("%s 失败隔离后缓存应保留", target)
		}
	}
	if r := exportModeDo(t, h, base+"?target=surfboard&format=nodes&check=1", ""); r.Code == http.StatusOK {
		t.Fatal("surfboard 检查不应因其它目标成功而通过")
	}
	tplFile := create(t, h, "files", Spec{Name: "extra-tpl", Source: "local", Content: stepoutMihomoTemplate})
	tplSub := create(t, h, "subscriptions", Spec{Name: "extra-tpl-sub", Source: "local", Content: extraTargetsClashNodes, TemplateFileID: tplFile})
	if u := request(t, h, http.MethodPut, basePath()+"/files/"+tplFile, Spec{Name: "extra-tpl", Source: "remote", URLs: []string{"https://example.com/extra-tpl"}}); u.Code != http.StatusOK {
		t.Fatalf("make template remote: %d %s", u.Code, u.Body.String())
	}
	tplBase := basePath() + "/subscriptions/" + tplSub + "/export"
	if r := exportModeDo(t, h, tplBase+"?target=singbox&format=nodes", ""); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), extraClientMarkers["singbox"]) {
		t.Fatalf("新目标 nodes 应忽略模板引用: %d %s", r.Code, r.Body.String())
	}
	brokenCheck := exportModeDo(t, h, tplBase+"?target=singbox&format=profile&check=1", "")
	if bc := exportModeDecode(t, brokenCheck.Body.Bytes()); brokenCheck.Code != http.StatusUnprocessableEntity || bc.Code != "profile_unsupported" {
		t.Fatalf("新目标 profile 应优先返回 profile_unsupported: %d %s", brokenCheck.Code, brokenCheck.Body.String())
	}

	remote := newTestHandler(t, nil)
	remote.cfg.Fetch = func(_ context.Context, _ string, _ map[string]string, w io.Writer) error {
		_, err := io.WriteString(w, extraTargetsClashNodes)
		return err
	}
	remoteID := create(t, remote, "subscriptions", Spec{Name: "extra-remote", Source: "remote", URLs: []string{"https://source.example/extra-remote"}, Refresh: RefreshPolicy{MaxStaleSeconds: 1}})
	remoteBase := basePath() + "/subscriptions/" + remoteID + "/export"
	if r := exportModeDo(t, remote, remoteBase+"?target=singbox&format=nodes", ""); r.Code != http.StatusOK {
		t.Fatalf("singbox 首次导出失败: %d %s", r.Code, r.Body.String())
	}
	if r := exportModeDo(t, remote, remoteBase+"?target=json&format=nodes", ""); r.Code != http.StatusOK {
		t.Fatalf("json 首次导出失败: %d %s", r.Code, r.Body.String())
	}
	record, err := remote.store.Get("subscriptions", remoteID)
	if err != nil {
		t.Fatal(err)
	}
	boxStale := exportModeStaleBody(t, remote, record, "singbox", "nodes")
	jsonStale := exportModeStaleBody(t, remote, record, "json", "nodes")
	if !strings.Contains(boxStale, "\"outbounds\"") || strings.HasPrefix(strings.TrimSpace(jsonStale), "{\"outbounds\"") {
		t.Fatalf("stale 回退按目标串用: %.120s / %.120s", boxStale, jsonStale)
	}
	if _, _, err := remote.exportFailureMode(record, "surfboard", "nodes", false, errors.New("upstream failed")); err == nil {
		t.Fatal("未缓存的新目标不应借用其它目标 stale 成品")
	}
	if len(extraClientTargets) != 6 {
		t.Fatalf("新目标数量异常: %d", len(extraClientTargets))
	}
}

// TestExtraTargetsJSONDocumentContract 校验 json/singbox 目标返回合法 JSON 文档。
func TestExtraTargetsJSONDocumentContract(t *testing.T) {
	h := newTestHandler(t, nil)
	id := create(t, h, "subscriptions", Spec{Name: "extra-json", Source: "local", Content: extraTargetsClashNodes})
	base := basePath() + "/subscriptions/" + id + "/export"
	list := exportModeDo(t, h, base+"?target=json&format=nodes", "")
	var nodes []map[string]any
	if err := json.Unmarshal(list.Body.Bytes(), &nodes); err != nil || len(nodes) != 2 {
		t.Fatalf("json 目标不是节点数组: %v %.200s", err, list.Body.String())
	}
	box := exportModeDo(t, h, base+"?target=singbox&format=nodes", "")
	var doc struct {
		Outbounds []map[string]any `json:"outbounds"`
		Endpoints []any            `json:"endpoints"`
	}
	if err := json.Unmarshal(box.Body.Bytes(), &doc); err != nil || len(doc.Outbounds) != 2 || doc.Endpoints == nil {
		t.Fatalf("singbox 目标结构错误: %v %.200s", err, box.Body.String())
	}
}
