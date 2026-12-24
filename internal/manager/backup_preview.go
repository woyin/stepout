package manager

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// RestorePreview 是恢复预检返回的裸 JSON 摘要，只包含计数与指纹，不含任何资源内容或凭据。
type RestorePreview struct {
	Subscriptions int    `json:"subscriptions"`
	Files         int    `json:"files"`
	Added         int    `json:"added"`
	Changed       int    `json:"changed"`
	Removed       int    `json:"removed"`
	Unchanged     int    `json:"unchanged"`
	Fingerprint   string `json:"fingerprint"`
}

// backupManifest 是备份清单允许读取的字段；旧格式快照可能缺少 fingerprint 字段。
type backupManifest struct {
	Format      int       `json:"format"`
	CreatedAt   time.Time `json:"createdAt"`
	Fingerprint string    `json:"fingerprint"`
}

// backupRecordVisitor 在单条资源通过完整恢复校验后接收记录与其序列化字节。
type backupRecordVisitor func(record Record, data []byte) error

// backupParseState 保存流式解析备份时的去重、配额与指纹统计。
type backupParseState struct {
	seen                map[string]bool
	digests             map[string]string
	visit               backupRecordVisitor
	maxBytes            int64
	used                int64
	count               int
	manifest            bool
	manifestFingerprint string
}

// parseBackup 按恢复路径的完整校验流式解析备份，返回实际内容指纹与资源数量。
func parseBackup(reader io.Reader, maxBytes int64, visit backupRecordVisitor) (string, int, error) {
	gz, err := gzip.NewReader(io.LimitReader(reader, backupLimit+1))
	if err != nil {
		return "", 0, fmt.Errorf("%w: invalid gzip backup", ErrInvalid)
	}
	defer gz.Close()
	decoded := &budgetReader{src: gz, left: maxBytes + (1 << 20)}
	tr := tar.NewReader(decoded)
	state := &backupParseState{seen: map[string]bool{}, digests: map[string]string{}, visit: visit, maxBytes: maxBytes}
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", 0, fmt.Errorf("%w: invalid backup archive", ErrInvalid)
		}
		if err = state.readEntry(header, tr); err != nil {
			return "", 0, err
		}
	}
	// 消费 gzip 尾部以在切换前拒绝截断流与校验和错误。
	if _, err = io.Copy(io.Discard, decoded); err != nil {
		return "", 0, ErrInvalid
	}
	if !state.manifest {
		return "", 0, ErrInvalid
	}
	fingerprint := state.fingerprint()
	if state.manifestFingerprint != "" && state.manifestFingerprint != fingerprint {
		return "", 0, ErrInvalid
	}
	return fingerprint, state.count, nil
}

// readEntry 校验单个 tar 条目类型与大小后分派给清单或资源解析。
func (st *backupParseState) readEntry(header *tar.Header, tr io.Reader) error {
	if header.Typeflag != tar.TypeReg || header.Size < 0 || header.Size > MaxDocumentBytes {
		return ErrInvalid
	}
	if header.Name == "manifest.json" {
		return st.readManifest(tr)
	}
	return st.readRecord(header, tr)
}

// readManifest 校验唯一清单条目的格式版本并记录可选的清单指纹。
func (st *backupParseState) readManifest(tr io.Reader) error {
	if st.manifest {
		return ErrInvalid
	}
	var m backupManifest
	if json.NewDecoder(io.LimitReader(tr, 4096)).Decode(&m) != nil || m.Format != 1 {
		return ErrInvalid
	}
	st.manifest = true
	st.manifestFingerprint = m.Fingerprint
	return nil
}

// readRecord 校验单个资源条目、更新配额统计并交给访问回调。
func (st *backupParseState) readRecord(header *tar.Header, tr io.Reader) error {
	id, err := st.claimID(header.Name)
	if err != nil {
		return err
	}
	r, err := decodeBackupRecord(tr)
	if err != nil {
		return err
	}
	if err = validateBackupRecord(id, r); err != nil {
		return err
	}
	r.UpdatedAt = time.Now().UTC()
	data, err := st.recordData(id, r)
	if err != nil {
		return err
	}
	if st.visit == nil {
		return nil
	}
	return st.visit(r, data)
}

