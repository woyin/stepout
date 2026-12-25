package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// rcNode 是合成测试节点，不含真实凭据。
const rcNode = "trojan://secretpass@a.example:443#alpha"

// rcClone 发起同源主密钥克隆请求。
func rcClone(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	return scopedDo(t, s, http.MethodPost, "/api/v1/clone", managerTestKey, "", "https://"+adminSite, body, nil)
}

// rcCloneBody 构造克隆请求 JSON。
func rcCloneBody(kind, resource, name string) string {
	b, _ := json.Marshal(map[string]any{"type": kind, "resource": resource, "name": name})
	return string(b)
}

// rcExport 发起同源主密钥配置导出请求。
func rcExport(t *testing.T, s *Server, kind, resource string) *httptest.ResponseRecorder {
	t.Helper()
	q := url.Values{}
	q.Set("type", kind)
	q.Set("resource", resource)
	return scopedDo(t, s, http.MethodGet, "/api/v1/config-export?"+q.Encode(), managerTestKey, "", "https://"+adminSite, "", nil)
}

// rcDecodeExport 解析配置导出文档并校验公共字段。
func rcDecodeExport(t *testing.T, w *httptest.ResponseRecorder, kind string) map[string]any {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("config-export status=%d want=200 body=%s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("config-export 缺少 no-store/nosniff: %v", w.Header())
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("config-export Content-Type=%q", w.Header().Get("Content-Type"))
	}
	cd := w.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd, "attachment;") || !strings.Contains(cd, "filename*=UTF-8''") || strings.ContainsAny(cd, "\r\n") {
		t.Fatalf("config-export Content-Disposition 非法: %q", cd)
	}
	var doc map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatalf("config-export 非 JSON: %v body=%s", err, w.Body.String())
	}
	if doc["format"] != "stepout-config" || doc["version"] != float64(1) || doc["type"] != kind {
		t.Fatalf("config-export 头部字段非法: %s", w.Body.String())
	}
	if _, ok := doc["resource"].(map[string]any); !ok {
		t.Fatalf("config-export 缺少 resource 对象: %s", w.Body.String())
	}
	return doc
}

// rcAssertNoSecrets 确认导出与克隆响应不包含身份、授权、历史、凭据或管理密钥。
func rcAssertNoSecrets(t *testing.T, body string, forbidden ...string) {
	t.Helper()
	base := []string{"shareDigest", "updatedAt", "substore", "_stepoutIdentity", "personal", "audit", managerTestKey, altKey}
	for _, marker := range append(base, forbidden...) {
		if marker == "" {
			continue
		}
		if strings.Contains(body, marker) {
			t.Fatalf("响应泄露 %q: %.400s", marker, body)
		}
	}
}

