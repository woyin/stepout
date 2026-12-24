// Package flowinfo 负责解析并聚合订阅响应头 Subscription-Userinfo 中的流量与到期信息。
// 所有错误信息均不包含来源地址、请求凭据或原始响应头内容。
package flowinfo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
)

const (
	// userinfoHeaderName 是订阅响应中承载流量信息的标准响应头名称。
	userinfoHeaderName = "Subscription-Userinfo"
	// maxUserinfoBytes 限制单个流量头的最大长度，避免恶意超长输入消耗内存。
	maxUserinfoBytes = 4096
)

var allowedFields = map[string]struct{}{
	"upload":   {},
	"download": {},
	"total":    {},
	"expire":   {},
}

// Parse 解析 Subscription-Userinfo 响应头。
// 支持 upload、download、total、expire 四个非负整数字段，
// 字段顺序任意且可只包含部分字段；键名不区分大小写。
// 出现未知字段、重复字段、空字段、非法数字或数值溢出时返回错误，
// 错误信息不会回显原始头部或字段值。
func Parse(raw string) (map[string]int64, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("流量头为空")
	}
	if len(raw) > maxUserinfoBytes {
		return nil, errors.New("流量头过长")
	}
	result := make(map[string]int64, len(allowedFields))
	parts := strings.Split(raw, ";")
	for index, part := range parts {
		if err := parseSegment(result, part, index == len(parts)-1); err != nil {
			return nil, err
		}
	}
	if len(result) == 0 {
		return nil, errors.New("流量头缺少有效字段")
	}
	return result, nil
}

// parseSegment 解析以分号分隔的单个字段并写入目标映射。
// 仅允许最后一个分段为空，以兼容末尾分号。
func parseSegment(dst map[string]int64, segment string, last bool) error {
	segment = strings.TrimSpace(segment)
	if segment == "" {
		return emptySegmentError(last)
	}
	key, value, ok := strings.Cut(segment, "=")
	if !ok {
		return errors.New("流量头字段缺少等号")
	}
	key = strings.ToLower(strings.TrimSpace(key))
	if !isKnownField(key) {
		return errors.New("流量头包含不支持的字段")
	}
	return storeValue(dst, key, strings.TrimSpace(value))
}

// emptySegmentError 在遇到空分段时生成错误，末尾分号允许被忽略。
func emptySegmentError(last bool) error {
	if last {
		return nil
	}
	return errors.New("流量头包含空字段")
}

// storeValue 校验非负整数值、拒绝重复键并写入映射。
func storeValue(dst map[string]int64, key, value string) error {
	if !isDecimal(value) {
		return fmt.Errorf("流量头字段 %s 不是有效非负整数", key)
	}
	if _, exists := dst[key]; exists {
		return fmt.Errorf("流量头字段 %s 重复", key)
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return fmt.Errorf("流量头字段 %s 超出数值范围", key)
	}
	dst[key] = number
	return nil
}

// isKnownField 判断规范化后的字段名是否属于受支持集合。
func isKnownField(key string) bool {
	_, ok := allowedFields[key]
	return ok
}

// isDecimal 判断字符串是否为非空且仅由 ASCII 十进制数字组成。
func isDecimal(value string) bool {
	if value == "" {
		return false
	}
	for index := 0; index < len(value); index++ {
		if value[index] < '0' || value[index] > '9' {
			return false
		}
	}
	return true
}

// aggregate 保存跨来源聚合后的流量与最早到期时间。
type aggregate struct {
	upload   int64
	download int64
	total    int64
	expire   int64
}

// Read 使用传入的安全下载器依次读取多个订阅源的 Subscription-Userinfo 响应头。
// 下载器收到的响应体写入 io.Discard，避免在内存中缓存正文；
// 每次请求都会获得请求头的独立副本，防止回调篡改调用方数据。
// 聚合时对 upload、download、total 做带溢出检查的求和，
// expire 取所有正数到期时间中的最早值，零表示无到期限制。
// 返回规范化后的 Subscription-Userinfo 字符串；任何来源失败都会返回空字符串和错误，
// 且错误不包含来源地址、请求头或原始响应头。
func Read(ctx context.Context, fetch func(context.Context, string, map[string]string, io.Writer) (int, http.Header, error), urls []string, headers map[string]string) (string, error) {
	if ctx == nil {
		return "", errors.New("上下文不能为空")
	}
	if fetch == nil {
		return "", errors.New("下载器不能为空")
	}
	if len(urls) == 0 {
		return "", errors.New("至少需要一个流量来源地址")
	}
	var sum aggregate
	for index, url := range urls {
		if err := readOne(ctx, fetch, url, headers, &sum); err != nil {
			return "", fmt.Errorf("第 %d 个流量来源处理失败: %w", index+1, err)
		}
	}
	return formatAggregate(sum), nil
}

// readOne 读取单个来源的响应头、校验格式并合并到聚合结果。
func readOne(ctx context.Context, fetch func(context.Context, string, map[string]string, io.Writer) (int, http.Header, error), url string, headers map[string]string, sum *aggregate) error {
	if strings.TrimSpace(url) == "" {
		return errors.New("流量来源地址为空")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	status, responseHeader, err := fetch(ctx, url, cloneHeaders(headers), io.Discard)
	if err != nil {
		return downloadError(ctx)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if !successStatus(status) {
		return fmt.Errorf("返回状态码 %d", status)
	}
	raw := headerValue(responseHeader)
	if raw == "" {
		return errors.New("缺少 Subscription-Userinfo 响应头")
	}
	fields, err := Parse(raw)
	if err != nil {
		return err
	}
	return sum.merge(fields)
}

// downloadError 将下载失败转换为不泄露上游详情的错误，并保留取消上下文语义。
func downloadError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.New("下载流量来源失败")
}

// cloneHeaders 复制请求头，确保回调无法修改调用方传入的映射。
func cloneHeaders(headers map[string]string) map[string]string {
	copied := make(map[string]string, len(headers))
	for key, value := range headers {
		copied[key] = value
	}
	return copied
}

// headerValue 从响应头中读取并裁剪 Subscription-Userinfo 的值。
func headerValue(responseHeader http.Header) string {
	if responseHeader == nil {
		return ""
	}
	return strings.TrimSpace(responseHeader.Get(userinfoHeaderName))
}

// successStatus 判断响应状态码是否属于成功范围。
func successStatus(status int) bool {
	return status >= http.StatusOK && status < http.StatusMultipleChoices
}

// merge 将单来源字段累加到聚合结果。
func (a *aggregate) merge(fields map[string]int64) error {
	if !addField(&a.upload, fields["upload"]) || !addField(&a.download, fields["download"]) {
		return errors.New("流量统计超出数值范围")
	}
	if !addField(&a.total, fields["total"]) {
		return errors.New("流量统计超出数值范围")
	}
	a.mergeExpire(fields["expire"])
	return nil
}

// addField 以溢出检查方式将非负值累加到目标字段。
func addField(dst *int64, value int64) bool {
	if value > math.MaxInt64-*dst {
		return false
	}
	*dst += value
	return true
}

// mergeExpire 忽略零到期时间，并保留所有来源中最早的正数到期时间。
func (a *aggregate) mergeExpire(value int64) {
	if value <= 0 {
		return
	}
	if a.expire == 0 || value < a.expire {
		a.expire = value
	}
}

// formatAggregate 将聚合结果格式化为标准 Subscription-Userinfo 头部值。
func formatAggregate(sum aggregate) string {
	return fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d", sum.upload, sum.download, sum.total, sum.expire)
}
