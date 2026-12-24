package flowinfo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestParseValid(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want map[string]int64
	}{
		{
			name: "标准四字段",
			raw:  "upload=10; download=20; total=100; expire=1700000000",
			want: map[string]int64{"upload": 10, "download": 20, "total": 100, "expire": 1700000000},
		},
		{
			name: "乱序大小写空格和尾分号",
			raw:  " Expire = 42 ; TOTAL=1000; upload=0 ; download=7 ;",
			want: map[string]int64{"upload": 0, "download": 7, "total": 1000, "expire": 42},
		},
		{
			name: "子集字段",
			raw:  "upload=5; expire=0",
			want: map[string]int64{"upload": 5, "expire": 0},
		},
		{
			name: "最大整数",
			raw:  fmt.Sprintf("upload=%d", int64(math.MaxInt64)),
			want: map[string]int64{"upload": math.MaxInt64},
		},
		{
			name: "全零",
			raw:  "upload=0; download=0; total=0; expire=0",
			want: map[string]int64{"upload": 0, "download": 0, "total": 0, "expire": 0},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.raw)
			if err != nil {
				t.Fatalf("Parse(%q) err = %v", tc.raw, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Parse(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestParseInvalid(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"空字符串", ""},
		{"仅空白", "   "},
		{"缺少等号", "upload"},
		{"缺少值", "upload="},
		{"缺少键", "=1"},
		{"负数", "upload=-1"},
		{"正号", "upload=+1"},
		{"小数", "upload=1.5"},
		{"科学计数", "upload=1e3"},
		{"非数字", "upload=abc"},
		{"重复键", "upload=1; upload=2"},
		{"未知字段", "unknown=1"},
		{"中间空字段", "upload=1;;download=2"},
		{"中间空白字段", "upload=1; ;download=2"},
		{"数字溢出", "upload=9223372036854775808"},
		{"多余等号", "upload=1=2"},
		{"仅分隔符", ";;"},
		{"字段缺少值且未知键", "secret=abc"},
		{"超长头部", strings.Repeat("upload=1;", 600)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.raw)
			if err == nil {
				t.Fatalf("Parse(%q) 应返回错误, got=%v", tc.raw, got)
			}
			if got != nil {
				t.Fatalf("Parse(%q) 错误时 map 应为 nil, got=%v", tc.raw, got)
			}
		})
	}
}

func TestParseErrorDoesNotLeakRaw(t *testing.T) {
	cases := []string{
		"secret-token=supersecretvalue",
		"upload=supersecretvalue",
		strings.Repeat("supersecretvalue", 400),
	}
	for _, raw := range cases {
		_, err := Parse(raw)
		if err == nil {
			t.Fatalf("Parse(%q) 应返回错误", raw)
		}
		msg := err.Error()
		if strings.Contains(msg, "supersecretvalue") || strings.Contains(msg, "secret-token") {
			t.Fatalf("错误信息泄露原始头部: %q", msg)
		}
	}
}

func TestReadAggregateSources(t *testing.T) {
	urls := []string{
		"https://example.test/sub?token=fixture-one",
		"https://example.test/sub?token=fixture-two",
		"https://example.test/sub?token=fixture-three",
	}
	headers := map[string]string{"X-Test": "fixture-value"}
	responses := []string{
		"upload=10; download=20; total=100; expire=1000",
		"upload=5; download=6; total=50; expire=500",
		"upload=0; download=0; total=0; expire=0",
	}
	calls := 0
	fetch := func(ctx context.Context, url string, gotHeaders map[string]string, w io.Writer) (int, http.Header, error) {
		if err := ctx.Err(); err != nil {
			return 0, nil, err
		}
		if w == nil {
			t.Fatal("响应体 writer 不能为 nil")
		}
		n, err := w.Write(bytes.Repeat([]byte("body"), 1024))
		if err != nil || n == 0 {
			t.Fatalf("写入丢弃 writer 失败: n=%d err=%v", n, err)
		}
		if url != urls[calls] {
			t.Fatalf("第 %d 次请求 URL = %q", calls, url)
		}
		if !reflect.DeepEqual(gotHeaders, headers) {
			t.Fatalf("第 %d 次请求头 = %v, want %v", calls, gotHeaders, headers)
		}
		gotHeaders["X-Test"] = "mutated-by-callback"
		h := make(http.Header)
		h.Set("Subscription-Userinfo", responses[calls])
		status := http.StatusOK
		calls++
		return status, h, nil
	}
	got, err := Read(context.Background(), fetch, urls, headers)
	if err != nil {
		t.Fatalf("Read err = %v", err)
	}
	want := "upload=15; download=26; total=150; expire=500"
	if got != want {
		t.Fatalf("Read = %q, want %q", got, want)
	}
	if calls != len(urls) {
		t.Fatalf("calls = %d, want %d", calls, len(urls))
	}
	if headers["X-Test"] != "fixture-value" {
		t.Fatalf("原始请求头被回调修改: %v", headers)
	}
}