// TestResourceCloneConfigExportRoundTrip 覆盖订阅/文件/组合三类资源的克隆、导出与重建。
func TestResourceCloneConfigExportRoundTrip(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subBody := scopedJSONBody(t, map[string]any{
		"name": "原订阅 01", "source": "local", "content": rcNode,
		"script": "function operator(xs){xs[0].name='renamed';return xs}", "template": "rules: [MATCH,DIRECT]",
		"processing": map[string]any{"include": "alpha", "sort": true},
	})
	w := scopedDo(t, s, http.MethodPost, "/api/v1/subscriptions", managerTestKey, "", "https://"+adminSite, subBody, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("创建订阅失败 status=%d body=%s", w.Code, w.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatalf("订阅响应无效 body=%s", w.Body.String())
	}
	subID := created.ID
	shareBody := scopedJSONBody(t, map[string]any{})
	shareResp := scopedDo(t, s, http.MethodPost, "/api/v1/subscriptions/"+subID+"/share", managerTestKey, "", "https://"+adminSite, shareBody, nil)
	if shareResp.Code != http.StatusOK {
		t.Fatalf("分享订阅失败 status=%d body=%s", shareResp.Code, shareResp.Body.String())
	}
	var shareOut struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(shareResp.Body.Bytes(), &shareOut)
	shareToken := shareOut.Path[strings.LastIndex(shareOut.Path, "/")+1:]

	// 订阅克隆
	cloneResp := rcClone(t, s, rcCloneBody("sub", subID, "克隆订阅 01"))
	if cloneResp.Code != http.StatusCreated {
		t.Fatalf("克隆订阅 status=%d body=%s", cloneResp.Code, cloneResp.Body.String())
	}
	var cloneOut struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(cloneResp.Body.Bytes(), &cloneOut); err != nil || cloneOut.ID == "" || cloneOut.ID == subID || cloneOut.Type != "sub" || cloneOut.Name != "克隆订阅 01" {
		t.Fatalf("克隆响应非法: %s", cloneResp.Body.String())
	}
	rcAssertNoSecrets(t, cloneResp.Body.String(), subID, shareToken)
	getClone := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+cloneOut.ID, managerTestKey, "", "https://"+adminSite, "", nil)
	if getClone.Code != http.StatusOK {
		t.Fatalf("读取克隆订阅 status=%d body=%s", getClone.Code, getClone.Body.String())
	}
	var cloneDoc struct {
		Spec   map[string]any `json:"spec"`
		Shared bool           `json:"shared"`
	}
	_ = json.Unmarshal(getClone.Body.Bytes(), &cloneDoc)
	if cloneDoc.Shared {
		t.Fatal("克隆订阅不得继承分享授权")
	}
	if cloneDoc.Spec["name"] != "克隆订阅 01" || cloneDoc.Spec["content"] != rcNode || cloneDoc.Spec["script"] != "function operator(xs){xs[0].name='renamed';return xs}" || cloneDoc.Spec["template"] != "rules: [MATCH,DIRECT]" {
		t.Fatalf("克隆订阅业务定义缺失: %s", getClone.Body.String())
	}
	proc, _ := cloneDoc.Spec["processing"].(map[string]any)
	if proc["include"] != "alpha" || proc["sort"] != true {
		t.Fatalf("克隆订阅处理选项缺失: %s", getClone.Body.String())
	}
	if oldShare := scopedDo(t, s, http.MethodGet, "/share/subscriptions/"+cloneOut.ID+"/"+shareToken, "", "", "", "", nil); oldShare.Code != http.StatusNotFound {
		t.Fatalf("旧分享令牌不得访问克隆资源 status=%d", oldShare.Code)
	}
	if srcShare := scopedDo(t, s, http.MethodGet, "/share/subscriptions/"+subID+"/"+shareToken, "", "", "", "", nil); srcShare.Code != http.StatusOK {
		t.Fatalf("克隆不得影响源分享 status=%d body=%s", srcShare.Code, srcShare.Body.String())
	}

	// 订阅配置导出与重建
	exportSub := rcExport(t, s, "sub", subID)
	doc := rcDecodeExport(t, exportSub, "sub")
	rcAssertNoSecrets(t, exportSub.Body.String(), subID, shareToken)
	res := doc["resource"].(map[string]any)
	if res["name"] != "原订阅 01" || res["content"] != rcNode || res["script"] != "function operator(xs){xs[0].name='renamed';return xs}" || res["template"] != "rules: [MATCH,DIRECT]" {
		t.Fatalf("订阅导出业务定义缺失: %v", res)
	}
	res["name"] = "重建订阅 01"
	rebuildBody, _ := json.Marshal(res)
	rebuild := scopedDo(t, s, http.MethodPost, "/api/v1/subscriptions", managerTestKey, "", "https://"+adminSite, string(rebuildBody), nil)
	if rebuild.Code != http.StatusCreated {
		t.Fatalf("由导出重建订阅失败 status=%d body=%s", rebuild.Code, rebuild.Body.String())
	}

	// 文件克隆与导出
	fileID := scopedCreateResource(t, s, managerTestKey, "files", "模板 文件%#.txt", "file-body-01")
	fileClone := rcClone(t, s, rcCloneBody("file", fileID, "克隆 文件.txt"))
	if fileClone.Code != http.StatusCreated {
		t.Fatalf("克隆文件 status=%d body=%s", fileClone.Code, fileClone.Body.String())
	}
	var fileOut struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(fileClone.Body.Bytes(), &fileOut)
	if fileOut.ID == "" || fileOut.ID == fileID {
		t.Fatalf("文件克隆响应非法: %s", fileClone.Body.String())
	}
	fileDoc := rcDecodeExport(t, rcExport(t, s, "file", fileID), "file")
	fileRes := fileDoc["resource"].(map[string]any)
	if fileRes["content"] != "file-body-01" || fileRes["name"] != "模板 文件%#.txt" {
		t.Fatalf("文件导出内容缺失: %v", fileRes)
	}
	fileRes["name"] = "重建文件.txt"
	fileRebuildBody, _ := json.Marshal(fileRes)
	fileRebuild := scopedDo(t, s, http.MethodPost, "/api/v1/files", managerTestKey, "", "https://"+adminSite, string(fileRebuildBody), nil)
	if fileRebuild.Code != http.StatusCreated {
		t.Fatalf("由导出重建文件失败 status=%d body=%s", fileRebuild.Code, fileRebuild.Body.String())
	}

	// 组合克隆与导出（特殊名含斜杠、空格与引号）
	colName := "原组合/特殊 名"
	colBody := scopedJSONBody(t, map[string]any{
		"name": colName, "subscriptions": []string{"原订阅 01"},
		"script": "function operator(xs){xs[0].name='renamed';return xs}", "processing": map[string]any{"sort": true},
	})
	colCreate := scopedDo(t, s, http.MethodPost, "/api/v1/collections", managerTestKey, "", "https://"+adminSite, colBody, nil)
	if colCreate.Code != http.StatusCreated {
		t.Fatalf("创建组合失败 status=%d body=%s", colCreate.Code, colCreate.Body.String())
	}
	colCloneName := "克隆组合/特殊 名%&\"<>"
	colClone := rcClone(t, s, rcCloneBody("col", colName, colCloneName))
	if colClone.Code != http.StatusCreated {
		t.Fatalf("克隆组合 status=%d body=%s", colClone.Code, colClone.Body.String())
	}
	colGet := scopedDo(t, s, http.MethodGet, "/api/v1/collection/"+url.PathEscape(colCloneName), managerTestKey, "", "https://"+adminSite, "", nil)
	if colGet.Code != http.StatusOK {
		t.Fatalf("读取克隆组合 status=%d body=%s", colGet.Code, colGet.Body.String())
	}
	colDoc := rcDecodeExport(t, rcExport(t, s, "col", colName), "col")
	colRes := colDoc["resource"].(map[string]any)
	if colRes["name"] != colName || colRes["script"] != "function operator(xs){xs[0].name='renamed';return xs}" {
		t.Fatalf("组合导出业务定义缺失: %v", colRes)
	}
	if _, leaked := colRes["_stepoutIdentity"]; leaked {
		t.Fatal("组合导出泄露稳定身份")
	}
	colRes["name"] = "重建组合 01"
	colRebuildBody, _ := json.Marshal(colRes)
	colRebuild := scopedDo(t, s, http.MethodPost, "/api/v1/collections", managerTestKey, "", "https://"+adminSite, string(colRebuildBody), nil)
	if colRebuild.Code != http.StatusCreated {
		t.Fatalf("由导出重建组合失败 status=%d body=%s", colRebuild.Code, colRebuild.Body.String())
	}
}

