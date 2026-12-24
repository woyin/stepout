package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/script-hub-org/script-hub/internal/config"
)

// jsEncodeURIComponent 复刻浏览器 encodeURIComponent 的编码结果，
// 用于按前端实际生成的复制链接格式构造旧端点请求。
func jsEncodeURIComponent(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isJSURIUnreserved(c) {
			b.WriteByte(c)
			continue
		}
		b.WriteString(fmt.Sprintf("%%%02X", c))
	}
	return b.String()
}

// isJSURIUnreserved 判断字节是否属于 encodeURIComponent 不编码的字符集合。
func isJSURIUnreserved(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	case strings.ContainsRune("-_.!~*'()", rune(c)):
		return true
	}
	return false
}

// conversionLink 按前端复制链接的实际格式生成 /file/_start_/ 链接。
// remote 为原始输入（可含 😂 分隔的多 URL），为空时使用 localtext 本地模式。
func conversionLink(base, sourceType, target, remote, localText, policy string) string {
	q := []string{
		"type=" + jsEncodeURIComponent(sourceType),
		"target=" + jsEncodeURIComponent(target),
	}
	if policy != "" {
		q = append(q, "policy="+jsEncodeURIComponent(policy))
	}
	input := remote
	if input == "" {
		input = "http://local.text"
		q = append(q, "localtext="+jsEncodeURIComponent(localText))
	}
	return base + "/file/_start_/" + jsEncodeURIComponent(input) + "/_end_/?" + strings.Join(q, "&")
}

// fetchConversionLink 发起旧端点 GET 请求并读取状态码与正文。
func fetchConversionLink(t *testing.T, link string) (int, string) {
	t.Helper()
	resp, err := http.Get(link)
	if err != nil {
		t.Fatalf("旧端点请求失败: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取旧端点响应失败: %v", err)
	}
	return resp.StatusCode, string(body)
}

// postConvertJSON 将结构化请求编码为 JSON 后调用 POST /api/convert。
func postConvertJSON(t *testing.T, ts *httptest.Server, payload map[string]any) (int, string) {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("JSON 编码失败: %v", err)
	}
	resp, body := postConvert(t, ts, string(data))
	return resp.StatusCode, body
}

// assertOrder 断言 markers 在 body 中按给定顺序依次出现。
func assertOrder(t *testing.T, body string, markers []string) {
	t.Helper()
	prev := -1
	for _, m := range markers {
		idx := strings.Index(body, m)
		if idx < 0 {
			t.Fatalf("输出缺少 %q:\n%s", m, body)
		}
		if idx <= prev {
			t.Fatalf("标记 %q 顺序错误:\n%s", m, body)
		}
		prev = idx
	}
}

// TestConversionLink_OldFormatMatchesPOSTForRewrite 验证旧端点复制链接
// 对多 URL、顺序、重复、已有百分号编码、+ & # 与 Unicode 的解码结果
// 与 POST /api/convert 完全一致。
func TestConversionLink_OldFormatMatchesPOSTForRewrite(t *testing.T) {
	routes := map[string]string{
		"/a":            "^https?://a\\.example url reject",
		"/b":            "^https?://b\\.example url reject",
		"/plus+sign/路径": "^https?://special\\.example url reject",
		"/a b":          "^https?://percent\\.example url reject",
	}
	wantQuery := map[string]string{
		"/plus+sign/路径": "x=1&y=2",
		"/a b":          "p=1+2&q=3",
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want, ok := wantQuery[r.URL.Path]; ok && r.URL.RawQuery != want {
			http.NotFound(w, r)
			return
		}
		content, ok := routes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, content)
	}))
	defer upstream.Close()
	ts := newTestServer(t)
	urlA := upstream.URL + "/a"
	urlB := upstream.URL + "/b"
	urlSpecial := upstream.URL + "/plus+sign/路径?x=1&y=2#frag"
	urlPercent := upstream.URL + "/a%20b?p=1+2&q=3"

	cases := []struct {
		name  string
		urls  []string
		order []string
	}{
		{"multi-order", []string{urlA, urlB, urlSpecial}, []string{"a.example", "b.example", "special.example"}},
		{"duplicates", []string{urlA, urlB, urlA}, []string{"a.example", "b.example"}},
		{"existing-percent", []string{urlPercent}, []string{"percent.example"}},
		{"plus-unicode-fragment", []string{urlSpecial}, []string{"special.example"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			remote := strings.Join(c.urls, "😂")
			link := conversionLink(ts.URL, "qx-rewrite", "surge-module", remote, "", "")
			getStatus, getBody := fetchConversionLink(t, link)
			if getStatus != http.StatusOK {
				t.Fatalf("旧端点状态=%d 正文=%q 链接=%s", getStatus, getBody, link)
			}
			postStatus, postBody := postConvertJSON(t, ts, map[string]any{
				"type":   "qx-rewrite",
				"target": "surge-module",
				"urls":   c.urls,
			})
			if postStatus != http.StatusOK {
				t.Fatalf("POST 状态=%d 正文=%q", postStatus, postBody)
			}
			if getBody != postBody {
				t.Fatalf("旧端点与 POST 输出不一致\nlink=%s\nget=%q\npost=%q", link, getBody, postBody)
			}
			assertOrder(t, getBody, c.order)
		})
	}
}

