// Package gistsync 提供 GitHub Gist 发布与备份恢复的受限 HTTP 客户端。
// 客户端仅访问固定的 GitHub API 地址，禁止重定向，并对内容和响应体执行内存上限保护。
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
	"unicode"
	"unicode/utf8"
)

// 16 MiB 内容与 48 MiB 响应上限为 256 MB 容器内的请求编码、响应缓冲和解码副本预留内存。
const (
	apiBaseURL       = "https://api.github.com/gists"
	binaryPrefix     = "gistsync-binary-v1\n"
	maxContentBytes  = 16 << 20
	maxResponseBytes = 48 << 20
	maxTokenBytes    = 4096
	maxIDBytes       = 128
	maxNameBytes     = 255
	idAlphabet       = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_"
)

var (
	binaryPrefixBytes   = []byte(binaryPrefix)
	errTokenInvalid     = errors.New("gistsync: token 无效")
	errIDInvalid        = errors.New("gistsync: Gist id 无效")
	errNameInvalid      = errors.New("gistsync: Gist 文件名无效")
	errContentTooLarge  = fmt.Errorf("gistsync: 内容超过 %d MiB 上限", maxContentBytes>>20)
	errResponseTooLarge = fmt.Errorf("gistsync: 响应超过 %d MiB 上限", maxResponseBytes>>20)
	errBinaryInvalid    = errors.New("gistsync: 二进制备份编码无效")
)

// httpClient 禁止跟随任何重定向，并复用 http.DefaultTransport。
var httpClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type requestTarget struct {
	method         string
	url            string
	expectedStatus int
}

type gistFilePayload struct {
	Content string `json:"content"`
}

type createGistPayload struct {
	Public bool                       `json:"public"`
	Files  map[string]gistFilePayload `json:"files"`
}

type updateGistPayload struct {
	Files map[string]gistFilePayload `json:"files"`
}

type gistIDResponse struct {
	ID string `json:"id"`
}

type gistFileResponse struct {
	Content   *string `json:"content"`
	Truncated bool    `json:"truncated"`
}

type gistResponse struct {
	Files map[string]gistFileResponse `json:"files"`
}

// Put 将内容发布到 GitHub Gist：id 为空时创建私密 Gist，否则更新指定 Gist 的目标文件。
// 可读 UTF-8 文本按原文保存以便直接阅读；其他内容使用带标记的 Base64 封装，确保任意二进制原样往返。
// 成功时返回 GitHub 响应中的 Gist id。
func Put(ctx context.Context, token, id, name string, content []byte) (string, error) {
	if err := validatePutInput(token, name, content); err != nil {
		return "", err
	}
	target, err := putTarget(id)
	if err != nil {
		return "", err
	}
	body, err := buildPutBody(id, name, content)
	if err != nil {
		return "", err
	}
	resp, err := doJSONRequest(ctx, target.method, target.url, token, body)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if err := ensureStatus(resp, target.expectedStatus, "发布 Gist"); err != nil {
		return "", err
	}
	data, err := readResponseBody(resp)
	if err != nil {
		return "", err
	}
	return parseGistID(data)
}

