package manager

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeGeoResult 模拟一次 MMDB 查询结果。
type fakeGeoResult struct {
	found  bool
	err    error
	decode func(v any) error
}

// Found 返回模拟的命中状态。
func (r fakeGeoResult) Found() bool { return r.found && r.err == nil }

// Err 返回模拟的查询错误。
func (r fakeGeoResult) Err() error { return r.err }

// Decode 按类型填充模拟记录或返回预设错误。
func (r fakeGeoResult) Decode(v any) error {
	if r.err != nil {
		return r.err
	}
	if !r.found {
		return nil
	}
	if r.decode != nil {
		return r.decode(v)
	}
	return nil
}

// fakeGeoReader 模拟已打开的 MMDB 读取器并记录查询与关闭。
type fakeGeoReader struct {
	result   fakeGeoResult
	onClose  func()
	onLookup func(netip.Addr)
}

// Lookup 记录查询地址并返回预设结果。
func (r *fakeGeoReader) Lookup(ip netip.Addr) geoResult {
	if r.onLookup != nil {
		r.onLookup(ip)
	}
	return r.result
}

// Close 标记读取器已关闭，验证不常驻打开。
func (r *fakeGeoReader) Close() error {
	if r.onClose != nil {
		r.onClose()
	}
	return nil
}

// stubGeoOpener 替换数据库打开函数并在测试结束后恢复。
func stubGeoOpener(t *testing.T, fn func(path string) (geoReader, error)) {
	t.Helper()
	original := openGeoDatabase
	openGeoDatabase = fn
	t.Cleanup(func() { openGeoDatabase = original })
}

// newGeoTestHandler 构造带重型额度与临时数据目录的处理器。
func newGeoTestHandler(t *testing.T) *Handler {
	t.Helper()
	return &Handler{cfg: Config{DataDir: filepath.Join(t.TempDir(), "manager"), Timeout: time.Second}, slots: make(chan struct{}, 1)}
}

// TestGeoLookupIPMapsCountryAndASN 验证命中记录映射、查询地址与读取器关闭。
func TestGeoLookupIPMapsCountryAndASN(t *testing.T) {
	h := newGeoTestHandler(t)
	var paths []string
	closed := map[string]int{}
	lookups := map[string][]netip.Addr{}
	stubGeoOpener(t, func(path string) (geoReader, error) {
		paths = append(paths, path)
		base := filepath.Base(path)
		switch base {
		case "country.mmdb":
			return &fakeGeoReader{
				onClose:  func() { closed[base]++ },
				onLookup: func(ip netip.Addr) { lookups[base] = append(lookups[base], ip) },
				result: fakeGeoResult{found: true, decode: func(v any) error {
					rec, ok := v.(*geoCountryRecord)
					if !ok {
						return errors.New("unexpected type")
					}
					rec.Country.ISOCode = "us"
					rec.Country.Names = map[string]string{"en": "United States", "zh-CN": "美国"}
					return nil
				}},
			}, nil
		case "asn.mmdb":
			return &fakeGeoReader{
				onClose:  func() { closed[base]++ },
				onLookup: func(ip netip.Addr) { lookups[base] = append(lookups[base], ip) },
				result: fakeGeoResult{found: true, decode: func(v any) error {
					rec, ok := v.(*geoASNRecord)
					if !ok {
						return errors.New("unexpected type")
					}
					rec.Number = 13335
					rec.Organization = "Cloudflare, Inc."
					return nil
				}},
			}, nil
		default:
			return nil, fs.ErrNotExist
		}
	})
	got := h.geoLookupIP(netip.MustParseAddr("1.2.3.4"))
	if got.IP != "1.2.3.4" || got.CountryCode != "US" || got.Country != "美国" || got.ASN != 13335 || got.Organization != "Cloudflare, Inc." {
		t.Fatalf("unexpected lookup mapping: %+v", got)
	}
	if !got.CountryAvailable || !got.ASNAvailable || !got.Found || got.Message != "" {
		t.Fatalf("unexpected availability flags: %+v", got)
	}
	if len(paths) != 2 || !strings.HasSuffix(paths[0], filepath.Join("geo", "country.mmdb")) || !strings.HasSuffix(paths[1], filepath.Join("geo", "asn.mmdb")) {
		t.Fatalf("databases must be resolved under DataDir/geo only: %v", paths)
	}
	if closed["country.mmdb"] != 1 || closed["asn.mmdb"] != 1 {
		t.Fatalf("readers must be closed after lookup: %v", closed)
	}
	if len(lookups["country.mmdb"]) != 1 || lookups["country.mmdb"][0] != netip.MustParseAddr("1.2.3.4") {
		t.Fatalf("unexpected country lookups: %v", lookups["country.mmdb"])
	}
}

