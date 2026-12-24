package server

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/script-hub-org/script-hub/internal/config"
)

// syncBuffer 是并发安全的日志捕获缓冲，避免测试读取日志时与后台日志产生竞态。
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write 在互斥保护下写入日志字节。
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String 在互斥保护下读取已捕获日志。
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureServerLog 捕获一次 fn 执行期间的进程日志。
func captureServerLog(t *testing.T, fn func()) string {
	t.Helper()
	var buf syncBuffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)
	fn()
	return buf.String()
}

// brokenCacheServer 构造缓存目录被替换为普通文件的 Server，用于稳定触发含路径的错误链。
func brokenCacheServer(t *testing.T, marker string) (*Server, *httptest.Server) {
	t.Helper()
	cfg := config.LoadConfig()
	cfg.CacheTTL = 60
	cfg.CacheDir = filepath.Join(t.TempDir(), marker)
	srv := New(cfg)
	t.Cleanup(func() { srv.Shutdown(context.Background()) })
	if err := os.RemoveAll(cfg.CacheDir); err != nil {
		t.Fatalf("remove cache dir: %v", err)
	}
	if err := os.WriteFile(cfg.CacheDir, []byte("blocked"), 0o600); err != nil {
		t.Fatalf("block cache dir: %v", err)
	}
	ts := httptest.NewServer(srv.router)
	t.Cleanup(ts.Close)
	return srv, ts
}

// parserRequestURL 构造 /file/_start_/{src}/_end_/ 形式的转换请求路径。
func parserRequestURL(src, srcType, target string, extra url.Values) string {
	q := url.Values{}
	q.Set("type", srcType)
	if target != "" {
		q.Set("target", target)
	}
	for k, values := range extra {
		for _, v := range values {
			q.Set(k, v)
		}
	}
	return "/file/_start_/" + url.PathEscape(src) + "/_end_/?" + strings.ReplaceAll(q.Encode(), "+", "%20")
}

// TestRuleParserHandlerLogSanitized 验证规则转换处理器日志不泄露错误链中的敏感路径。
func TestRuleParserHandlerLogSanitized(t *testing.T) {
	const marker = "SECRET_SERVER_RULE_9c2e5f10"
	_, ts := brokenCacheServer(t, marker)
	source := "http://127.0.0.1:1/rules?token=" + marker
	target := ts.URL + parserRequestURL(source, config.SourceTypeRuleSet, config.TargetSurgeRuleSet, nil)

	var resp *http.Response
	logs := captureServerLog(t, func() {
		var err error
		resp, err = http.Get(target)
		if err != nil {
			t.Errorf("request: %v", err)
		}
	})
	if resp == nil {
		t.Fatal("no response")
	}
	defer resp.Body.Close()
	body := new(bytes.Buffer)
	_, _ = body.ReadFrom(resp.Body)
	if strings.Contains(body.String(), marker) {
		t.Fatalf("response leaked marker: %q", body.String())
	}
	if !strings.Contains(logs, "ruleParser error") || !strings.Contains(logs, "category=") {
		t.Fatalf("missing sanitized ruleParser log: %q", logs)
	}
	if strings.Contains(logs, marker) {
		t.Fatalf("log leaked cache path marker: %q", logs)
	}
}

// TestRewriteParserHandlerLogSanitized 验证重写转换处理器日志不泄露错误链与源 URL。
func TestRewriteParserHandlerLogSanitized(t *testing.T) {
	const marker = "SECRET_SERVER_REWRITE_1d6a83b4"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("#!name=Test\n"))
	}))
	t.Cleanup(upstream.Close)
	_, ts := brokenCacheServer(t, marker)
	source := upstream.URL + "/module?token=" + marker
	extra := url.Values{"refresh": []string{"true"}}
	target := ts.URL + parserRequestURL(source, config.SourceTypeQXRewrite, config.TargetSurgeModule, extra)

	var resp *http.Response
	logs := captureServerLog(t, func() {
		var err error
		resp, err = http.Get(target)
		if err != nil {
			t.Errorf("request: %v", err)
		}
	})
	if resp == nil {
		t.Fatal("no response")
	}
	defer resp.Body.Close()
	body := new(bytes.Buffer)
	_, _ = body.ReadFrom(resp.Body)
	if strings.Contains(body.String(), marker) {
		t.Fatalf("response leaked marker: %q", body.String())
	}
	if !strings.Contains(logs, "rewriteParser error") || !strings.Contains(logs, "category=") {
		t.Fatalf("missing sanitized rewriteParser log: %q", logs)
	}
	for _, leaked := range []string{marker, upstream.URL} {
		if strings.Contains(logs, leaked) {
			t.Fatalf("log leaked %q: %q", leaked, logs)
		}
	}
}