// Get 从指定 GitHub Gist 读取目标文件并恢复原始字节内容。
// 可读文本直接返回原文，二进制封装执行严格 Base64 解码；截断、超限或非法响应均返回错误。
func Get(ctx context.Context, token, id, name string) ([]byte, error) {
	if err := validateGetInput(token, id, name); err != nil {
		return nil, err
	}
	resp, err := doJSONRequest(ctx, http.MethodGet, apiBaseURL+"/"+id, token, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := ensureStatus(resp, http.StatusOK, "读取 Gist"); err != nil {
		return nil, err
	}
	data, err := readResponseBody(resp)
	if err != nil {
		return nil, err
	}
	stored, err := extractGistContent(data, name)
	if err != nil {
		return nil, err
	}
	return decodeStored(stored)
}

// validatePutInput 校验发布所需的 token、文件名和内容大小。
func validatePutInput(token, name string, content []byte) error {
	if err := validateToken(token); err != nil {
		return err
	}
	if err := validateName(name); err != nil {
		return err
	}
	if len(content) > maxContentBytes {
		return errContentTooLarge
	}
	return nil
}

// validateGetInput 校验读取所需的 token、Gist id 和文件名。
func validateGetInput(token, id, name string) error {
	if err := validateToken(token); err != nil {
		return err
	}
	if err := validateID(id); err != nil {
		return err
	}
	return validateName(name)
}

// validateToken 拒绝空值、超长值及含空白或控制字符的 token。
func validateToken(token string) error {
	if len(token) == 0 || len(token) > maxTokenBytes {
		return errTokenInvalid
	}
	for i := 0; i < len(token); i++ {
		if token[i] <= 0x20 || token[i] >= 0x7f {
			return errTokenInvalid
		}
	}
	return nil
}

// validateID 拒绝空值、超长值或含非安全字符的 Gist id，避免 URL 路径注入。
func validateID(id string) error {
	if len(id) == 0 || len(id) > maxIDBytes {
		return errIDInvalid
	}
	for i := 0; i < len(id); i++ {
		if !isIDByte(id[i]) {
			return errIDInvalid
		}
	}
	return nil
}

// isIDByte 判断字节是否属于允许的 Gist id 字符集。
func isIDByte(b byte) bool {
	return strings.IndexByte(idAlphabet, b) >= 0
}

// validateName 拒绝空值、超长、非法 UTF-8、路径分隔符及控制字符文件名。
func validateName(name string) error {
	if len(name) == 0 || len(name) > maxNameBytes {
		return errNameInvalid
	}
	if name == "." || name == ".." {
		return errNameInvalid
	}
	if !utf8.ValidString(name) {
		return errNameInvalid
	}
	if hasUnsafeNameRune(name) {
		return errNameInvalid
	}
	return nil
}

// hasUnsafeNameRune 判断文件名是否包含路径分隔符或控制字符。
func hasUnsafeNameRune(name string) bool {
	for _, r := range name {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// putTarget 根据 id 选择创建或更新目标，并校验更新时的 Gist id。
func putTarget(id string) (requestTarget, error) {
	if id == "" {
		return requestTarget{
			method:         http.MethodPost,
			url:            apiBaseURL,
			expectedStatus: http.StatusCreated,
		}, nil
	}
	if err := validateID(id); err != nil {
		return requestTarget{}, err
	}
	return requestTarget{
		method:         http.MethodPatch,
		url:            apiBaseURL + "/" + id,
		expectedStatus: http.StatusOK,
	}, nil
}

// buildPutBody 构造创建或更新 Gist 的 JSON 请求体。
func buildPutBody(id, name string, content []byte) ([]byte, error) {
	files := map[string]gistFilePayload{
		name: {Content: encodeStored(content)},
	}
	if id == "" {
		return encodePayload(createGistPayload{Public: false, Files: files})
	}
	return encodePayload(updateGistPayload{Files: files})
}

// encodePayload 使用不转义 HTML 的 JSON 编码器序列化请求体。
func encodePayload(payload any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return nil, errors.New("gistsync: 编码请求失败")
	}
	return buf.Bytes(), nil
}

// encodeStored 将可读文本原样保存，其余字节封装为带标记的 Base64 文本。
func encodeStored(content []byte) string {
	if isReadableText(content) {
		return string(content)
	}
	return binaryPrefix + base64.StdEncoding.EncodeToString(content)
}

// isReadableText 判断内容是否为可原样发布的可读 UTF-8 文本且不冲突于二进制标记。
func isReadableText(content []byte) bool {
	if !utf8.Valid(content) {
		return false
	}
	if bytes.HasPrefix(content, binaryPrefixBytes) {
		return false
	}
	return !hasBinaryControl(content)
}

// hasBinaryControl 判断内容是否包含除常见空白外的控制字节。
func hasBinaryControl(content []byte) bool {
	for _, b := range content {
		if isBinaryControl(b) {
			return true
		}
	}
	return false
}

// isBinaryControl 判断字节是否为不可读控制字节。
func isBinaryControl(b byte) bool {
	if b == '\n' || b == '\r' || b == '\t' {
		return false
	}
	return b < 0x20 || b == 0x7f
}

// decodeStored 识别并恢复文本或二进制封装内容。
func decodeStored(stored string) ([]byte, error) {
	if !strings.HasPrefix(stored, binaryPrefix) {
		return decodeText(stored)
	}
	return decodeBinary(stored[len(binaryPrefix):])
}

// decodeText 在内存上限内把文本内容转换为字节。
func decodeText(stored string) ([]byte, error) {
	if len(stored) > maxContentBytes {
		return nil, errContentTooLarge
	}
	return []byte(stored), nil
}

// decodeBinary 在大小上限内严格解码 Base64 二进制封装。
func decodeBinary(encoded string) ([]byte, error) {
	if len(encoded) > base64.StdEncoding.EncodedLen(maxContentBytes) {
		return nil, errContentTooLarge
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return nil, errBinaryInvalid
	}
	if len(decoded) > maxContentBytes {
		return nil, errContentTooLarge
	}
	return decoded, nil
}

// doJSONRequest 创建并发送请求，同时将底层错误转换为不泄露敏感信息的错误。
func doJSONRequest(ctx context.Context, method, url, token string, body []byte) (*http.Response, error) {
	req, err := newAPIRequest(ctx, method, url, token, body)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, requestError(err)
	}
	return resp, nil
}

// newAPIRequest 构造带上下文与固定认证头的 API 请求。
func newAPIRequest(ctx context.Context, method, url, token string, body []byte) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, errors.New("gistsync: 创建请求失败")
	}
	applyCommonHeaders(req, token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

// applyCommonHeaders 写入 GitHub API 鉴权与版本请求头。
func applyCommonHeaders(req *http.Request, token string) {
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "stepout-gistsync/1.0")
}

