package gistsync

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip 将函数适配为 http.RoundTripper，供测试注入模拟传输。
func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type failingReadCloser struct{}

// Read 模拟响应体读取失败。
func (failingReadCloser) Read([]byte) (int, error) {
	return 0, errors.New("模拟读取失败")
}

// Close 实现 io.Closer 的空关闭操作。
func (failingReadCloser) Close() error { return nil }

type zeroReader struct{}

// Read 持续生成零字节，用于验证超限响应被拒绝。
func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

type wireFile struct {
	Content string `json:"content"`
}

type wirePayload struct {
	Public *bool               `json:"public"`
	Files  map[string]wireFile `json:"files"`
}

// useTransport 临时替换 http.DefaultTransport 并在测试结束后恢复。
func useTransport(t *testing.T, rt http.RoundTripper) {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = rt
	t.Cleanup(func() { http.DefaultTransport = old })
}

// apiResponse 构造带状态码、正文和 Content-Length 的模拟响应。
func apiResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Status:        fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:        http.Header{"Content-Type": []string{"application/json"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

// readWireBody 读取并关闭请求体，失败时终止测试。
func readWireBody(t *testing.T, req *http.Request) []byte {
	t.Helper()
	defer req.Body.Close()
	body, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatalf("读取请求失败: %v", err)
	}
	return body
}

// decodeWirePayload 读取并解析 Gist JSON 请求体。
func decodeWirePayload(t *testing.T, req *http.Request) wirePayload {
	t.Helper()
	body := readWireBody(t, req)
	var payload wirePayload
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("解析请求失败: %v", err)
	}
	return payload
}

// requireRequest 断言请求方法和固定 URL。
func requireRequest(t *testing.T, req *http.Request, method, url string) {
	t.Helper()
	if req.Method != method {
		t.Errorf("method = %s, want %s", req.Method, method)
	}
	if req.URL.String() != url {
		t.Errorf("url = %s, want %s", req.URL.String(), url)
	}
}

// requireHeader 断言请求头的精确值。
func requireHeader(t *testing.T, req *http.Request, key, want string) {
	t.Helper()
	if got := req.Header.Get(key); got != want {
		t.Errorf("%s = %q, want %q", key, got, want)
	}
}

// requireHeaderPresent 断言请求头存在且非空。
func requireHeaderPresent(t *testing.T, req *http.Request, key string) {
	t.Helper()
	if got := req.Header.Get(key); got == "" {
		t.Errorf("%s 为空", key)
	}
}

// requireNoSecrets 断言错误信息不包含敏感内容。
func requireNoSecrets(t *testing.T, err error, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("错误信息泄露敏感内容 %q: %v", secret, err)
		}
	}
}

// requireStoredForm 断言内容按可读原文或二进制封装保存。
func requireStoredForm(t *testing.T, stored string, content []byte, expectRaw bool) {
	t.Helper()
	if expectRaw {
		if stored != string(content) {
			t.Fatalf("可读内容应原样存储: %q", stored)
		}
		return
	}
	if !strings.HasPrefix(stored, binaryPrefix) {
		t.Fatalf("内容应使用二进制封装: %q", stored)
	}
	if stored == string(content) {
		t.Fatal("二进制封装不应等于原始文本")
	}
}

// requireBinaryStored 断言二进制封装可严格解码回原字节。
func requireBinaryStored(t *testing.T, stored string, content []byte) {
	t.Helper()
	if !strings.HasPrefix(stored, binaryPrefix) {
		t.Fatalf("二进制内容缺少编码标记: %q", stored)
	}
	encoded := strings.TrimPrefix(stored, binaryPrefix)
	decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		t.Fatalf("base64 解码失败: %v", err)
	}
	if !bytes.Equal(decoded, content) {
		t.Fatal("二进制内容解码后不一致")
	}
}

// gistGetResponse 构造包含单文件内容的模拟 Gist GET 响应。
func gistGetResponse(t *testing.T, id, name, stored string) *http.Response {
	t.Helper()
	response := map[string]any{
		"id": id,
		"files": map[string]any{
			name: map[string]any{"content": stored, "truncated": false},
		},
	}
	data, err := json.Marshal(response)
	if err != nil {
		t.Fatalf("构造响应失败: %v", err)
	}
	return apiResponse(http.StatusOK, string(data))
}

