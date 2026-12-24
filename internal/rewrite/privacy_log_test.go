package rewrite

import (
	"bytes"
	"context"
	"log"
	"net"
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

// captureRewriteLog 捕获一次 fn 执行期间的进程日志。
func captureRewriteLog(t *testing.T, fn func()) string {
	t.Helper()
	var buf syncBuffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)
	fn()
	return buf.String()
}

// TestFetchErrorLogDoesNotLeakSourceURL 验证重写抓取失败日志不泄露源 URL、host 与原始错误。
func TestFetchErrorLogDoesNotLeakSourceURL(t *testing.T) {
	const marker = "SECRET_REWRITE_MARKER_4b7d91e2"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	cfg := config.LoadConfig()
	cfg.HTTPTimeout = 5
	parser := NewParser(cfg)
	source := "http://" + addr + "/module?token=" + marker
	logs := captureRewriteLog(t, func() {
		_, _ = parser.Parse(context.Background(), ParseInput{
			URLs:       []string{source},
			SourceType: config.SourceTypeQXRewrite,
			TargetApp:  config.TargetSurgeModule,
			Arguments:  map[string]string{},
		})
	})

	if !strings.Contains(logs, "rewrite fetch error") {
		t.Fatalf("missing fetch error log: %q", logs)
	}
	if !strings.Contains(logs, "source=1") || !strings.Contains(logs, "category=") {
		t.Fatalf("log should retain fixed category and source index: %q", logs)
	}
	for _, leaked := range []string{marker, addr, "127.0.0.1", "token=", "connection refused"} {
		if strings.Contains(logs, leaked) {
			t.Fatalf("log leaked %q: %q", leaked, logs)
		}
	}
}