// TestConversionLink_LocalTextMatchesPOST 验证本地文本、Unicode 与 policy 参数
// 在旧端点复制链接与 POST 请求下输出一致。
func TestConversionLink_LocalTextMatchesPOST(t *testing.T) {
	ts := newTestServer(t)
	localText := "^https?://本地\\.example url reject"
	link := conversionLink(ts.URL, "qx-rewrite", "surge-module", "", localText, "")
	getStatus, getBody := fetchConversionLink(t, link)
	if getStatus != http.StatusOK {
		t.Fatalf("本地旧端点状态=%d 正文=%q", getStatus, getBody)
	}
	postStatus, postBody := postConvertJSON(t, ts, map[string]any{
		"type":   "qx-rewrite",
		"target": "surge-module",
		"urls":   []string{},
		"args":   map[string]string{"localtext": localText},
	})
	if postStatus != http.StatusOK || getBody != postBody {
		t.Fatalf("本地文本输出不一致 status=%d\nget=%q\npost=%q", postStatus, getBody, postBody)
	}
	for _, want := range []string{"reject", "本地"} {
		if !strings.Contains(getBody, want) {
			t.Fatalf("本地输出缺少 %q:\n%s", want, getBody)
		}
	}

	ruleText := "DOMAIN,本地.example"
	ruleLink := conversionLink(ts.URL, "rule-set", "surge-rule-set", "", ruleText, "DIRECT")
	ruleGetStatus, ruleGetBody := fetchConversionLink(t, ruleLink)
	if ruleGetStatus != http.StatusOK {
		t.Fatalf("本地规则旧端点状态=%d 正文=%q", ruleGetStatus, ruleGetBody)
	}
	rulePostStatus, rulePostBody := postConvertJSON(t, ts, map[string]any{
		"type":   "rule-set",
		"target": "surge-rule-set",
		"urls":   []string{},
		"args":   map[string]string{"localtext": ruleText, "policy": "DIRECT"},
	})
	if rulePostStatus != http.StatusOK || ruleGetBody != rulePostBody {
		t.Fatalf("本地规则输出不一致 status=%d\nget=%q\npost=%q", rulePostStatus, ruleGetBody, rulePostBody)
	}
	if !strings.Contains(ruleGetBody, "DIRECT") {
		t.Fatalf("policy 未生效:\n%s", ruleGetBody)
	}
}

