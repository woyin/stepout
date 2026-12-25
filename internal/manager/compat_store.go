package manager

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Replacing an original API collection is one transaction, including removals.
// Reused names keep native IDs and share permissions. Other resource kinds are
// copied unchanged; readers see the entire old or entire new generation.
func (s *Store) subStoreReplace(kind string, docs []subStoreDocument) error {
	_, err := s.subStoreReplaceTracked(kind, docs)
	return err
}

// subStoreReplaceTracked 原子批量替换资源并返回被移除的同类型资源 ID。
func (s *Store) subStoreReplaceTracked(kind string, docs []subStoreDocument) ([]string, error) {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(docs) > MaxResources {
		return nil, ErrLimit
	}
	oldIDs := s.kindIDSetLocked(kind)
	records, err := s.stageReplaceRecordsLocked(kind, docs)
	if err != nil {
		return nil, err
	}
	index, err := s.stageReplaceFilesLocked(records)
	if err != nil {
		return nil, err
	}
	stage, err := s.newReplaceStage()
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(stage)
		}
	}()
	if err = s.writeReplaceStage(stage, records, index); err != nil {
		return nil, err
	}
	if err = s.publishReplaceLocked(stage, index, records, &committed); err != nil {
		return nil, err
	}
	newIDs := recordKindIDSet(records, kind)
	return subtractIDSet(oldIDs, newIDs), nil
}

// kindIDSetLocked 返回当前索引中指定类型资源的 ID 集合。
func (s *Store) kindIDSetLocked(kind string) map[string]bool {
	out := map[string]bool{}
	for id, m := range s.index {
		if m.Summary.Kind == kind {
			out[id] = true
		}
	}
	return out
}

// recordKindIDSet 返回待写入记录中指定类型资源的 ID 集合。
func recordKindIDSet(records []Record, kind string) map[string]bool {
	out := map[string]bool{}
	for _, r := range records {
		if r.Kind == kind {
			out[r.ID] = true
		}
	}
	return out
}

// subtractIDSet 返回存在于旧集合但不在新集合中的有序 ID 列表。
func subtractIDSet(oldSet, newSet map[string]bool) []string {
	var removed []string
	for id := range oldSet {
		if !newSet[id] {
			removed = append(removed, id)
		}
	}
	sort.Strings(removed)
	return removed
}