// TestPutCreatesPrivateGistWithReadableText 验证空 id 创建私密 Gist 且纯文本可读发布。
func TestPutCreatesPrivateGistWithReadableText(t *testing.T) {
	content := []byte("# 配置\nname: <测试> & ok\npath: \"a\\b\"\n")
	var captured wirePayload
	calls := 0
	useTransport(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		requireRequest(t, req, http.MethodPost, apiBaseURL)
		requireHeader(t, req, "Authorization", "Bearer test-token")
		requireHeader(t, req, "Accept", "application/vnd.github+json")
		requireHeader(t, req, "X-GitHub-Api-Version", "2022-11-28")
		requireHeaderPresent(t, req, "User-Agent")
		requireHeader(t, req, "Content-Type", "application/json")
		raw := readWireBody(t, req)
		if !bytes.Contains(raw, []byte("<测试> & ok")) {
			t.Errorf("纯文本内容被错误转义: %s", raw)
		}
		if err := json.Unmarshal(raw, &captured); err != nil {
			t.Fatalf("解析请求失败: %v", err)
		}
		return apiResponse(http.StatusCreated, `{"id":"created-123"}`), nil
	}))

	id, err := Put(context.Background(), "test-token", "", "配置.yaml", content)
	if err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	if id != "created-123" {
		t.Fatalf("id = %q, want created-123", id)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if captured.Public == nil || *captured.Public {
		t.Fatalf("public = %v, want false", captured.Public)
	}
	file, ok := captured.Files["配置.yaml"]
	if !ok {
		t.Fatal("请求缺少目标文件")
	}
	if file.Content != string(content) {
		t.Fatalf("纯文本未原样发布: %q", file.Content)
	}
}

// TestPutPatchesBinaryWithoutChangingVisibility 验证非空 id 使用 PATCH 且不改变公开性字段。
func TestPutPatchesBinaryWithoutChangingVisibility(t *testing.T) {
	content := make([]byte, 256)
	for i := range content {
		content[i] = byte(i)
	}
	calls := 0
	useTransport(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		requireRequest(t, req, http.MethodPatch, apiBaseURL+"/old_gist-1")
		payload := decodeWirePayload(t, req)
		if payload.Public != nil {
			t.Errorf("PATCH 不应携带 public 字段")
		}
		if len(payload.Files) != 1 {
			t.Errorf("files 数量 = %d, want 1", len(payload.Files))
		}
		requireBinaryStored(t, payload.Files["backup.bin"].Content, content)
		return apiResponse(http.StatusOK, `{"id":"old_gist-1"}`), nil
	}))

	id, err := Put(context.Background(), "test-token", "old_gist-1", "backup.bin", content)
	if err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	if id != "old_gist-1" {
		t.Fatalf("id = %q, want old_gist-1", id)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

// TestPutGetRoundTripStoredContent 验证空内容、文本、全字节二进制及标记冲突文本原样往返。
func TestPutGetRoundTripStoredContent(t *testing.T) {
	allBytes := make([]byte, 256)
	for i := range allBytes {
		allBytes[i] = byte(i)
	}
	cases := []struct {
		name      string
		content   []byte
		expectRaw bool
	}{
		{name: "empty", content: []byte{}, expectRaw: true},
		{name: "readable-text", content: []byte("配置: 你好\n<tag> & \"quoted\"\\\n"), expectRaw: true},
		{name: "binary", content: []byte{0, 0xff, 0xfe, 0x80, 1, 2}, expectRaw: false},
		{name: "all-bytes", content: allBytes, expectRaw: false},
		{name: "control-text", content: []byte("a\x00b"), expectRaw: false},
		{name: "prefix-text", content: []byte(binaryPrefix + "看起来像普通文本"), expectRaw: false},
	}
	const gistID = "roundtrip_123"
	const fileName = "往返.dat"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stored string
			calls := 0
			useTransport(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				switch req.Method {
				case http.MethodPost:
					requireRequest(t, req, http.MethodPost, apiBaseURL)
					payload := decodeWirePayload(t, req)
					if payload.Public == nil || *payload.Public {
						t.Error("新 Gist 必须为私密")
					}
					file, ok := payload.Files[fileName]
					if !ok {
						t.Fatal("请求缺少目标文件")
					}
					stored = file.Content
					return apiResponse(http.StatusCreated, `{"id":"roundtrip_123"}`), nil
				case http.MethodGet:
					requireRequest(t, req, http.MethodGet, apiBaseURL+"/"+gistID)
					requireHeader(t, req, "Authorization", "Bearer test-token")
					return gistGetResponse(t, gistID, fileName, stored), nil
				default:
					return nil, fmt.Errorf("意外方法 %s", req.Method)
				}
			}))

			id, err := Put(context.Background(), "test-token", "", fileName, tc.content)
			if err != nil {
				t.Fatalf("Put 失败: %v", err)
			}
			if id != gistID {
				t.Fatalf("id = %q, want %q", id, gistID)
			}
			requireStoredForm(t, stored, tc.content, tc.expectRaw)
			got, err := Get(context.Background(), "test-token", id, fileName)
			if err != nil {
				t.Fatalf("Get 失败: %v", err)
			}
			if calls != 2 {
				t.Fatalf("calls = %d, want 2", calls)
			}
			if !bytes.Equal(got, tc.content) {
				t.Fatalf("往返不一致: got %d bytes, want %d bytes", len(got), len(tc.content))
			}
		})
	}
}