func TestReadExpireRules(t *testing.T) {
	cases := []struct {
		name      string
		responses []string
		want      string
	}{
		{
			name:      "忽略零过期取最早正数",
			responses: []string{"upload=1; download=2; total=3; expire=0", "upload=1; download=2; total=3; expire=900", "upload=1; download=2; total=3; expire=300"},
			want:      "upload=3; download=6; total=9; expire=300",
		},
		{
			name:      "缺少过期字段视为零",
			responses: []string{"upload=1; download=2; total=3", "upload=1; download=2; total=3; expire=0"},
			want:      "upload=2; download=4; total=6; expire=0",
		},
		{
			name:      "单个来源保持最大值不变",
			responses: []string{"upload=9223372036854775807; download=9223372036854775807; total=9223372036854775807; expire=9223372036854775807"},
			want:      "upload=9223372036854775807; download=9223372036854775807; total=9223372036854775807; expire=9223372036854775807",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			i := 0
			fetch := func(_ context.Context, _ string, _ map[string]string, _ io.Writer) (int, http.Header, error) {
				h := make(http.Header)
				h.Set("Subscription-Userinfo", tc.responses[i])
				i++
				return http.StatusCreated, h, nil
			}
			urls := make([]string, len(tc.responses))
			for j := range urls {
				urls[j] = "https://example.test/sub"
			}
			got, err := Read(context.Background(), fetch, urls, nil)
			if err != nil {
				t.Fatalf("Read err = %v", err)
			}
			if got != tc.want {
				t.Fatalf("Read = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReadInputErrors(t *testing.T) {
	validFetch := func(context.Context, string, map[string]string, io.Writer) (int, http.Header, error) {
		t.Fatal("输入无效时不应调用下载器")
		return 0, nil, nil
	}
	if _, err := Read(nil, validFetch, []string{"https://example.test"}, nil); err == nil {
		t.Fatal("nil ctx 应返回错误")
	}
	if _, err := Read(context.Background(), nil, []string{"https://example.test"}, nil); err == nil {
		t.Fatal("nil fetch 应返回错误")
	}
	if _, err := Read(context.Background(), validFetch, nil, nil); err == nil {
		t.Fatal("空 urls 应返回错误")
	}
	if _, err := Read(context.Background(), validFetch, []string{"   "}, nil); err == nil {
		t.Fatal("空地址应返回错误")
	}
}

func TestReadCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	fetch := func(context.Context, string, map[string]string, io.Writer) (int, http.Header, error) {
		called = true
		return 200, nil, nil
	}
	_, err := Read(ctx, fetch, []string{"https://example.test"}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if called {
		t.Fatal("已取消的上下文不应调用下载器")
	}
}

func TestReadFetchFailureDoesNotLeak(t *testing.T) {
	fixtureURL := "https://example.test/sub?token=fixture-token"
	fixtureHeaders := map[string]string{"X-Test": "fixture-header"}
	fetch := func(context.Context, string, map[string]string, io.Writer) (int, http.Header, error) {
		return 0, nil, fmt.Errorf("请求 %s 头 %v 失败", fixtureURL, fixtureHeaders)
	}
	got, err := Read(context.Background(), fetch, []string{fixtureURL}, fixtureHeaders)
	if err == nil {
		t.Fatal("下载失败应返回错误")
	}
	if got != "" {
		t.Fatalf("失败时结果应为空, got=%q", got)
	}
	assertNoSecrets(t, err.Error(), []string{fixtureURL, "fixture-token", "fixture-header"})
}

func TestReadFetchFailureUsesContextError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	fetch := func(context.Context, string, map[string]string, io.Writer) (int, http.Header, error) {
		cancel()
		return 0, nil, errors.New("transport stopped")
	}
	_, err := Read(ctx, fetch, []string{"https://example.test"}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestReadSuccessAfterContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	fetch := func(context.Context, string, map[string]string, io.Writer) (int, http.Header, error) {
		cancel()
		h := make(http.Header)
		h.Set("Subscription-Userinfo", "upload=1; download=1; total=2; expire=3")
		return http.StatusOK, h, nil
	}
	_, err := Read(ctx, fetch, []string{"https://example.test"}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestReadResponseErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		header http.Header
	}{
		{name: "非成功状态", status: http.StatusBadGateway, header: http.Header{"Subscription-Userinfo": []string{"upload=1; download=1; total=2; expire=3"}}},
		{name: "重定向状态", status: http.StatusFound, header: http.Header{"Subscription-Userinfo": []string{"upload=1; download=1; total=2; expire=3"}}},
		{name: "无响应头集合", status: http.StatusOK, header: nil},
		{name: "缺少流量头", status: http.StatusOK, header: http.Header{}},
		{name: "空白流量头", status: http.StatusOK, header: http.Header{"Subscription-Userinfo": []string{"  "}}},
		{name: "非法流量头", status: http.StatusOK, header: http.Header{"Subscription-Userinfo": []string{"upload=bad"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fetch := func(context.Context, string, map[string]string, io.Writer) (int, http.Header, error) {
				return tc.status, tc.header, nil
			}
			got, err := Read(context.Background(), fetch, []string{"https://example.test/sub?token=fixture-token"}, nil)
			if err == nil {
				t.Fatal("应返回错误")
			}
			if got != "" {
				t.Fatalf("失败时结果应为空, got=%q", got)
			}
			assertNoSecrets(t, err.Error(), []string{"https://example.test", "fixture-token", "upload=bad"})
		})
	}
}

func TestReadOverflow(t *testing.T) {
	max := fmt.Sprintf("%d", int64(math.MaxInt64))
	cases := []struct {
		name   string
		first  string
		second string
	}{
		{
			name:   "upload 溢出",
			first:  "upload=" + max + "; download=0; total=0; expire=0",
			second: "upload=1; download=0; total=0; expire=0",
		},
		{
			name:   "download 溢出",
			first:  "upload=0; download=" + max + "; total=0; expire=0",
			second: "upload=0; download=1; total=0; expire=0",
		},
		{
			name:   "total 溢出",
			first:  "upload=0; download=0; total=" + max + "; expire=0",
			second: "upload=0; download=0; total=1; expire=0",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			responses := []string{tc.first, tc.second}
			i := 0
			fetch := func(context.Context, string, map[string]string, io.Writer) (int, http.Header, error) {
				h := make(http.Header)
				h.Set("Subscription-Userinfo", responses[i])
				i++
				return http.StatusOK, h, nil
			}
			got, err := Read(context.Background(), fetch, []string{"https://a.test", "https://b.test"}, nil)
			if err == nil {
				t.Fatalf("溢出应返回错误, got=%q", got)
			}
			if got != "" {
				t.Fatalf("失败时结果应为空, got=%q", got)
			}
		})
	}
}

func TestReadSecondSourceFailureStops(t *testing.T) {
	urls := []string{"https://a.test/sub?token=fixture-a", "https://b.test/sub?token=fixture-b", "https://c.test/sub?token=fixture-c"}
	calls := 0
	fetch := func(context.Context, string, map[string]string, io.Writer) (int, http.Header, error) {
		calls++
		if calls == 2 {
			return 0, nil, errors.New("upstream fixture-b failed")
		}
		h := make(http.Header)
		h.Set("Subscription-Userinfo", "upload=1; download=2; total=3; expire=4")
		return http.StatusOK, h, nil
	}
	got, err := Read(context.Background(), fetch, urls, nil)
	if err == nil {
		t.Fatal("第二源失败应返回错误")
	}
	if got != "" {
		t.Fatalf("失败时结果应为空, got=%q", got)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
	assertNoSecrets(t, err.Error(), []string{"fixture-a", "fixture-b", "fixture-c", "https://"})
}

func TestHeaderValueAndHelpers(t *testing.T) {
	if got := headerValue(nil); got != "" {
		t.Fatalf("headerValue(nil) = %q", got)
	}
	h := make(http.Header)
	h.Set("Subscription-Userinfo", "  1  ")
	if got := headerValue(h); got != "1" {
		t.Fatalf("headerValue = %q, want 1", got)
	}
	if !isKnownField("upload") || isKnownField("reset") {
		t.Fatal("isKnownField 判断错误")
	}
	if isDecimal("") || isDecimal("12a") || !isDecimal("123") {
		t.Fatal("isDecimal 判断错误")
	}
	if !successStatus(200) || !successStatus(299) || successStatus(199) || successStatus(300) {
		t.Fatal("successStatus 判断错误")
	}
}

func assertNoSecrets(t *testing.T, message string, secrets []string) {
	t.Helper()
	for _, secret := range secrets {
		if strings.Contains(message, secret) {
			t.Fatalf("错误信息泄露敏感内容 %q: %q", secret, message)
		}
	}
}