// claimID 校验资源文件名、重复条目与资源总数上限。
func (st *backupParseState) claimID(name string) (string, error) {
	id := strings.TrimSuffix(name, ".json")
	if name != id+".json" || !resourceID.MatchString(id) || st.seen[id] {
		return "", ErrInvalid
	}
	st.seen[id] = true
	st.count++
	if st.count > MaxResources {
		return "", ErrLimit
	}
	return id, nil
}

// recordData 序列化记录并检查单文档与总字节配额，同时登记内容摘要。
func (st *backupParseState) recordData(id string, r Record) ([]byte, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxDocumentBytes {
		return nil, ErrLimit
	}
	st.used += int64(len(data))
	if st.used > st.maxBytes {
		return nil, ErrLimit
	}
	st.digests[id] = metadataFor(r).Digest
	return data, nil
}

// decodeBackupRecord 严格解码单个记录并拒绝未知字段与多余 JSON 文档。
func decodeBackupRecord(tr io.Reader) (Record, error) {
	var r Record
	decoder := json.NewDecoder(io.LimitReader(tr, MaxDocumentBytes+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&r); err != nil {
		return r, ErrInvalid
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return r, ErrInvalid
	}
	return r, nil
}

// validateBackupRecord 校验记录身份、资源规格与分享摘要格式。
func validateBackupRecord(id string, r Record) error {
	if r.ID != id || ValidateSpec(r.Kind, r.Spec) != nil {
		return ErrInvalid
	}
	if r.ShareDigest != "" && (len(r.ShareDigest) != 64 || strings.Trim(r.ShareDigest, "0123456789abcdef") != "") {
		return ErrInvalid
	}
	return nil
}

// fingerprint 按排序后的资源 ID 与内容摘要计算备份实际内容指纹。
func (st *backupParseState) fingerprint() string {
	ids := make([]string, 0, len(st.digests))
	for id := range st.digests {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var data strings.Builder
	for _, id := range ids {
		data.WriteString(id)
		data.WriteString(st.digests[id])
	}
	return digest(data.String())
}

// PreviewRestore 只读校验备份流并计算与当前资源的差异，不写入资源或快照。
func (s *Store) PreviewRestore(reader io.Reader) (RestorePreview, error) {
	current := s.currentDigests()
	preview := RestorePreview{}
	incoming := map[string]string{}
	fingerprint, _, err := parseBackup(reader, s.maxBytes, func(r Record, _ []byte) error {
		if r.Kind == "subscriptions" {
			preview.Subscriptions++
		} else {
			preview.Files++
		}
		incoming[r.ID] = metadataFor(r).Digest
		return nil
	})
	if err != nil {
		return RestorePreview{}, err
	}
	preview.Fingerprint = fingerprint
	preview.Added, preview.Changed, preview.Unchanged = diffIncoming(incoming, current)
	preview.Removed = countRemoved(current, incoming)
	return preview, nil
}

// currentDigests 复制当前资源索引中的内容摘要，避免预检长时间持锁。
func (s *Store) currentDigests() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]string, len(s.index))
	for id, meta := range s.index {
		out[id] = meta.Digest
	}
	return out
}

// diffIncoming 统计备份相对当前资源的新增、变更与未变更数量。
func diffIncoming(incoming, current map[string]string) (added, changed, unchanged int) {
	for id, digest := range incoming {
		existing, ok := current[id]
		switch {
		case !ok:
			added++
		case existing != digest:
			changed++
		default:
			unchanged++
		}
	}
	return added, changed, unchanged
}

// countRemoved 统计当前资源中会被备份恢复移除的数量。
func countRemoved(current, incoming map[string]string) int {
	removed := 0
	for id := range current {
		if _, ok := incoming[id]; !ok {
			removed++
		}
	}
	return removed
}

// previewRestore 处理只读恢复预检请求，复用恢复校验且不改动任何持久资源和快照。
func (h *Handler) previewRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		h.method(w)
		return
	}
	if r.Header.Get("Content-Type") != "application/gzip" {
		h.error(w, http.StatusUnsupportedMediaType, "Content-Type must be application/gzip")
		return
	}
	gated, release, ok := h.acquire(w, r)
	if !ok {
		return
	}
	defer release()
	r = gated
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(h.cfg.Timeout))
	defer controller.SetReadDeadline(time.Time{})
	r.Body = http.MaxBytesReader(w, r.Body, backupLimit)
	preview, err := h.store.PreviewRestore(r.Body)
	if err != nil {
		h.storeError(w, err)
		return
	}
	h.json(w, http.StatusOK, preview)
}