// TestAPIInputValidation 验证非法 token、id、文件名和超限内容在发起请求前被拒绝。
func TestAPIInputValidation(t *testing.T) {
	calls := 0
	useTransport(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("不应发起请求")
	}))
	longToken := strings.Repeat("a", maxTokenBytes+1)
	longID := strings.Repeat("a", maxIDBytes+1)
	longName := strings.Repeat("a", maxNameBytes+1)
	cases := []struct {
		name string
		run  func() error
	}{
		{name: "put-empty-token", run: func() error {
			_, err := Put(context.Background(), "", "", "a.txt", []byte("x"))
			return err
		}},
		{name: "put-long-token", run: func() error {
			_, err := Put(context.Background(), longToken, "", "a.txt", []byte("x"))
			return err
		}},
		{name: "put-token-space", run: func() error {
			_, err := Put(context.Background(), "bad token", "", "a.txt", []byte("x"))
			return err
		}},
		{name: "put-token-newline", run: func() error {
			_, err := Put(context.Background(), "bad\ntoken", "", "a.txt", []byte("x"))
			return err
		}},
		{name: "put-traversal-id", run: func() error {
			_, err := Put(context.Background(), "tok", "../escape", "a.txt", []byte("x"))
			return err
		}},
		{name: "put-long-id", run: func() error {
			_, err := Put(context.Background(), "tok", longID, "a.txt", []byte("x"))
			return err
		}},
		{name: "put-empty-name", run: func() error {
			_, err := Put(context.Background(), "tok", "", "", []byte("x"))
			return err
		}},
		{name: "put-dot-name", run: func() error {
			_, err := Put(context.Background(), "tok", "", ".", []byte("x"))
			return err
		}},
		{name: "put-dotdot-name", run: func() error {
			_, err := Put(context.Background(), "tok", "", "..", []byte("x"))
			return err
		}},
		{name: "put-long-name", run: func() error {
			_, err := Put(context.Background(), "tok", "", longName, []byte("x"))
			return err
		}},
		{name: "put-slash-name", run: func() error {
			_, err := Put(context.Background(), "tok", "", "dir/a.txt", []byte("x"))
			return err
		}},
		{name: "put-backslash-name", run: func() error {
			_, err := Put(context.Background(), "tok", "", `dir\a.txt`, []byte("x"))
			return err
		}},
		{name: "put-control-name", run: func() error {
			_, err := Put(context.Background(), "tok", "", "a\nb.txt", []byte("x"))
			return err
		}},
		{name: "put-invalid-utf8-name", run: func() error {
			_, err := Put(context.Background(), "tok", "", string([]byte{0xff}), []byte("x"))
			return err
		}},
		{name: "put-oversize-content", run: func() error {
			_, err := Put(context.Background(), "tok", "", "a.txt", make([]byte, maxContentBytes+1))
			return err
		}},
		{name: "get-empty-id", run: func() error {
			_, err := Get(context.Background(), "tok", "", "a.txt")
			return err
		}},
		{name: "get-bad-id", run: func() error {
			_, err := Get(context.Background(), "tok", "a/b", "a.txt")
			return err
		}},
		{name: "get-empty-token", run: func() error {
			_, err := Get(context.Background(), "", "gist_123", "a.txt")
			return err
		}},
		{name: "get-empty-name", run: func() error {
			_, err := Get(context.Background(), "tok", "gist_123", "")
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := calls
			err := tc.run()
			if err == nil {
				t.Fatal("期望校验失败")
			}
			if calls != before {
				t.Fatalf("校验失败时不应发起请求，calls = %d", calls)
			}
		})
	}
}

