package manager

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	mathrand "math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func newVersionStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := NewStore(dir, 32<<20)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestVersionHistoryNativeCompatAndSanitized(t *testing.T) {
	s := newVersionStore(t, t.TempDir())
	rec, err := s.SaveVersion("files", "", Spec{Name: "doc", Source: "local", Content: "v1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Share("files", rec.ID, false); err != nil {
		t.Fatal(err)
	}
	versions, err := s.Versions("files", rec.ID)
	if err != nil || len(versions) != 1 {
		t.Fatalf("share must not create version: %v %d", err, len(versions))
	}
	current, _ := s.Get("files", rec.ID)
	next, err := s.SaveVersion("files", rec.ID, Spec{Name: "doc", Source: "local", Content: "v2"}, revision(current))
	if err != nil {
		t.Fatal(err)
	}
	versions, err = s.Versions("files", rec.ID)
	if err != nil || len(versions) != 2 || !versions[0].Current {
		t.Fatalf("native versions: %v %+v", err, versions)
	}
	raw, _ := json.Marshal(versions)
	if strings.Contains(string(raw), "v2") || strings.Contains(string(raw), "shareDigest") {
		t.Fatalf("metadata leaked config or secret: %s", raw)
	}
	for _, meta := range versions {
		path := filepath.Join(s.versionDir(rec.ID), meta.Version+".json.gz")
		data, err := os.ReadFile(path)
		if err != nil || len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
			t.Fatalf("not gzip: %v %v", err, data)
		}
		info, _ := os.Stat(path)
		if info.Mode().Perm() != 0600 {
			t.Fatalf("version mode %v", info.Mode().Perm())
		}
		dirInfo, _ := os.Stat(s.versionDir(rec.ID))
		if dirInfo.Mode().Perm() != 0700 {
			t.Fatalf("version dir mode %v", dirInfo.Mode().Perm())
		}
		entry, err := s.readVersionEntryLocked(rec.ID, meta.Version)
		if err != nil || entry.Record.ShareDigest != "" {
			t.Fatalf("history kept share secret: %v %+v", err, entry.Record)
		}
	}
	if next.ID != rec.ID {
		t.Fatal("identity changed")
	}

	doc := subStoreDocument{}
	setSubStore(doc, "name", "c1")
	setSubStore(doc, "source", "local")
	setSubStore(doc, "content", "body1")
	compat, err := s.subStoreSave("subscriptions", "", doc, true, "")
	if err != nil {
		t.Fatal(err)
	}
	patch := subStoreDocument{}
	setSubStore(patch, "content", "body2")
	compat2, err := s.subStoreSave("subscriptions", "c1", patch, false, revision(compat))
	if err != nil {
		t.Fatal(err)
	}
	versions, err = s.Versions("subscriptions", compat2.ID)
	if err != nil || len(versions) != 2 || !versions[0].Current {
		t.Fatalf("compat versions: %v %+v", err, versions)
	}
}

