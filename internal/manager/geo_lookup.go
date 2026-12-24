package manager

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

const (
	// geoLookupMaxRequestBytes 限制 IP 归属查询请求体读取上限。
	geoLookupMaxRequestBytes = 1 << 10
	// geoLookupMaxIPBytes 限制请求中 IP 字符串的最大字节数。
	geoLookupMaxIPBytes = 64
	// geoLookupMaxDBBytes 限制单个本地 MMDB 文件大小，避免占用过多内存。
	geoLookupMaxDBBytes = 64 << 20
	// geoCountryFile 为国家库固定文件名，不接受任何外部路径输入。
	geoCountryFile = "country.mmdb"
	// geoASNFile 为网络归属库固定文件名，不接受任何外部路径输入。
	geoASNFile = "asn.mmdb"
)

// geoLookupRequest 表示 IP 归属查询接口的请求体。
type geoLookupRequest struct {
	// IP 为字面 IPv4 或 IPv6 地址，不接受域名。
	IP string `json:"ip"`
}

// geoLookupResponse 表示 IP 归属查询接口的裸响应，信息仅作注册地与网络归属参考。
type geoLookupResponse struct {
	// IP 为规范化后的查询地址。
	IP string `json:"ip"`
	// CountryCode 为 ISO 3166-1 两位国家代码。
	CountryCode string `json:"countryCode"`
	// Country 为国家名称，优先中文名，其次英文名。
	Country string `json:"country"`
	// ASN 为自治系统编号。
	ASN uint32 `json:"asn"`
	// Organization 为自治系统归属组织。
	Organization string `json:"organization"`
	// CountryAvailable 表示国家库已加载并完成查询。
	CountryAvailable bool `json:"countryAvailable"`
	// ASNAvailable 表示网络归属库已加载并完成查询。
	ASNAvailable bool `json:"asnAvailable"`
	// Found 表示至少一个本地库命中该地址。
	Found bool `json:"found"`
	// Message 仅在库缺失或不可用时给出明确提示。
	Message string `json:"message,omitempty"`
}