// TestPutResponseErrors 验证状态错误、网络错误、响应超限、解析错误且不泄密。
func TestPutResponseErrors(t *testing.T) {
	const token = "SECRET-TEST-TOKEN"
	cases := []struct {
		name         string
		transport    func() (*http.Response, error)
		wantIs       error
		wantContains string
	}{
		{
			name: "http-status",
			transport: func() (*http.Response, error) {
				return apiResponse(http.StatusInternalServerError, "SECRET-RESPONSE-BODY"), nil
			},
			wantContains: "500",
		},
		{
			name: "network-error",
			transport: func() (*http.Response, error) {
				return nil, errors.New("SIMULATED-NETWORK-ERROR")
			},
		},
		{
			name: "response-too-large",
			transport: func() (*http.Response, error) {
				resp := apiResponse(http.StatusCreated, "{}")
				resp.ContentLength = maxResponseBytes + 1
				return resp, nil
			},
			wantIs: errResponseTooLarge,
		},
		{
			name: "read-error",
			transport: func() (*http.Response, error) {
				return &http.Response{
					StatusCode:    http.StatusCreated,
					Header:        make(http.Header),
					Body:          failingReadCloser{},
					ContentLength: -1,
				}, nil
			},
		},
		{
			name: "invalid-json",
			transport: func() (*http.Response, error) {
				return apiResponse(http.StatusCreated, "{"), nil
			},
		},
		{
			name: "missing-id",
			transport: func() (*http.Response, error) {
				return apiResponse(http.StatusCreated, `{"files":{}}`), nil
			},
		},
		{
			name: "empty-id",
			transport: func() (*http.Response, error) {
				return apiResponse(http.StatusCreated, `{"id":""}`), nil
			},
		},
		{
			name: "invalid-id",
			transport: func() (*http.Response, error) {
				return apiResponse(http.StatusCreated, `{"id":"../bad"}`), nil
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useTransport(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
				return tc.transport()
			}))
			id, err := Put(context.Background(), token, "", "backup.bin", []byte("PAYLOAD-SECRET"))
			if err == nil {
				t.Fatal("期望请求失败")
			}
			if id != "" {
				t.Fatalf("失败时 id = %q, want empty", id)
			}
			if tc.wantIs != nil && !errors.Is(err, tc.wantIs) {
				t.Fatalf("error = %v, want %v", err, tc.wantIs)
			}
			if tc.wantContains != "" && !strings.Contains(err.Error(), tc.wantContains) {
				t.Fatalf("error = %q, want contains %q", err, tc.wantContains)
			}
			requireNoSecrets(t, err, token, "SECRET-RESPONSE-BODY", "PAYLOAD-SECRET", "SIMULATED-NETWORK-ERROR")
		})
	}
}

// TestGetResponseErrors 验证读取 Gist 的状态错误、缺文件、截断和编码错误。
func TestGetResponseErrors(t *testing.T) {
	const token = "SECRET-GET-TOKEN"
	cases := []struct {
		name         string
		status       int
		body         string
		transport    func() (*http.Response, error)
		wantContains string
	}{
		{name: "http-status", status: http.StatusNotFound, body: `{"message":"SECRET-NOT-FOUND"}`, wantContains: "404"},
		{name: "invalid-json", status: http.StatusOK, body: "{"},
		{name: "missing-file", status: http.StatusOK, body: `{"files":{"other.txt":{"content":"x"}}}`},
		{name: "truncated", status: http.StatusOK, body: `{"files":{"backup.bin":{"content":"SECRET-PARTIAL","truncated":true}}}`},
		{name: "missing-content", status: http.StatusOK, body: `{"files":{"backup.bin":{}}}`},
		{
			name:   "invalid-binary",
			status: http.StatusOK,
			body:   fmt.Sprintf(`{"files":{"backup.bin":{"content":%q}}}`, binaryPrefix+"!!!"),
		},
		{
			name: "read-error",
			transport: func() (*http.Response, error) {
				return &http.Response{
					StatusCode:    http.StatusOK,
					Header:        make(http.Header),
					Body:          failingReadCloser{},
					ContentLength: -1,
				}, nil
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useTransport(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
				if tc.transport != nil {
					return tc.transport()
				}
				return apiResponse(tc.status, tc.body), nil
			}))
			got, err := Get(context.Background(), token, "gist_123", "backup.bin")
			if err == nil {
				t.Fatal("期望读取失败")
			}
			if got != nil {
				t.Fatalf("失败时返回非空内容: %d bytes", len(got))
			}
			if tc.wantContains != "" && !strings.Contains(err.Error(), tc.wantContains) {
				t.Fatalf("error = %q, want contains %q", err, tc.wantContains)
			}
			requireNoSecrets(t, err, token, "SECRET-", "SECRET-PARTIAL")
		})
	}
}

