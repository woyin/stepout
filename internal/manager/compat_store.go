package manager

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Replacing an original API collection is one transaction, including removals.
// Reused names keep native IDs and share permissions. Other resource kinds are
// copied unchanged; readers see the entire old or entire new generation.
func (s *Store) subStoreReplace(kind string, docs []subStoreDocument) error {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(docs) > MaxResources {
		return ErrLimit
	}
	records := make([]Record, 0, len(s.index)+len(docs))
	names := map[string]bool{}
	ids := map[string]bool{}
	for i, doc := range docs {
		if doc == nil {
			return ErrInvalid
		}
		name, err := subStoreString(doc, "name")
		if err != nil {
			return err
		}
		if names[name] {
			return errSubStoreDuplicate
		}
		names[name] = true
		old, err := s.subStoreLookupLocked(kind, name)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		r, err := recordFromDocument(kind, doc, old)
		if err != nil {
			return err
		}
		if r.ID == "" {
			token, err := randomToken()
			if err != nil {
				return err
			}
			r.ID = token[:32]
		}
		if ids[r.ID] {
			return errSubStoreDuplicate
		}
		ids[r.ID] = true
		r.SubStorePosition = int64(i + 1)
		records = append(records, r)
	}
	for id, m := range s.index {
		if m.Summary.Kind != kind {
			r, err := s.get(id)
			if err != nil {
				return err
			}
			records = append(records, r)
		}
	}
	if len(records) > MaxResources {
		return ErrLimit
	}
	token, err := randomToken()
	if err != nil {
		return err
	}
	stage := filepath.Join(s.root, "records-"+token)
	if err = os.Mkdir(stage, 0700); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(stage)
		}
	}()
	var used int64
	index := map[string]resourceMeta{}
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
		index[r.ID] = metadataFor(r)
	}
	if err = s.publishReplaceLocked(stage, index, records, &committed); err != nil {
		return err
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