// geoCountryRecord 映射国家库中的国家代码与多语言名称。
type geoCountryRecord struct {
	// Country 为国家记录节点。
	Country struct {
		// ISOCode 为两位国家代码。
		ISOCode string `maxminddb:"iso_code"`
		// Names 为按语言区分的国家名称。
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"country"`
}

// geoASNRecord 映射网络归属库中的自治系统编号与组织名称。
type geoASNRecord struct {
	// Number 为自治系统编号。
	Number uint32 `maxminddb:"autonomous_system_number"`
	// Organization 为自治系统归属组织名称。
	Organization string `maxminddb:"autonomous_system_organization"`
}

// geoCountryInfo 保存一次国家库查询结果。
type geoCountryInfo struct {
	// code 为两位国家代码。
	code string
	// name 为国家名称。
	name string
	// found 表示是否命中记录。
	found bool
}

// geoASNInfo 保存一次网络归属库查询结果。
type geoASNInfo struct {
	// number 为自治系统编号。
	number uint32
	// organization 为归属组织名称。
	organization string
	// found 表示是否命中记录。
	found bool
}

// geoResult 抽象一次数据库查询结果，便于测试注入模拟结果。
type geoResult interface {
	// Found 表示地址是否命中数据库记录。
	Found() bool
	// Err 返回查询过程中产生的错误。
	Err() error
	// Decode 将命中记录解析到目标结构。
	Decode(v any) error
}

// mmdbGeoReader 将 maxminddb 读取器适配为 geoReader 接口。
type mmdbGeoReader struct {
	// reader 为底层 MMDB 读取器。
	reader *maxminddb.Reader
}

// Lookup 查询指定地址并返回可解码的结果接口。
func (r mmdbGeoReader) Lookup(ip netip.Addr) geoResult {
	return r.reader.Lookup(ip)
}

// Close 释放底层读取器占用的文件资源。
func (r mmdbGeoReader) Close() error {
	return r.reader.Close()
}

// geoReader 抽象已打开的 MMDB 读取器，便于测试替换实现。
type geoReader interface {
	// Lookup 查询指定地址并返回结果。
	Lookup(ip netip.Addr) geoResult
	// Close 释放读取器占用的文件资源。
	Close() error
}

// openGeoDatabase 为可替换的数据库打开函数，生产默认按需打开本地文件。
var openGeoDatabase = openGeoMMDB

// geoLookup 处理管理域私有的本地 IP 归属查询请求，不解析域名也不访问网络。
func (h *Handler) geoLookup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		h.error(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	req, ok := h.decodeGeoLookupRequest(w, gated)
	if !ok {
		return
	}
	addr, err := parseGeoLookupAddr(req.IP)
	if err != nil {
		h.error(w, http.StatusBadRequest, "ip must be a literal IPv4 or IPv6 address")
		return
	}
	h.json(w, http.StatusOK, h.geoLookupIP(addr))
}

// decodeGeoLookupRequest 严格解码 JSON 请求并限制请求体大小。
func (h *Handler) decodeGeoLookupRequest(w http.ResponseWriter, r *http.Request) (geoLookupRequest, bool) {
	var req geoLookupRequest
	if !h.jsonRequest(w, r) {
		return req, false
	}
	controller := http.NewResponseController(w)
	if deadline, ok := r.Context().Deadline(); ok {
		_ = controller.SetReadDeadline(deadline)
	}
	defer controller.SetReadDeadline(time.Time{})
	r.Body = http.MaxBytesReader(w, r.Body, geoLookupMaxRequestBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		h.geoDecodeError(w, err)
		return req, false
	}
	if r.Context().Err() != nil {
		h.error(w, http.StatusRequestTimeout, "request cancelled")
		return req, false
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		h.error(w, http.StatusBadRequest, "exactly one JSON document is required")
		return req, false
	}
	if req.IP == "" {
		h.error(w, http.StatusBadRequest, "ip is required")
		return req, false
	}
	return req, true
}

// geoDecodeError 将解码错误映射为超限或非法 JSON 响应。
func (h *Handler) geoDecodeError(w http.ResponseWriter, err error) {
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		h.error(w, http.StatusRequestEntityTooLarge, "请求体超过大小限制")
		return
	}
	h.error(w, http.StatusBadRequest, "invalid JSON request")
}

// parseGeoLookupAddr 仅接受字面 IPv4 或 IPv6 地址，拒绝域名、CIDR 与区域标识。
func parseGeoLookupAddr(raw string) (netip.Addr, error) {
	if raw == "" || len(raw) > geoLookupMaxIPBytes || strings.ContainsAny(raw, " \t\r\n") {
		return netip.Addr{}, errors.New("invalid ip literal")
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, errors.New("invalid ip literal")
	}
	if addr.Is4In6() {
		addr = addr.Unmap()
	}
	return addr, nil
}

// geoLookupIP 按需打开当前空间本地库并汇总国家与网络归属信息。
func (h *Handler) geoLookupIP(addr netip.Addr) geoLookupResponse {
	out := geoLookupResponse{IP: addr.String()}
	dir := filepath.Join(h.cfg.DataDir, "geo")
	notes := make([]string, 0, 2)
	if info, note := queryGeoCountry(filepath.Join(dir, geoCountryFile), addr); note != "" {
		notes = append(notes, note)
	} else {
		out.CountryAvailable = true
		out.CountryCode = info.code
		out.Country = info.name
		out.Found = info.found
	}
	if info, note := queryGeoASN(filepath.Join(dir, geoASNFile), addr); note != "" {
		notes = append(notes, note)
	} else {
		out.ASNAvailable = true
		out.ASN = info.number
		out.Organization = info.organization
		if info.found {
			out.Found = true
		}
	}
	out.Message = strings.Join(notes, "；")
	return out
}

// queryGeoCountry 打开国家库并返回命中的国家代码与名称。
func queryGeoCountry(path string, addr netip.Addr) (geoCountryInfo, string) {
	reader, err := openGeoDatabase(path)
	if err != nil {
		return geoCountryInfo{}, geoDatabaseNote(geoCountryFile, err)
	}
	defer reader.Close()
	result := reader.Lookup(addr)
	if result.Err() != nil {
		return geoCountryInfo{}, geoDatabaseNote(geoCountryFile, result.Err())
	}
	if !result.Found() {
		return geoCountryInfo{}, ""
	}
	var record geoCountryRecord
	if err := result.Decode(&record); err != nil {
		return geoCountryInfo{}, geoDatabaseNote(geoCountryFile, err)
	}
	code := strings.ToUpper(strings.TrimSpace(record.Country.ISOCode))
	name := geoCountryName(record.Country.Names)
	if name == "" {
		name = code
	}
	return geoCountryInfo{code: code, name: name, found: true}, ""
}

// queryGeoASN 打开网络归属库并返回命中的自治系统编号与组织。
func queryGeoASN(path string, addr netip.Addr) (geoASNInfo, string) {
	reader, err := openGeoDatabase(path)
	if err != nil {
		return geoASNInfo{}, geoDatabaseNote(geoASNFile, err)
	}
	defer reader.Close()
	result := reader.Lookup(addr)
	if result.Err() != nil {
		return geoASNInfo{}, geoDatabaseNote(geoASNFile, result.Err())
	}
	if !result.Found() {
		return geoASNInfo{}, ""
	}
	var record geoASNRecord
	if err := result.Decode(&record); err != nil {
		return geoASNInfo{}, geoDatabaseNote(geoASNFile, err)
	}
	return geoASNInfo{number: record.Number, organization: strings.TrimSpace(record.Organization), found: true}, ""
}

// geoDatabaseNote 生成不暴露完整路径的缺库或不可用提示。
func geoDatabaseNote(name string, err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return "未找到 geo/" + name + "，对应归属信息不可用"
	}
	return "geo/" + name + " 无法读取，对应归属信息不可用"
}

// openGeoMMDB 校验文件大小与类型后按需打开本地 MMDB 数据库。
func openGeoMMDB(path string) (geoReader, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > geoLookupMaxDBBytes {
		return nil, errors.New("invalid geo database file")
	}
	reader, err := maxminddb.Open(path)
	if err != nil {
		return nil, err
	}
	return mmdbGeoReader{reader: reader}, nil
}

// geoCountryName 优先返回中文国家名，其次英文名，均缺失时返回空串。
func geoCountryName(names map[string]string) string {
	if name := strings.TrimSpace(names["zh-CN"]); name != "" {
		return name
	}
	return strings.TrimSpace(names["en"])
}