// requestError 保留上下文取消或超时语义，并隐藏其他传输错误细节。
func requestError(err error) error {
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("gistsync: 请求已取消: %w", context.Canceled)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("gistsync: 请求超时: %w", context.DeadlineExceeded)
	}
	return errors.New("gistsync: GitHub 请求失败")
}

// ensureStatus 校验 HTTP 状态码，失败时仅返回操作和状态码。
func ensureStatus(resp *http.Response, expected int, operation string) error {
	if resp.StatusCode != expected {
		return fmt.Errorf("gistsync: %s失败，状态码 %d", operation, resp.StatusCode)
	}
	return nil
}

// readResponseBody 在响应体上限内读取正文，同时拦截超限和读取错误。
func readResponseBody(resp *http.Response) ([]byte, error) {
	if resp.ContentLength > maxResponseBytes {
		return nil, errResponseTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, errors.New("gistsync: 读取响应失败")
	}
	if int64(len(data)) > maxResponseBytes {
		return nil, errResponseTooLarge
	}
	return data, nil
}

// parseGistID 解析并校验 Gist 响应中的 id。
func parseGistID(data []byte) (string, error) {
	var payload gistIDResponse
	if err := json.Unmarshal(data, &payload); err != nil {
		return "", errors.New("gistsync: 解析 Gist 响应失败")
	}
	if err := validateID(payload.ID); err != nil {
		return "", errors.New("gistsync: 响应缺少有效 Gist id")
	}
	return payload.ID, nil
}

// extractGistContent 从 Gist 响应中提取目标文件内容并拒绝缺失或截断结果。
func extractGistContent(data []byte, name string) (string, error) {
	var payload gistResponse
	if err := json.Unmarshal(data, &payload); err != nil {
		return "", errors.New("gistsync: 解析 Gist 响应失败")
	}
	file, ok := payload.Files[name]
	if !ok {
		return "", errors.New("gistsync: 响应缺少目标 Gist 文件")
	}
	if file.Truncated {
		return "", errors.New("gistsync: Gist 文件内容被截断")
	}
	if file.Content == nil {
		return "", errors.New("gistsync: 响应缺少目标文件内容")
	}
	return *file.Content, nil
}