// TestReadResponseBodyRejectsStreamOverflow 验证无 Content-Length 的超限流式响应也被拦截。
func TestReadResponseBodyRejectsStreamOverflow(t *testing.T) {
	useTransport(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    http.StatusOK,
			Header:        make(http.Header),
			Body:          io.NopCloser(io.LimitReader(zeroReader{}, maxResponseBytes+1)),
			ContentLength: -1,
		}, nil
	}))
	_, err := Get(context.Background(), "token", "gist_123", "backup.bin")
	if !errors.Is(err, errResponseTooLarge) {
		t.Fatalf("error = %v, want errResponseTooLarge", err)
	}
}

// TestDecodeStoredRejectsOversizedContent 验证文本和二进制封装超过内容上限时被拒绝。
func TestDecodeStoredRejectsOversizedContent(t *testing.T) {
	t.Run("raw", func(t *testing.T) {
		_, err := decodeStored(strings.Repeat("a", maxContentBytes+1))
		if !errors.Is(err, errContentTooLarge) {
			t.Fatalf("error = %v, want errContentTooLarge", err)
		}
	})
	t.Run("binary", func(t *testing.T) {
		raw := make([]byte, maxContentBytes+1)
		stored := binaryPrefix + base64.StdEncoding.EncodeToString(raw)
		_, err := decodeStored(stored)
		if !errors.Is(err, errContentTooLarge) {
			t.Fatalf("error = %v, want errContentTooLarge", err)
		}
	})
}

// TestRedirectsAreRejected 验证发布和读取遇到重定向时不跟随且不泄露敏感信息。
func TestRedirectsAreRejected(t *testing.T) {
	cases := []struct {
		name string
		call func() error
	}{
		{
			name: "put",
			call: func() error {
				_, err := Put(context.Background(), "SECRET-REDIRECT-TOKEN", "", "a.txt", []byte("x"))
				return err
			},
		},
		{
			name: "get",
			call: func() error {
				_, err := Get(context.Background(), "SECRET-REDIRECT-TOKEN", "gist_123", "a.txt")
				return err
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			useTransport(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				resp := apiResponse(http.StatusFound, "SECRET-REDIRECT-BODY")
				resp.Header.Set("Location", "https://example.invalid/next")
				return resp, nil
			}))
			err := tc.call()
			if err == nil {
				t.Fatal("期望重定向被拒绝")
			}
			if calls != 1 {
				t.Fatalf("calls = %d, want 1（不得跟随重定向）", calls)
			}
			if !strings.Contains(err.Error(), "302") {
				t.Fatalf("error = %v, want 状态码 302", err)
			}
			requireNoSecrets(t, err, "SECRET-REDIRECT-TOKEN", "SECRET-REDIRECT-BODY")
		})
	}
}

// TestContextErrors 验证取消和超时语义被保留且错误信息不含 token。
func TestContextErrors(t *testing.T) {
	useTransport(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return nil, req.Context().Err()
	}))
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	deadline, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	cases := []struct {
		name string
		ctx  context.Context
		want error
	}{
		{name: "canceled", ctx: canceled, want: context.Canceled},
		{name: "deadline", ctx: deadline, want: context.DeadlineExceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Get(tc.ctx, "SECRET-CONTEXT-TOKEN", "gist_123", "a.txt")
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if strings.Contains(err.Error(), "SECRET-CONTEXT-TOKEN") {
				t.Fatalf("错误信息泄露 token: %v", err)
			}
		})
	}
}