// TestGeoLookupIPHandlesMissingCorruptAndNotFound 验证缺库、损坏、未命中与解析错误的组合。
func TestGeoLookupIPHandlesMissingCorruptAndNotFound(t *testing.T) {
	h := newGeoTestHandler(t)
	stubGeoOpener(t, func(path string) (geoReader, error) {
		if filepath.Base(path) == "country.mmdb" {
			return nil, fs.ErrNotExist
		}
		return nil, errors.New("corrupt database")
	})
	got := h.geoLookupIP(netip.MustParseAddr("2001:db8::1"))
	if got.CountryAvailable || got.ASNAvailable || got.Found {
		t.Fatalf("missing or corrupt databases must be unavailable: %+v", got)
	}
	if !strings.Contains(got.Message, "country.mmdb") || !strings.Contains(got.Message, "asn.mmdb") {
		t.Fatalf("message must explain both unavailable files: %q", got.Message)
	}
	stubGeoOpener(t, func(path string) (geoReader, error) {
		if filepath.Base(path) == "country.mmdb" {
			return &fakeGeoReader{result: fakeGeoResult{found: false}}, nil
		}
		return &fakeGeoReader{result: fakeGeoResult{found: true, decode: func(any) error { return errors.New("decode failure") }}}, nil
	})
	got = h.geoLookupIP(netip.MustParseAddr("2001:db8::1"))
	if !got.CountryAvailable || got.CountryCode != "" || got.Country != "" || got.Found {
		t.Fatalf("country not-found must stay available without values: %+v", got)
	}
	if got.ASNAvailable || !strings.Contains(got.Message, "asn.mmdb") {
		t.Fatalf("asn decode failure must be reported: %+v", got)
	}
	stubGeoOpener(t, func(path string) (geoReader, error) {
		return &fakeGeoReader{result: fakeGeoResult{err: errors.New("lookup failure")}}, nil
	})
	got = h.geoLookupIP(netip.MustParseAddr("1.2.3.4"))
	if got.CountryAvailable || got.ASNAvailable || got.Found || got.Message == "" {
		t.Fatalf("lookup error must be reported as unavailable: %+v", got)
	}
}

// TestGeoLookupCountryNameFallback 验证国家名称回退到英文名或国家代码。
func TestGeoLookupCountryNameFallback(t *testing.T) {
	if got := geoCountryName(map[string]string{"en": "Germany"}); got != "Germany" {
		t.Fatalf("expected english fallback: %q", got)
	}
	if got := geoCountryName(map[string]string{"de": "Deutschland"}); got != "" {
		t.Fatalf("unsupported language must not leak arbitrary name: %q", got)
	}
	if got := geoCountryName(nil); got != "" {
		t.Fatalf("nil names must be empty: %q", got)
	}
}

// TestParseGeoLookupAddr 验证仅接受字面 IPv4 或 IPv6 地址。
func TestParseGeoLookupAddr(t *testing.T) {
	good := map[string]string{
		"1.2.3.4":        "1.2.3.4",
		"2001:db8::1":    "2001:db8::1",
		"::ffff:1.2.3.4": "1.2.3.4",
		" 1.2.3.4":       "",
	}
	for input, want := range good {
		addr, err := parseGeoLookupAddr(input)
		if want == "" {
			if err == nil {
				t.Fatalf("input %q must be rejected", input)
			}
			continue
		}
		if err != nil || addr.String() != want {
			t.Fatalf("input %q parsed to %v err=%v", input, addr, err)
		}
	}
	for _, input := range []string{"", "example.com", "1.2.3.0/24", "fe80::1%eth0", "1.2.3.4:80", strings.Repeat("a", 80)} {
		if _, err := parseGeoLookupAddr(input); err == nil {
			t.Fatalf("input %q must be rejected", input)
		}
	}
}

// TestGeoLookupHandlerDirectValidation 验证方法、内容类型、字段与地址校验。
func TestGeoLookupHandlerDirectValidation(t *testing.T) {
	h := newGeoTestHandler(t)
	do := func(method, contentType, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/geo-lookup", strings.NewReader(body))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		rec := httptest.NewRecorder()
		h.geoLookup(rec, req)
		return rec
	}
	if rec := do(http.MethodGet, "", ""); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET must be 405 with Allow: %d", rec.Code)
	}
	if rec := do(http.MethodPost, "text/plain", `{"ip":"1.2.3.4"}`); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("wrong content type must be 415: %d", rec.Code)
	}
	if rec := do(http.MethodPost, "application/json", `{"ip":"example.com"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("domain input must be 400: %d", rec.Code)
	}
	if rec := do(http.MethodPost, "application/json", `{"ip":"1.2.3.4","extra":true}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field must be 400: %d", rec.Code)
	}
	if rec := do(http.MethodPost, "application/json", `{"ip":"1.2.3.4"} `); rec.Code != http.StatusOK {
		t.Fatalf("valid literal ip must be 200: %d %s", rec.Code, rec.Body.String())
	}
}