// TestResourceCloneConfigExportAuthAndValidation 覆盖权限边界、方法、查询与请求校验。
func TestResourceCloneConfigExportAuthAndValidation(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subID := scopedCreateResource(t, s, managerTestKey, "subscriptions", "权限订阅", rcNode)
	body := rcCloneBody("sub", subID, "新订阅")

	for _, tc := range []struct {
		name   string
		bearer string
		origin string
		want   int
	}{
		{"anonymous", "", "https://" + adminSite, http.StatusUnauthorized},
		{"legacy_key", altKey, "https://" + adminSite, http.StatusUnauthorized},
		{"cross_origin", managerTestKey, "https://evil.example", http.StatusForbidden},
	} {
		if w := scopedDo(t, s, http.MethodPost, "/api/v1/clone", tc.bearer, "", tc.origin, body, nil); w.Code != tc.want {
			t.Fatalf("clone %s status=%d want=%d body=%s", tc.name, w.Code, tc.want, w.Body.String())
		}
		if w := scopedDo(t, s, http.MethodGet, "/api/v1/config-export?type=sub&resource="+subID, tc.bearer, "", tc.origin, "", nil); w.Code != tc.want {
			t.Fatalf("export %s status=%d want=%d body=%s", tc.name, w.Code, tc.want, w.Body.String())
		}
	}
	if w := shortRequest(t, s, subSite, http.MethodPost, "/api/v1/clone", managerTestKey, body); w.Code != http.StatusNotFound {
		t.Fatalf("旧域 clone status=%d want=404", w.Code)
	}
	if w := shortRequest(t, s, hubSite, http.MethodGet, "/api/v1/config-export?type=sub&resource="+subID, managerTestKey, ""); w.Code != http.StatusNotFound {
		t.Fatalf("Hub 域 export status=%d want=404", w.Code)
	}

	tok := scopedIssue(t, s, managerTestKey, nil,
		`{"name":"clone-read","kind":"subscriptions","resourceId":"`+subID+`","permission":"write","days":7}`)
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/clone", tok.Token, "", "", body, nil); w.Code != http.StatusForbidden {
		t.Fatalf("受限令牌 clone status=%d want=403 body=%s", w.Code, w.Body.String())
	}
	if w := scopedDo(t, s, http.MethodGet, "/api/v1/config-export?type=sub&resource="+subID, tok.Token, "", "", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("受限令牌 export status=%d want=403 body=%s", w.Code, w.Body.String())
	}

	if w := scopedDo(t, s, http.MethodGet, "/api/v1/clone", managerTestKey, "", "https://"+adminSite, "", nil); w.Code != http.StatusMethodNotAllowed || !strings.Contains(w.Header().Get("Allow"), "POST") {
		t.Fatalf("GET clone status=%d allow=%q", w.Code, w.Header().Get("Allow"))
	}
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/config-export?type=sub&resource="+subID, managerTestKey, "", "https://"+adminSite, "{}", nil); w.Code != http.StatusMethodNotAllowed || !strings.Contains(w.Header().Get("Allow"), "GET") {
		t.Fatalf("POST export status=%d allow=%q", w.Code, w.Header().Get("Allow"))
	}
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/clone", managerTestKey, "", "https://"+adminSite, body, map[string]string{"Content-Type": "text/plain"}); w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("clone 非 JSON Content-Type status=%d want=415", w.Code)
	}
	for _, bad := range []string{
		`{"type":"sub","resource":"` + subID + `","name":"x","extra":1}`,
		`{"type":"sub","resource":"` + subID + `","name":"x"}{"type":"sub"}`,
		`{"type":"sub","resource":"` + subID + `"}`,
		`{"type":"bad","resource":"` + subID + `","name":"x"}`,
		`{"type":"sub","resource":"` + subID + `","name":"a\u0000b"}`,
		`{"type":"sub","resource":"` + subID + `","name":"a/b"}`,
		`{"type":"sub","resource":"` + subID + `","name":"` + strings.Repeat("x", 300) + `"}`,
	} {
		if w := rcClone(t, s, bad); w.Code != http.StatusBadRequest {
			t.Fatalf("非法 clone 请求应 400 status=%d body=%s req=%s", w.Code, w.Body.String(), bad)
		}
	}
	if w := rcClone(t, s, rcCloneBody("sub", "ffffffffffffffffffffffffffffffff", "找不到")); w.Code != http.StatusNotFound {
		t.Fatalf("未知订阅 clone status=%d want=404", w.Code)
	}
	if w := rcClone(t, s, rcCloneBody("col", "不存在的组合", "新组合")); w.Code != http.StatusNotFound {
		t.Fatalf("未知组合 clone status=%d want=404", w.Code)
	}
	if w := rcClone(t, s, rcCloneBody("sub", subID, "权限订阅")); w.Code != http.StatusConflict {
		t.Fatalf("同名 clone status=%d want=409 body=%s", w.Code, w.Body.String())
	}
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/clone?x=1", managerTestKey, "", "https://"+adminSite, body, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("clone 带查询串 status=%d want=400", w.Code)
	}
	for _, path := range []string{
		"/api/v1/config-export",
		"/api/v1/config-export?type=sub",
		"/api/v1/config-export?type=sub&resource=" + subID + "&extra=1",
		"/api/v1/config-export?type=sub&type=sub&resource=" + subID,
		"/api/v1/config-export?type=bad&resource=" + subID,
		"/api/v1/config-export?type=sub&resource=",
	} {
		if w := scopedDo(t, s, http.MethodGet, path, managerTestKey, "", "https://"+adminSite, "", nil); w.Code != http.StatusBadRequest {
			t.Fatalf("非法 export 查询应 400 status=%d path=%s body=%s", w.Code, path, w.Body.String())
		}
	}
	if w := rcExport(t, s, "sub", "ffffffffffffffffffffffffffffffff"); w.Code != http.StatusNotFound {
		t.Fatalf("未知订阅 export status=%d want=404", w.Code)
	}
	if w := rcExport(t, s, "col", "不存在的组合"); w.Code != http.StatusNotFound {
		t.Fatalf("未知组合 export status=%d want=404", w.Code)
	}
	_, cookie := sessionLogin(t, s, managerTestKey, true)
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/clone", "", cookie.Value, "https://"+adminSite, rcCloneBody("sub", subID, "会话克隆"), nil); w.Code != http.StatusCreated {
		t.Fatalf("主会话 clone status=%d body=%s", w.Code, w.Body.String())
	}
}

