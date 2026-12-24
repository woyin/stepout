package rule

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

// captureRuleLog 捕获一次 fn 执行期间的进程日志。
func captureRuleLog(t *testing.T, fn func()) string {
	t.Helper()
	var buf syncBuffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)
	fn()
	return buf.String()
}

// TestFetchErrorLogDoesNotLeakSourceURL 验证规则抓取失败日志不泄露源 URL、host 与原始错误。
func TestFetchErrorLogDoesNotLeakSourceURL(t *testing.T) {
	const marker = "SECRET_RULE_MARKER_8f3c2a71"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	cfg := config.LoadConfig()
	cfg.HTTPTimeout = 5
	parser := NewParser(cfg)
	source := "http://" + addr + "/rules?token=" + marker
	logs := captureRuleLog(t, func() {
		_, _ = parser.Parse(context.Background(), ParseInput{
			URLs:      []string{source},
			TargetApp: "surge-rule-set",
			Arguments: map[string]string{},
		})
	})

	if !strings.Contains(logs, "rule fetch error") {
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