// stageReplaceRecordsLocked 在持锁状态下构造待替换记录并保留聚合其他资源类型。
func (s *Store) stageReplaceRecordsLocked(kind string, docs []subStoreDocument) ([]Record, error) {
	records := make([]Record, 0, len(s.index)+len(docs))
	names := map[string]bool{}
	ids := map[string]bool{}
	for i, doc := range docs {
		r, err := s.stageReplaceDocumentLocked(kind, doc, i, names, ids)
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	for id, m := range s.index {
		if m.Summary.Kind == kind {
			continue
		}
		r, err := s.get(id)
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	if len(records) > MaxResources {
		return nil, ErrLimit
	}
	return records, nil
}

// stageReplaceDocumentLocked 校验单条替换文档并生成保留旧 ID 的新记录。
func (s *Store) stageReplaceDocumentLocked(kind string, doc subStoreDocument, index int, names, ids map[string]bool) (Record, error) {
	if doc == nil {
		return Record{}, ErrInvalid
	}
	name, err := subStoreString(doc, "name")
	if err != nil {
		return Record{}, err
	}
	if names[name] {
		return Record{}, errSubStoreDuplicate
	}
	names[name] = true
	old, err := s.subStoreLookupLocked(kind, name)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Record{}, err
	}
	r, err := recordFromDocument(kind, doc, old)
	if err != nil {
		return Record{}, err
	}
	if r.ID == "" {
		token, err := randomToken()
		if err != nil {
			return Record{}, err
		}
		r.ID = token[:32]
	}
	if ids[r.ID] {
		return Record{}, errSubStoreDuplicate
	}
	ids[r.ID] = true
	r.SubStorePosition = int64(index + 1)
	return r, nil
}

// stageReplaceFilesLocked 计算批量替换索引，不产生磁盘副作用。
func (s *Store) stageReplaceFilesLocked(records []Record) (map[string]resourceMeta, error) {
	index := map[string]resourceMeta{}
	for _, r := range records {
		index[r.ID] = metadataFor(r)
	}
	return index, nil
}

// newReplaceStage 创建批量替换的暂存目录。
func (s *Store) newReplaceStage() (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	stage := filepath.Join(s.root, "records-"+token)
	if err = os.Mkdir(stage, 0700); err != nil {
		return "", err
	}
	return stage, nil
}

// writeReplaceStage 将完整记录写入暂存目录并校验单文档与总量上限。
func (s *Store) writeReplaceStage(stage string, records []Record, index map[string]resourceMeta) error {
	var used int64
	for _, r := range records {
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		used += int64(len(b))
		if len(b) > MaxDocumentBytes || used > s.maxBytes {
			return ErrLimit
		}
		if err = os.WriteFile(filepath.Join(stage, r.ID+".json"), b, 0600); err != nil {
			return err
		}
	}
	return nil
}

// replaceHistoryEntry 记录一次批量替换中单个资源的新旧版本号。
type replaceHistoryEntry struct {
	id       string
	current  string
	replaced string
}

// replaceHistory 汇总批量替换暂存的版本文件，提交失败时可整体回滚。
type replaceHistory struct {
	entries []replaceHistoryEntry
	staged  []stagedVersion
}

// publishReplaceLocked 暂存历史版本后执行安全备份与原子提交，失败时回滚历史文件。
func (s *Store) publishReplaceLocked(stage string, index map[string]resourceMeta, records []Record, committed *bool) error {
	history, err := s.stageReplaceHistoryLocked(records)
	if err != nil {
		return err
	}
	if _, err = s.snapshotLocked(); err != nil {
		s.removeStagedVersionsLocked(history.staged)
		return errors.New("cannot create safety backup; replacement cancelled")
	}
	if err = s.commitGenerationLocked(stage, index); err != nil {
		s.removeStagedVersionsLocked(history.staged)
		return err
	}
	*committed = true
	s.finishReplaceHistoryLocked(history)
	s.pruneOrphanHistoryLocked()
	return nil
}

// stageReplaceHistoryLocked 为批量替换中的新增和配置变化资源暂存版本历史。
func (s *Store) stageReplaceHistoryLocked(records []Record) (*replaceHistory, error) {
	history := &replaceHistory{}
	for _, r := range records {
		if err := s.stageReplaceRecordHistoryLocked(r, history); err != nil {
			s.removeStagedVersionsLocked(history.staged)
			return nil, err
		}
	}
	return history, nil
}

// stageReplaceRecordHistoryLocked 按配置差异为单条记录补写旧快照并写入新快照。
func (s *Store) stageReplaceRecordHistoryLocked(r Record, history *replaceHistory) error {
	old, err := s.get(r.ID)
	if errors.Is(err, ErrNotFound) {
		version, writeErr := s.stageRecordVersionLocked(r, time.Now().UTC())
		if writeErr != nil {
			return writeErr
		}
		history.staged = append(history.staged, stagedVersion{r.ID, version})
		history.entries = append(history.entries, replaceHistoryEntry{id: r.ID, current: version})
		return nil
	}
	if err != nil {
		return err
	}
	if configDigest(old) == configDigest(r) {
		return nil
	}
	now := time.Now().UTC()
	replaced, created, err := s.ensureBaselineVersionLocked(old, now)
	if err != nil {
		return err
	}
	if created != "" {
		history.staged = append(history.staged, stagedVersion{r.ID, created})
	}
	version, err := s.stageRecordVersionLocked(r, now)
	if err != nil {
		return err
	}
	history.staged = append(history.staged, stagedVersion{r.ID, version})
	history.entries = append(history.entries, replaceHistoryEntry{id: r.ID, current: version, replaced: replaced})
	return nil
}

// finishReplaceHistoryLocked 在批量替换成功后按原数量约定清理历史并保护新旧快照。
func (s *Store) finishReplaceHistoryLocked(history *replaceHistory) {
	if len(history.entries) == 0 {
		return
	}
	protected := map[string]map[string]bool{}
	for _, entry := range history.entries {
		versions := map[string]bool{entry.current: true}
		if entry.replaced != "" {
			versions[entry.replaced] = true
		}
		protected[entry.id] = versions
	}
	s.pruneVersionsProtectedLocked(protected)
}