// TestRunConvertLogSanitized 验证 API 转换路径日志不泄露错误链、源 URL 与请求秘密。
func TestRunConvertLogSanitized(t *testing.T) {
	const marker = "SECRET_SERVER_API_7a4c0d93"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("#!name=Test\n"))
	}))
	t.Cleanup(upstream.Close)
	_, ts := brokenCacheServer(t, marker)

	cases := []struct {
		name string
		body map[string]any
		msg  string
	}{
		{
			name: "rewrite-refresh",
			body: map[string]any{
				"urls":   []string{upstream.URL + "/module?token=" + marker},
				"type":   config.SourceTypeQXRewrite,
				"target": config.TargetSurgeModule,
				"args":   map[string]string{"refresh": "true"},
			},
			msg: "api rewriteParser error",
		},
		{
			name: "rule",
			body: map[string]any{
				"urls":   []string{upstream.URL + "/rules?token=" + marker},
				"type":   config.SourceTypeRuleSet,
				"target": config.TargetSurgeRuleSet,
			},
			msg: "api ruleParser error",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := json.Marshal(tc.body)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var resp *http.Response
			logs := captureServerLog(t, func() {
				resp, err = http.Post(ts.URL+"/api/convert", "application/json", bytes.NewReader(payload))
				if err != nil {
					t.Errorf("post: %v", err)
				}
			})
			if resp == nil {
				t.Fatal("no response")
			}
			defer resp.Body.Close()
			body := new(bytes.Buffer)
			_, _ = body.ReadFrom(resp.Body)
			if strings.Contains(body.String(), marker) {
				t.Fatalf("response leaked marker: %q", body.String())
			}
			if !strings.Contains(logs, tc.msg) || !strings.Contains(logs, "category=") {
				t.Fatalf("missing sanitized log %q: %q", tc.msg, logs)
			}
			for _, leaked := range []string{marker, upstream.URL} {
				if strings.Contains(logs, leaked) {
					t.Fatalf("log leaked %q: %q", leaked, logs)
				}
			}
		})
	}
}

// TestCacheWriteFailureLogSanitized 验证缓存写入失败日志不泄露错误链中的路径。
func TestCacheWriteFailureLogSanitized(t *testing.T) {
	const marker = "SECRET_SERVER_CACHE_3e9b6c27"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("#!name=Test\n"))
	}))
	t.Cleanup(upstream.Close)
	_, ts := brokenCacheServer(t, marker)
	source := upstream.URL + "/module?token=" + marker
	target := ts.URL + parserRequestURL(source, config.SourceTypeQXRewrite, config.TargetSurgeModule, nil)

	var resp *http.Response
	logs := captureServerLog(t, func() {
		var err error
		resp, err = http.Get(target)
		if err != nil {
			t.Errorf("request: %v", err)
		}
	})
	if resp == nil {
		t.Fatal("no response")
	}
	defer resp.Body.Close()
	if !strings.Contains(logs, "缓存写入失败") || !strings.Contains(logs, "category=") {
		t.Fatalf("missing sanitized cache log: %q", logs)
	}
	for _, leaked := range []string{marker, upstream.URL} {
		if strings.Contains(logs, leaked) {
			t.Fatalf("log leaked %q: %q", leaked, logs)
		}
	}
}
