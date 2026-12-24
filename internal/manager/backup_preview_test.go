package manager

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// previewRequest 直接调用预检处理器并返回响应记录器。
func previewRequest(t *testing.T, h *Handler, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/restore/preview", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/gzip")
	w := httptest.NewRecorder()
	h.previewRestore(w, req)
	return w
}

// buildBackupArchive 按给定清单文本与记录集合构造 tar.gz 备份流。
func buildBackupArchive(t *testing.T, manifest string, records map[string]Record) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	if manifest != "" {
		if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0600, Size: int64(len(manifest))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(manifest)); err != nil {
			t.Fatal(err)
		}
	}
	ids := make([]string, 0, len(records))
	for id := range records {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		data, err := json.Marshal(records[id])
		if err != nil {
			t.Fatal(err)
		}
		if err = tw.WriteHeader(&tar.Header{Name: id + ".json", Mode: 0600, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err = tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// rawEntry 表示测试构造 tar 归档时的一个原始条目。
type rawEntry struct {
	name string
	data []byte
}

// buildRawArchive 按原始条目顺序构造 tar.gz 备份流，用于覆盖非法与重复条目。
func buildRawArchive(t *testing.T, entries []rawEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: entry.name, Mode: 0600, Size: int64(len(entry.data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// backupFingerprintFor 计算测试记录集合的实际内容指纹。
func backupFingerprintFor(records map[string]Record) string {
	ids := make([]string, 0, len(records))
	for id := range records {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var data strings.Builder
	for _, id := range ids {
		data.WriteString(id)
		data.WriteString(metadataFor(records[id]).Digest)
	}
	return digest(data.String())
}

// readSnapshotBytes 读取当前存储最近生成快照的原始字节。
func readSnapshotBytes(t *testing.T, h *Handler) []byte {
	t.Helper()
	info, err := h.store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(h.store.backupDir(), info.Name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// rootEntries 返回存储根目录的条目名称列表，用于确认没有遗留暂存目录。
func rootEntries(t *testing.T, h *Handler) string {
	t.Helper()
	entries, err := os.ReadDir(h.store.root)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

// TestPreviewRestoreDiffReadOnly 验证预检差异统计、只读性与随后真实恢复结果。
func TestPreviewRestoreDiffReadOnly(t *testing.T) {
	h := newTestHandler(t, nil)
	a := create(t, h, "files", Spec{Name: "A", Source: "local", Content: "alpha-secret"})
	b := create(t, h, "subscriptions", Spec{Name: "B", Source: "local", Content: "sub-secret"})
	d := create(t, h, "files", Spec{Name: "D", Source: "local", Content: "delta-secret"})
	raw := readSnapshotBytes(t, h)
	backupsBefore, err := h.store.Backups()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.store.Save("files", a, Spec{Name: "A", Source: "local", Content: "alpha-edited"}); err != nil {
		t.Fatal(err)
	}
	if err = h.store.Delete("subscriptions", b); err != nil {
		t.Fatal(err)
	}
	c := create(t, h, "files", Spec{Name: "C", Source: "local", Content: "gamma-secret"})
	entriesBefore := rootEntries(t, h)
	w := previewRequest(t, h, raw)
	if w.Code != http.StatusOK {
		t.Fatalf("preview status %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "alpha") {
		t.Fatal("preview leaked resource content")
	}
	var preview RestorePreview
	if err = json.Unmarshal(w.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Subscriptions != 1 || preview.Files != 2 || preview.Added != 1 || preview.Changed != 1 || preview.Removed != 1 || preview.Unchanged != 1 || preview.Fingerprint == "" {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if entriesBefore != rootEntries(t, h) {
		t.Fatal("preview left staging data")
	}
	if got, err := h.store.Get("files", a); err != nil || got.Spec.Content != "alpha-edited" {
		t.Fatal("preview changed resource", err)
	}
	if _, err = h.store.Get("subscriptions", b); err == nil {
		t.Fatal("preview restored deleted resource")
	}
	if _, err = h.store.Get("files", c); err != nil {
		t.Fatal("preview removed resource", err)
	}
	backupsAfter, err := h.store.Backups()
	if err != nil || len(backupsAfter) != len(backupsBefore) || backupsAfter[0].Name != backupsBefore[0].Name {
		t.Fatal("preview changed snapshot list", err)
	}
	if _, err = h.store.Restore(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	if got, _ := h.store.Get("files", a); got.Spec.Content != "alpha-secret" {
		t.Fatal("restore did not restore A")
	}
	if _, err = h.store.Get("subscriptions", b); err != nil {
		t.Fatal("restore did not restore B", err)
	}
	if _, err = h.store.Get("files", c); err == nil {
		t.Fatal("restore did not remove C")
	}
	if got, _ := h.store.Get("files", d); got.Spec.Content != "delta-secret" {
		t.Fatal("restore changed D")
	}
}

// TestPreviewRestoreRejectsInvalidArchives 验证损坏流、非法条目、超限与共享额度拒绝。
func TestPreviewRestoreRejectsInvalidArchives(t *testing.T) {
	h := newTestHandler(t, nil)
	id := create(t, h, "files", Spec{Name: "f", Source: "local", Content: "body"})
	raw := readSnapshotBytes(t, h)
	entries := rootEntries(t, h)
	corrupt := append([]byte(nil), raw...)
	corrupt[len(corrupt)-5] ^= 0xff
	record, _ := json.Marshal(Record{ID: id, Kind: "files", Spec: Spec{Name: "f", Source: "local", Content: "body"}})
	traversal := buildRawArchive(t, []rawEntry{
		{name: "manifest.json", data: []byte(`{"format":1}`)},
		{name: "../escape.json", data: []byte(`{}`)},
	})
	duplicate := buildRawArchive(t, []rawEntry{
		{name: "manifest.json", data: []byte(`{"format":1}`)},
		{name: id + ".json", data: record},
		{name: id + ".json", data: record},
	})
	cases := []struct {
		name string
		body []byte
		code int
	}{
		{"corrupt", corrupt, http.StatusBadRequest},
		{"garbage", []byte("not-gzip"), http.StatusBadRequest},
		{"traversal", traversal, http.StatusBadRequest},
		{"duplicate", duplicate, http.StatusBadRequest},
	}
	for _, tc := range cases {
		w := previewRequest(t, h, tc.body)
		if w.Code != tc.code {
			t.Fatalf("%s status %d: %s", tc.name, w.Code, w.Body.String())
		}
		if entries != rootEntries(t, h) {
			t.Fatalf("%s left staging data", tc.name)
		}
	}
	h.store.maxBytes = 32
	if w := previewRequest(t, h, raw); w.Code != http.StatusInsufficientStorage {
		t.Fatalf("oversized preview status %d: %s", w.Code, w.Body.String())
	}
	if _, err := h.store.Restore(bytes.NewReader(raw)); err == nil {
		t.Fatal("oversized restore accepted")
	}
	h.store.maxBytes = 32 << 20
	if got, err := h.store.Get("files", id); err != nil || got.Spec.Content != "body" {
		t.Fatal("rejected previews changed data", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/restore/preview", nil)
	w := httptest.NewRecorder()
	h.previewRestore(w, req)
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("method check %d %q", w.Code, w.Header().Get("Allow"))
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/restore/preview", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	h.previewRestore(w, req)
	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("content type check %d", w.Code)
	}
	for range cap(h.slots) {
		h.slots <- struct{}{}
	}
	h.cfg.Timeout = 60 * time.Millisecond
	w = previewRequest(t, h, raw)
	h.cfg.Timeout = 3 * time.Second
	for range cap(h.slots) {
		<-h.slots
	}
	if w.Code != http.StatusGatewayTimeout {
		t.Fatalf("shared quota check %d: %s", w.Code, w.Body.String())
	}
}

// TestPreviewRestoreLegacyManifest 验证无指纹旧清单可预检和恢复，而指纹不符或未知版本被拒绝。
func TestPreviewRestoreLegacyManifest(t *testing.T) {
	h := newTestHandler(t, nil)
	id := "0123456789abcdef0123456789abcdef"
	record := Record{ID: id, Kind: "files", Spec: Spec{Name: "legacy", Source: "local", Content: "old-body"}}
	records := map[string]Record{id: record}
	legacy := buildBackupArchive(t, `{"format":1,"createdAt":"2024-01-01T00:00:00Z"}`, records)
	w := previewRequest(t, h, legacy)
	if w.Code != http.StatusOK {
		t.Fatalf("legacy preview %d: %s", w.Code, w.Body.String())
	}
	var preview RestorePreview
	if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Files != 1 || preview.Added != 1 || preview.Fingerprint != backupFingerprintFor(records) {
		t.Fatalf("legacy preview fields: %+v", preview)
	}
	if _, err := h.store.Restore(bytes.NewReader(legacy)); err != nil {
		t.Fatal(err)
	}
	if got, err := h.store.Get("files", id); err != nil || got.Spec.Content != "old-body" {
		t.Fatal("legacy restore failed", err)
	}
	matched := buildBackupArchive(t, `{"format":1,"fingerprint":"`+backupFingerprintFor(records)+`"}`, records)
	if w = previewRequest(t, h, matched); w.Code != http.StatusOK {
		t.Fatalf("matched fingerprint %d: %s", w.Code, w.Body.String())
	}
	mismatch := buildBackupArchive(t, `{"format":1,"fingerprint":"`+strings.Repeat("a", 64)+`"}`, records)
	if w = previewRequest(t, h, mismatch); w.Code != http.StatusBadRequest {
		t.Fatalf("mismatch fingerprint %d: %s", w.Code, w.Body.String())
	}
	if _, err := h.store.Restore(bytes.NewReader(mismatch)); err == nil {
		t.Fatal("mismatch fingerprint restore accepted")
	}
	future := buildBackupArchive(t, `{"format":2}`, records)
	if w = previewRequest(t, h, future); w.Code != http.StatusBadRequest {
		t.Fatalf("future format %d: %s", w.Code, w.Body.String())
	}
	missing := buildBackupArchive(t, "", records)
	if w = previewRequest(t, h, missing); w.Code != http.StatusBadRequest {
		t.Fatalf("missing manifest %d: %s", w.Code, w.Body.String())
	}
}

// TestPreviewRestoreConcurrent 验证并发预检结果一致且不改变持久数据。
func TestPreviewRestoreConcurrent(t *testing.T) {
	h := newTestHandler(t, nil)
	create(t, h, "files", Spec{Name: "f", Source: "local", Content: "concurrent"})
	raw := readSnapshotBytes(t, h)
	want := previewRequest(t, h, raw)
	var wantPreview RestorePreview
	if err := json.Unmarshal(want.Body.Bytes(), &wantPreview); err != nil {
		t.Fatal(err)
	}
	entries := rootEntries(t, h)
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 3 {
				got, err := h.store.PreviewRestore(bytes.NewReader(raw))
				if err != nil {
					errs <- err
					return
				}
				if got != wantPreview {
					errs <- errPreviewMismatch
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if entries != rootEntries(t, h) {
		t.Fatal("concurrent previews left staging data")
	}
	if got, err := h.store.Get("files", wantPreviewID(t, h)); err != nil || got.Spec.Content != "concurrent" {
		t.Fatal("concurrent preview changed data", err)
	}
}

// errPreviewMismatch 表示并发预检结果与基线不一致。
var errPreviewMismatch = &previewMismatchError{}

// previewMismatchError 是并发预检不一致错误类型。
type previewMismatchError struct{}

// Error 返回并发预检不一致的错误文本。
func (e *previewMismatchError) Error() string { return "concurrent preview mismatch" }

// wantPreviewID 返回当前唯一的资源 ID。
func wantPreviewID(t *testing.T, h *Handler) string {
	t.Helper()
	rows, err := h.store.List("files")
	if err != nil || len(rows) != 1 {
		t.Fatal("unexpected resource list", err)
	}
	return rows[0].ID
}