func TestVersionHistoryRestartRestoreDelete(t *testing.T) {
	dir := t.TempDir()
	s := newVersionStore(t, dir)
	rec, err := s.SaveVersion("files", "", Spec{Name: "doc", Source: "local", Content: "v1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Share("files", rec.ID, false); err != nil {
		t.Fatal(err)
	}
	current, _ := s.Get("files", rec.ID)
	latest, err := s.SaveVersion("files", rec.ID, Spec{Name: "doc", Source: "local", Content: "v2"}, revision(current))
	if err != nil {
		t.Fatal(err)
	}
	versions, _ := s.Versions("files", rec.ID)
	oldVersion := versions[len(versions)-1].Version

	s2 := newVersionStore(t, dir)
	restarted, err := s2.Versions("files", rec.ID)
	if err != nil || len(restarted) != 2 {
		t.Fatalf("restart lost history: %v %d", err, len(restarted))
	}
	restored, err := s2.RestoreVersion("files", rec.ID, oldVersion, revision(latest))
	if err != nil {
		t.Fatal(err)
	}
	if restored.Spec.Content != "v1" || restored.ShareDigest != latest.ShareDigest {
		t.Fatalf("restore mismatch: %+v", restored)
	}
	if _, err = s2.RestoreVersion("files", rec.ID, oldVersion, revision(latest)); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale restore must conflict: %v", err)
	}
	versions, _ = s2.Versions("files", rec.ID)
	if len(versions) != 3 {
		t.Fatalf("restore must create new version: %d", len(versions))
	}
	current, _ = s2.Get("files", rec.ID)
	if current.Spec.Content != "v1" {
		t.Fatal("conflict changed current resource")
	}
	if err = s2.Delete("files", rec.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s2.RestoreVersion("files", rec.ID, oldVersion, revision(current)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete must block restore: %v", err)
	}
	if _, err = s2.Get("files", rec.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted resource resurrected: %v", err)
	}
	if _, err = os.Stat(s2.versionDir(rec.ID)); !os.IsNotExist(err) {
		t.Fatalf("history not removed on delete: %v", err)
	}
}

func TestVersionHistoryConcurrentConflict(t *testing.T) {
	s := newVersionStore(t, t.TempDir())
	rec, err := s.SaveVersion("files", "", Spec{Name: "doc", Source: "local", Content: "v1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	current, _ := s.Get("files", rec.ID)
	latest, err := s.SaveVersion("files", rec.ID, Spec{Name: "doc", Source: "local", Content: "v2"}, revision(current))
	if err != nil {
		t.Fatal(err)
	}
	versions, _ := s.Versions("files", rec.ID)
	oldVersion := versions[len(versions)-1].Version
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := s.RestoreVersion("files", rec.ID, oldVersion, revision(latest))
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	ok, conflict := 0, 0
	for err := range errs {
		if err == nil {
			ok++
		} else if errors.Is(err, ErrConflict) {
			conflict++
		} else {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 || conflict != 1 {
		t.Fatalf("restore race ok=%d conflict=%d", ok, conflict)
	}
	current, _ = s.Get("files", rec.ID)
	versions, _ = s.Versions("files", rec.ID)
	if current.Spec.Content != "v1" || len(versions) != 3 {
		t.Fatalf("race result current=%q versions=%d", current.Spec.Content, len(versions))
	}
}

func TestVersionHistoryRollbackLimitsAndIsolation(t *testing.T) {
	s := newVersionStore(t, t.TempDir())
	rec, err := s.SaveVersion("files", "", Spec{Name: "doc", Source: "local", Content: "v1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	current, _ := s.Get("files", rec.ID)
	if _, err = s.SaveVersion("files", rec.ID, Spec{Name: "doc", Source: "local", Content: "v2"}, revision(current)); err != nil {
		t.Fatal(err)
	}
	versions, _ := s.Versions("files", rec.ID)
	oldVersion := versions[len(versions)-1].Version
	badPath := filepath.Join(s.versionDir(rec.ID), oldVersion+".json.gz")
	if err = os.WriteFile(badPath, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Get("files", rec.ID)
	if _, err = s.RestoreVersion("files", rec.ID, oldVersion, revision(before)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("corrupt restore must fail: %v", err)
	}
	after, _ := s.Get("files", rec.ID)
	if revision(after) != revision(before) || after.Spec.Content != "v2" {
		t.Fatal("failed restore changed current resource")
	}

	for i := range MaxVersionsPerResource + 5 {
		cur, _ := s.Get("files", rec.ID)
		spec := Spec{Name: "doc", Source: "local", Content: fmt.Sprintf("body-%d", i)}
		if _, err = s.SaveVersion("files", rec.ID, spec, revision(cur)); err != nil {
			t.Fatal(err)
		}
	}
	versions, _ = s.Versions("files", rec.ID)
	if len(versions) > MaxVersionsPerResource {
		t.Fatalf("version count not bounded: %d", len(versions))
	}
	files := s.scanResourceVersionsLocked(rec.ID)
	var total int64
	for _, f := range files {
		total += f.size
		if f.size > MaxVersionItemBytes {
			t.Fatalf("item too large: %d", f.size)
		}
	}
	if total > MaxVersionTotalBytes {
		t.Fatalf("total too large: %d", total)
	}
	lw := &versionLimitWriter{dst: io.Discard, left: 3}
	if _, err = lw.Write([]byte("abcd")); !errors.Is(err, ErrLimit) {
		t.Fatalf("item limit not enforced: %v", err)
	}

	root := t.TempDir()
	s1 := newVersionStore(t, filepath.Join(root, "main"))
	s2 := newVersionStore(t, filepath.Join(root, "substore"))
	rec1, err := s1.SaveVersion("files", "", Spec{Name: "doc", Source: "local", Content: "x"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s2.Versions("files", rec1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("space isolation broken: %v", err)
	}
}

func TestVersionHistoryLegacyBackfillOnFirstUpdate(t *testing.T) {
	dir := t.TempDir()
	s := newVersionStore(t, dir)
	rec, err := s.SaveVersion("files", "", Spec{Name: "legacy", Source: "local", Content: "old"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.RemoveAll(s.versionDir(rec.ID)); err != nil {
		t.Fatal(err)
	}
	s2 := newVersionStore(t, dir)
	cur, err := s2.Get("files", rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := s2.SaveVersion("files", rec.ID, Spec{Name: "legacy", Source: "local", Content: "new"}, revision(cur))
	if err != nil {
		t.Fatal(err)
	}
	versions, err := s2.Versions("files", rec.ID)
	if err != nil || len(versions) != 2 || !versions[0].Current {
		t.Fatalf("legacy update versions: %v %+v", err, versions)
	}
	restored, err := s2.RestoreVersion("files", rec.ID, versions[1].Version, revision(updated))
	if err != nil || restored.Spec.Content != "old" {
		t.Fatalf("legacy rollback failed: %v %+v", err, restored)
	}
}

func TestVersionHistoryPruneKeepsReplacedAndCurrent(t *testing.T) {
	s := newVersionStore(t, t.TempDir())
	rec, err := s.SaveVersion("files", "", Spec{Name: "doc", Source: "local", Content: "v0"}, "")
	if err != nil {
		t.Fatal(err)
	}
	prevContent := "v0"
	for i := 1; i <= MaxVersionsPerResource+3; i++ {
		cur, err := s.Get("files", rec.ID)
		if err != nil {
			t.Fatal(err)
		}
		prevContent = fmt.Sprintf("body-%d", i)
		if _, err = s.SaveVersion("files", rec.ID, Spec{Name: "doc", Source: "local", Content: prevContent}, revision(cur)); err != nil {
			t.Fatal(err)
		}
	}
	versions, err := s.Versions("files", rec.ID)
	if err != nil || len(versions) != MaxVersionsPerResource || !versions[0].Current {
		t.Fatalf("pre-prune versions: %v %d", err, len(versions))
	}
	prevVersion := versions[0].Version
	cur, _ := s.Get("files", rec.ID)
	next, err := s.SaveVersion("files", rec.ID, Spec{Name: "doc", Source: "local", Content: "final"}, revision(cur))
	if err != nil {
		t.Fatal(err)
	}
	versions, err = s.Versions("files", rec.ID)
	if err != nil || len(versions) != MaxVersionsPerResource || !versions[0].Current {
		t.Fatalf("post-prune versions: %v %d", err, len(versions))
	}
	found := false
	for _, meta := range versions {
		if meta.Version == prevVersion {
			found = true
		}
	}
	if !found {
		t.Fatalf("replaced version %s pruned", prevVersion)
	}
	restored, err := s.RestoreVersion("files", rec.ID, prevVersion, revision(next))
	if err != nil || restored.Spec.Content != prevContent {
		t.Fatalf("replaced rollback failed: %v %+v", err, restored)
	}
}

func TestVersionHistoryMaxLegalRecordWithWrapper(t *testing.T) {
	s := newVersionStore(t, t.TempDir())
	rec, err := s.SaveVersion("files", "", Spec{Name: "max", Source: "local", Content: "seed"}, "")
	if err != nil {
		t.Fatal(err)
	}
	cur, err := s.Get("files", rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	probe := cur
	probe.Spec.Content = ""
	raw, err := json.Marshal(probe)
	if err != nil {
		t.Fatal(err)
	}
	contentLen := int(MaxDocumentBytes) - len(raw) - 64
	if contentLen <= 0 {
		t.Fatalf("invalid probe size %d", len(raw))
	}
	spec := cur.Spec
	spec.Content = strings.Repeat("a", contentLen)
	next, err := s.SaveVersion("files", rec.ID, spec, revision(cur))
	if err != nil {
		t.Fatalf("max legal resource rejected: %v", err)
	}
	encoded, err := json.Marshal(next)
	if err != nil || len(encoded) > MaxDocumentBytes {
		t.Fatalf("resource size invalid: %v %d", err, len(encoded))
	}
	versions, err := s.Versions("files", rec.ID)
	if err != nil || len(versions) != 2 {
		t.Fatalf("max legal versions: %v %d", err, len(versions))
	}
}

func TestVersionHistoryIntegrityLimits(t *testing.T) {
	s := newVersionStore(t, t.TempDir())
	rec, err := s.SaveVersion("files", "", Spec{Name: "doc", Source: "local", Content: "v1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	versions, err := s.Versions("files", rec.ID)
	if err != nil || len(versions) != 1 {
		t.Fatalf("versions: %v %d", err, len(versions))
	}
	ver := versions[0].Version
	path := filepath.Join(s.versionDir(rec.ID), ver+".json.gz")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write([]byte("junk")); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err = s.readVersionEntryLocked(rec.ID, ver); !errors.Is(err, ErrInvalid) {
		t.Fatalf("trailing garbage accepted: %v", err)
	}
	if err = os.WriteFile(path, bytes.Repeat([]byte{0}, int(MaxVersionItemBytes)+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.readVersionEntryLocked(rec.ID, ver); !errors.Is(err, ErrLimit) {
		t.Fatalf("oversized compressed version accepted: %v", err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err = gz.Write(bytes.Repeat([]byte(" "), int(maxVersionDocumentBytes)+1)); err != nil {
		t.Fatal(err)
	}
	if err = gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.readVersionEntryLocked(rec.ID, ver); !errors.Is(err, ErrLimit) {
		t.Fatalf("oversized decompressed version accepted: %v", err)
	}
}

func TestVersionHistoryWriteFailureConsistency(t *testing.T) {
	s := newVersionStore(t, t.TempDir())
	rec, err := s.SaveVersion("files", "", Spec{Name: "doc", Source: "local", Content: "old"}, "")
	if err != nil {
		t.Fatal(err)
	}
	cur, _ := s.Get("files", rec.ID)
	gen := mathrand.New(mathrand.NewSource(1))
	noise := make([]byte, 3<<20)
	for i := range noise {
		noise[i] = byte(32 + gen.Intn(95))
	}
	_, err = s.SaveVersion("files", rec.ID, Spec{Name: "doc", Source: "local", Content: string(noise)}, revision(cur))
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("incompressible version must hit item limit: %v", err)
	}
	after, err := s.Get("files", rec.ID)
	if err != nil || after.Spec.Content != "old" || revision(after) != revision(cur) {
		t.Fatalf("failed version write changed resource: %v", err)
	}
	versions, err := s.Versions("files", rec.ID)
	if err != nil || len(versions) != 1 {
		t.Fatalf("failed version write leaked history: %v %d", err, len(versions))
	}
}

func TestVersionHistoryCompatReplaceAndDeleteBoundary(t *testing.T) {
	s := newVersionStore(t, t.TempDir())
	doc := subStoreDocument{}
	setSubStore(doc, "name", "c1")
	setSubStore(doc, "source", "local")
	setSubStore(doc, "content", "old")
	c1, err := s.subStoreSave("subscriptions", "", doc, true, "")
	if err != nil {
		t.Fatal(err)
	}
	doc2 := subStoreDocument{}
	setSubStore(doc2, "name", "c2")
	setSubStore(doc2, "source", "local")
	setSubStore(doc2, "content", "gone")
	c2, err := s.subStoreSave("subscriptions", "", doc2, true, "")
	if err != nil {
		t.Fatal(err)
	}
	replacement := subStoreDocument{}
	setSubStore(replacement, "name", "c1")
	setSubStore(replacement, "source", "local")
	setSubStore(replacement, "content", "new")
	if err = s.subStoreReplace("subscriptions", []subStoreDocument{replacement}); err != nil {
		t.Fatal(err)
	}
	versions, err := s.Versions("subscriptions", c1.ID)
	if err != nil || len(versions) != 2 || !versions[0].Current {
		t.Fatalf("compat replace versions: %v %+v", err, versions)
	}
	if _, err = s.RestoreVersion("subscriptions", c1.ID, versions[1].Version, revision(mustGetRecord(t, s, "subscriptions", c1.ID))); err != nil {
		t.Fatalf("compat replace rollback failed: %v", err)
	}
	if _, err = os.Stat(s.versionDir(c2.ID)); !os.IsNotExist(err) {
		t.Fatalf("removed compat history remains: %v", err)
	}
}

func mustGetRecord(t *testing.T, s *Store, kind, id string) Record {
	t.Helper()
	r, err := s.Get(kind, id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestVersionsWithRevisionAtomic(t *testing.T) {
	s := newVersionStore(t, t.TempDir())
	rec, err := s.SaveVersion("files", "", Spec{Name: "doc", Source: "local", Content: "v1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	cur, _ := s.Get("files", rec.ID)
	if _, err = s.SaveVersion("files", rec.ID, Spec{Name: "doc", Source: "local", Content: "v2"}, revision(cur)); err != nil {
		t.Fatal(err)
	}
	metas, rev, err := s.VersionsWithRevision("files", rec.ID)
	if err != nil || len(metas) != 2 || !metas[0].Current {
		t.Fatalf("versions with revision: %v %+v", err, metas)
	}
	current, _ := s.Get("files", rec.ID)
	if rev != revision(current) {
		t.Fatalf("revision mismatch: %s != %s", rev, revision(current))
	}
}