// TestConversionLink_CacheIsolationAndSharedKeys 验证旧链接与 POST 共享缓存键，
// 且 URL 顺序、重复次数、policy 与转换类型均互相隔离。
func TestConversionLink_CacheIsolationAndSharedKeys(t *testing.T) {
	var hitsA, hitsB, hitsC atomic.Int64
	newUpstream := func(hits *atomic.Int64, content string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			fmt.Fprint(w, content)
		}))
		t.Cleanup(s.Close)
		return s
	}
	upA := newUpstream(&hitsA, "^https?://a\\.example url reject")
	upB := newUpstream(&hitsB, "^https?://b\\.example url reject")
	upC := newUpstream(&hitsC, "DOMAIN,policy.example")
	cfg := config.LoadConfig()
	cfg.CacheTTL = 86400
	ts := newTestServerWithCfg(t, cfg)

	// 旧链接 [A,B] 写入缓存，POST 同 URL 数组必须复用同一键。
	linkAB := conversionLink(ts.URL, "qx-rewrite", "surge-module", upA.URL+"😂"+upB.URL, "", "")
	status, bodyAB := fetchConversionLink(t, linkAB)
	if status != http.StatusOK || hitsA.Load() != 1 || hitsB.Load() != 1 {
		t.Fatalf("首次多 URL 请求失败 status=%d hitsA=%d hitsB=%d body=%q", status, hitsA.Load(), hitsB.Load(), bodyAB)
	}
	status, postAB := postConvertJSON(t, ts, map[string]any{
		"type": "qx-rewrite", "target": "surge-module", "urls": []string{upA.URL, upB.URL},
	})
	if status != http.StatusOK || postAB != bodyAB || hitsA.Load() != 1 || hitsB.Load() != 1 {
		t.Fatalf("POST 未复用旧链接缓存 status=%d hitsA=%d hitsB=%d", status, hitsA.Load(), hitsB.Load())
	}

	// 重复 URL 必须分别抓取并形成独立缓存键。
	linkABA := conversionLink(ts.URL, "qx-rewrite", "surge-module", upA.URL+"😂"+upB.URL+"😂"+upA.URL, "", "")
	status, bodyABA := fetchConversionLink(t, linkABA)
	if status != http.StatusOK || hitsA.Load() != 3 || hitsB.Load() != 2 {
		t.Fatalf("重复 URL 未分别抓取 status=%d hitsA=%d hitsB=%d", status, hitsA.Load(), hitsB.Load())
	}
	status, postABA := postConvertJSON(t, ts, map[string]any{
		"type": "qx-rewrite", "target": "surge-module", "urls": []string{upA.URL, upB.URL, upA.URL},
	})
	if status != http.StatusOK || postABA != bodyABA || hitsA.Load() != 3 || hitsB.Load() != 2 {
		t.Fatalf("重复 URL 的 POST 缓存不一致 status=%d hitsA=%d hitsB=%d", status, hitsA.Load(), hitsB.Load())
	}

	// 顺序颠倒必须产生独立缓存键且输出顺序跟随输入。
	linkBA := conversionLink(ts.URL, "qx-rewrite", "surge-module", upB.URL+"😂"+upA.URL, "", "")
	status, bodyBA := fetchConversionLink(t, linkBA)
	if status != http.StatusOK || hitsA.Load() != 4 || hitsB.Load() != 3 {
		t.Fatalf("逆序 URL 未独立抓取 status=%d hitsA=%d hitsB=%d", status, hitsA.Load(), hitsB.Load())
	}
	assertOrder(t, bodyBA, []string{"b.example", "a.example"})
	status, postBA := postConvertJSON(t, ts, map[string]any{
		"type": "qx-rewrite", "target": "surge-module", "urls": []string{upB.URL, upA.URL},
	})
	if status != http.StatusOK || postBA != bodyBA || hitsA.Load() != 4 || hitsB.Load() != 3 {
		t.Fatalf("逆序 URL 的 POST 缓存不一致 status=%d hitsA=%d hitsB=%d", status, hitsA.Load(), hitsB.Load())
	}

	// 规则集 policy 隔离：POST 写入后旧链接复用，不同 policy 重新抓取。
	status, direct := postConvertJSON(t, ts, map[string]any{
		"type": "rule-set", "target": "surge-rule-set", "urls": []string{upC.URL},
		"args": map[string]string{"policy": "DIRECT"},
	})
	if status != http.StatusOK || !strings.Contains(direct, "DIRECT") || hitsC.Load() != 1 {
		t.Fatalf("DIRECT 规则转换失败 status=%d hitsC=%d body=%q", status, hitsC.Load(), direct)
	}
	linkDirect := conversionLink(ts.URL, "rule-set", "surge-rule-set", upC.URL, "", "DIRECT")
	status, getDirect := fetchConversionLink(t, linkDirect)
	if status != http.StatusOK || getDirect != direct || hitsC.Load() != 1 {
		t.Fatalf("规则旧链接未复用 POST 缓存 status=%d hitsC=%d", status, hitsC.Load())
	}
	status, proxy := postConvertJSON(t, ts, map[string]any{
		"type": "rule-set", "target": "surge-rule-set", "urls": []string{upC.URL},
		"args": map[string]string{"policy": "PROXY"},
	})
	if status != http.StatusOK || !strings.Contains(proxy, "PROXY") || proxy == direct || hitsC.Load() != 2 {
		t.Fatalf("PROXY 规则转换未隔离 status=%d hitsC=%d body=%q", status, hitsC.Load(), proxy)
	}
	linkProxy := conversionLink(ts.URL, "rule-set", "surge-rule-set", upC.URL, "", "PROXY")
	status, getProxy := fetchConversionLink(t, linkProxy)
	if status != http.StatusOK || getProxy != proxy || hitsC.Load() != 2 {
		t.Fatalf("规则 PROXY 旧链接缓存不一致 status=%d hitsC=%d", status, hitsC.Load())
	}

	// 同一上游在重写与规则集之间必须使用不同缓存键，且不能覆盖规则集缓存。
	status, _ = postConvertJSON(t, ts, map[string]any{
		"type": "qx-rewrite", "target": "surge-module", "urls": []string{upC.URL},
	})
	if status != http.StatusOK || hitsC.Load() != 3 {
		t.Fatalf("重写与规则集未隔离缓存 status=%d hitsC=%d", status, hitsC.Load())
	}
	status, getDirectAgain := fetchConversionLink(t, linkDirect)
	if status != http.StatusOK || getDirectAgain != direct || hitsC.Load() != 3 {
		t.Fatalf("跨类型请求覆盖了规则集缓存 status=%d hitsC=%d", status, hitsC.Load())
	}
}