// TestResourceCloneConcurrentAtomic 验证并发同名克隆仅一个成功且不覆盖，不同名克隆全部成功。
func TestResourceCloneConcurrentAtomic(t *testing.T) {
	s := openApp(t, managerConfig(t))
	subID := scopedCreateResource(t, s, managerTestKey, "subscriptions", "并发源", rcNode)
	const workers = 8
	codes := make([]int, workers)
	var wg sync.WaitGroup
	body := rcCloneBody("sub", subID, "并发副本")
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = scopedDo(t, s, http.MethodPost, "/api/v1/clone", managerTestKey, "", "https://"+adminSite, body, nil).Code
		}(i)
	}
	wg.Wait()
	success := 0
	for _, code := range codes {
		switch code {
		case http.StatusCreated:
			success++
		case http.StatusConflict:
		default:
			t.Fatalf("并发同名克隆出现意外状态: %v", codes)
		}
	}
	if success != 1 {
		t.Fatalf("并发同名克隆应仅 1 个成功: %v", codes)
	}
	list := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions", managerTestKey, "", "https://"+adminSite, "", nil)
	if list.Code != http.StatusOK || strings.Count(list.Body.String(), "并发副本") != 1 {
		t.Fatalf("并发同名克隆后列表异常 status=%d body=%s", list.Code, list.Body.String())
	}

	ids := make([]string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			w := scopedDo(t, s, http.MethodPost, "/api/v1/clone", managerTestKey, "", "https://"+adminSite, rcCloneBody("sub", subID, "并行-"+string(rune('a'+i))), nil)
			codes[i] = w.Code
			if w.Code == http.StatusCreated {
				var out struct {
					ID string `json:"id"`
				}
				_ = json.Unmarshal(w.Body.Bytes(), &out)
				ids[i] = out.ID
			}
		}(i)
	}
	wg.Wait()
	seen := map[string]bool{subID: true}
	for i, code := range codes {
		if code != http.StatusCreated || ids[i] == "" {
			t.Fatalf("不同名并发克隆应全部成功: %v", codes)
		}
		if seen[ids[i]] {
			t.Fatalf("并发克隆生成了重复 ID: %q", ids[i])
		}
		seen[ids[i]] = true
	}

	colBody := scopedJSONBody(t, map[string]any{"name": "并发组合源", "subscriptions": []string{"并发源"}})
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/collections", managerTestKey, "", "https://"+adminSite, colBody, nil); w.Code != http.StatusCreated {
		t.Fatalf("创建组合源失败 status=%d body=%s", w.Code, w.Body.String())
	}
	colCodes := make([]int, workers)
	colBodyClone := rcCloneBody("col", "并发组合源", "并发组合副本")
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			colCodes[i] = scopedDo(t, s, http.MethodPost, "/api/v1/clone", managerTestKey, "", "https://"+adminSite, colBodyClone, nil).Code
		}(i)
	}
	wg.Wait()
	colSuccess := 0
	for _, code := range colCodes {
		if code == http.StatusCreated {
			colSuccess++
		} else if code != http.StatusConflict {
			t.Fatalf("并发同名组合克隆出现意外状态: %v", colCodes)
		}
	}
	if colSuccess != 1 {
		t.Fatalf("并发同名组合克隆应仅 1 个成功: %v", colCodes)
	}
}

// TestResourceCloneNameAndTypeIsolation 验证同类重名拒绝、跨类同名允许、类型不匹配与导出身份隔离。
func TestResourceCloneNameAndTypeIsolation(t *testing.T) {
	s := openApp(t, managerConfig(t))
	fileID := scopedCreateResource(t, s, managerTestKey, "files", "共享名称", "file-body-iso")
	if w := rcClone(t, s, rcCloneBody("file", fileID, "同名副本")); w.Code != http.StatusCreated {
		t.Fatalf("文件克隆 status=%d body=%s", w.Code, w.Body.String())
	}
	if w := rcClone(t, s, rcCloneBody("file", fileID, "共享名称")); w.Code != http.StatusConflict {
		t.Fatalf("文件同类重名应 409 status=%d body=%s", w.Code, w.Body.String())
	}
	if w := rcClone(t, s, rcCloneBody("sub", fileID, "错类副本")); w.Code != http.StatusNotFound {
		t.Fatalf("类型不匹配应 404 status=%d body=%s", w.Code, w.Body.String())
	}
	colBody := scopedJSONBody(t, map[string]any{"name": "隔离组合源", "subscriptions": []string{"共享名称"}})
	if w := scopedDo(t, s, http.MethodPost, "/api/v1/collections", managerTestKey, "", "https://"+adminSite, colBody, nil); w.Code != http.StatusCreated {
		t.Fatalf("创建组合源失败 status=%d body=%s", w.Code, w.Body.String())
	}
	if w := rcClone(t, s, rcCloneBody("col", "隔离组合源", "隔离组合副本")); w.Code != http.StatusCreated {
		t.Fatalf("组合克隆 status=%d body=%s", w.Code, w.Body.String())
	}
	if w := rcClone(t, s, rcCloneBody("col", "隔离组合源", "隔离组合源")); w.Code != http.StatusConflict {
		t.Fatalf("组合重名应 409 status=%d body=%s", w.Code, w.Body.String())
	}
	doc := rcDecodeExport(t, rcExport(t, s, "col", "隔离组合源"), "col")
	res := doc["resource"].(map[string]any)
	if _, hasID := res["id"]; hasID {
		t.Fatalf("组合导出不得包含 id 字段: %v", res)
	}
	if _, leaked := res["_stepoutIdentity"]; leaked {
		t.Fatal("组合导出不得包含稳定身份")
	}
}

// TestResourceCloneQuotaLimit 验证克隆受存储字节额度限制且失败不覆盖源资源。
func TestResourceCloneQuotaLimit(t *testing.T) {
	cfg := managerConfig(t)
	cfg.ManagerMaxBytes = 700
	s := openApp(t, cfg)
	longContent := strings.Repeat("n", 400)
	subID := scopedCreateResource(t, s, managerTestKey, "subscriptions", "额度源", longContent)
	w := rcClone(t, s, rcCloneBody("sub", subID, "额度副本"))
	if w.Code != http.StatusInsufficientStorage {
		t.Fatalf("超额度克隆 status=%d want=507 body=%s", w.Code, w.Body.String())
	}
	list := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions", managerTestKey, "", "https://"+adminSite, "", nil)
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), "额度副本") {
		t.Fatalf("超额度克隆不应写入资源 status=%d body=%s", list.Code, list.Body.String())
	}
	src := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+subID, managerTestKey, "", "https://"+adminSite, "", nil)
	if src.Code != http.StatusOK || !strings.Contains(src.Body.String(), longContent) {
		t.Fatalf("超额度克隆不得覆盖源资源 status=%d", src.Code)
	}
}

// rcCreateSubWithTemplate 创建引用本地模板文件的订阅并返回订阅 ID。
func rcCreateSubWithTemplate(t *testing.T, s *Server, name, fileID string) string {
	t.Helper()
	body := scopedJSONBody(t, map[string]any{
		"name": name, "source": "local", "content": rcNode, "templateFileId": fileID,
	})
	w := scopedDo(t, s, http.MethodPost, "/api/v1/subscriptions", managerTestKey, "", "https://"+adminSite, body, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("创建模板引用订阅 status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("模板引用订阅响应无效 body=%s", w.Body.String())
	}
	return out.ID
}

// rcSubResource 读取订阅并返回 spec 映射与 ETag。
func rcSubResource(t *testing.T, s *Server, id string) (map[string]any, string) {
	t.Helper()
	w := scopedDo(t, s, http.MethodGet, "/api/v1/subscriptions/"+id, managerTestKey, "", "https://"+adminSite, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("读取订阅 status=%d body=%s", w.Code, w.Body.String())
	}
	var doc struct {
		Spec map[string]any `json:"spec"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil || doc.Spec == nil {
		t.Fatalf("订阅响应无效 body=%s", w.Body.String())
	}
	return doc.Spec, w.Header().Get("ETag")
}

// TestResourceCloneConfigExportTemplateExpansion 验证导出将本地模板引用展开为内联模板并可在另一实例重建。
func TestResourceCloneConfigExportTemplateExpansion(t *testing.T) {
	s := openApp(t, managerConfig(t))
	const tplContent = "mixed-port: 7890\nproxies: []\nrules:\n  - MATCH,DIRECT\n"
	fileID := scopedCreateFileWithContent(t, s, "本地模板", tplContent)
	subID := rcCreateSubWithTemplate(t, s, "模板引用订阅", fileID)

	export := rcExport(t, s, "sub", subID)
	doc := rcDecodeExport(t, export, "sub")
	res := doc["resource"].(map[string]any)
	if _, leaked := res["templateFileId"]; leaked {
		t.Fatalf("导出不得包含内部 templateFileId: %v", res)
	}
	if res["template"] != tplContent {
		t.Fatalf("导出未展开本地模板内容: %v", res["template"])
	}
	if strings.Contains(export.Body.String(), fileID) {
		t.Fatal("导出正文泄露内部文件资源 ID")
	}
	rcAssertNoSecrets(t, export.Body.String(), fileID)

	// 导出不得修改源资源：源订阅仍保留模板文件引用且无内联模板。
	srcSpec, _ := rcSubResource(t, s, subID)
	if srcSpec["templateFileId"] != fileID {
		t.Fatalf("导出后源订阅模板引用被改动: %v", srcSpec)
	}
	if _, hasInline := srcSpec["template"]; hasInline {
		t.Fatalf("导出后源订阅不应出现内联模板: %v", srcSpec)
	}

	// 在另一隔离实例按既有包装重建并验证导出内容一致。
	other := openApp(t, managerConfig(t))
	rebuildRes := cloneMap(t, res)
	rebuildRes["name"] = "重建模板订阅"
	rebuildBody := scopedJSONBody(t, rebuildRes)
	rebuild := scopedDo(t, other, http.MethodPost, "/api/v1/subscriptions", managerTestKey, "", "https://"+adminSite, rebuildBody, nil)
	if rebuild.Code != http.StatusCreated {
		t.Fatalf("另一实例重建失败 status=%d body=%s", rebuild.Code, rebuild.Body.String())
	}
	var rebuilt struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rebuild.Body.Bytes(), &rebuilt)
	if rebuilt.ID == "" || rebuilt.ID == fileID {
		t.Fatalf("重建响应 ID 非法: %s", rebuild.Body.String())
	}
	rebuiltSpec, _ := rcSubResource(t, other, rebuilt.ID)
	if rebuiltSpec["template"] != tplContent || rebuiltSpec["content"] != rcNode {
		t.Fatalf("重建订阅内容不一致: %v", rebuiltSpec)
	}
	if _, hasRef := rebuiltSpec["templateFileId"]; hasRef {
		t.Fatalf("重建订阅不应包含 templateFileId: %v", rebuiltSpec)
	}
	secondDoc := rcDecodeExport(t, rcExport(t, other, "sub", rebuilt.ID), "sub")
	secondRes := secondDoc["resource"].(map[string]any)
	secondRes["name"] = res["name"]
	if !mapsEqualJSON(t, res, secondRes) {
		t.Fatalf("重建后导出内容与原导出不一致: %v vs %v", res, secondRes)
	}
}

// TestResourceCloneConfigExportTemplateFailures 验证失效、远程与超限模板引用明确失败且不泄露内容。
func TestResourceCloneConfigExportTemplateFailures(t *testing.T) {
	s := openApp(t, managerConfig(t))
	const tplContent = "mixed-port: 7890\nrules:\n  - MATCH,DIRECT\n"
	fileID := scopedCreateFileWithContent(t, s, "将变远程模板", tplContent)
	subID := rcCreateSubWithTemplate(t, s, "失效引用订阅", fileID)
	fileGet := scopedDo(t, s, http.MethodGet, "/api/v1/files/"+fileID, managerTestKey, "", "https://"+adminSite, "", nil)
	if fileGet.Code != http.StatusOK || fileGet.Header().Get("ETag") == "" {
		t.Fatalf("读取模板文件失败 status=%d body=%s", fileGet.Code, fileGet.Body.String())
	}
	remoteBody := scopedJSONBody(t, map[string]any{
		"name": "将变远程模板", "source": "remote", "urls": []string{"https://example.com/tpl"},
	})
	if w := scopedDo(t, s, http.MethodPut, "/api/v1/files/"+fileID, managerTestKey, "", "https://"+adminSite, remoteBody, map[string]string{"If-Match": fileGet.Header().Get("ETag")}); w.Code != http.StatusOK {
		t.Fatalf("切换模板文件为远程失败 status=%d body=%s", w.Code, w.Body.String())
	}
	w := rcExport(t, s, "sub", subID)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("远程模板引用导出应 422 status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "mixed-port") || strings.Contains(w.Body.String(), fileID) {
		t.Fatalf("失败响应不得回显模板内容或内部 ID: %s", w.Body.String())
	}

	// 超限：引用文件正文超过内联模板 1 MiB 上限时必须明确失败。
	bigContent := strings.Repeat("t", (1<<20)+1)
	bigFile := scopedCreateFileWithContent(t, s, "超限模板", bigContent)
	bigSub := rcCreateSubWithTemplate(t, s, "超限引用订阅", bigFile)
	bigW := rcExport(t, s, "sub", bigSub)
	if bigW.Code != http.StatusInsufficientStorage {
		t.Fatalf("超限模板导出应 507 status=%d body=%s", bigW.Code, bigW.Body.String())
	}
	if strings.Contains(bigW.Body.String(), "tttttttttt") || strings.Contains(bigW.Body.String(), bigFile) {
		t.Fatalf("超限失败响应不得回显模板内容或内部 ID: %s", bigW.Body.String())
	}
}

// cloneMap 浅拷贝映射，避免测试修改导出结果影响后续断言。
func cloneMap(t *testing.T, in map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// mapsEqualJSON 通过规范 JSON 序列化比较两个映射语义是否一致。
func mapsEqualJSON(t *testing.T, a, b map[string]any) bool {
	t.Helper()
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		t.Fatalf("序列化失败: %v %v", errA, errB)
	}
	return string(ja) == string(jb)
}
