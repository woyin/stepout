package groups

import (
	"os"
	"path/filepath"
	"testing"
)

// identityCreateGroup 创建带名称的组合并返回稳定身份。
func identityCreateGroup(t *testing.T, s *Store, name string) string {
	t.Helper()
	if err := s.Create(Group{Name: name}); err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	id, ok := s.Identity(name)
	if !ok || id == "" {
		t.Fatalf("missing identity for %s", name)
	}
	return id
}

// identityAssertGroup 校验按稳定身份取回的组合名称。
func identityAssertGroup(t *testing.T, s *Store, id, name string) {
	t.Helper()
	g, ok := s.GetByIdentity(id)
	if !ok || g.Name != name {
		t.Fatalf("identity %s -> %q ok=%v, want %q", id, g.Name, ok, name)
	}
}

// TestIdentityStableAcrossRestartRenameAndDelete 覆盖重启、改名、删除重建的身份隔离。
func TestIdentityStableAcrossRestartRenameAndDelete(t *testing.T) {
	s, dir := openTestStore(t)
	id := identityCreateGroup(t, s, "alpha")
	identityAssertGroup(t, s, id, "alpha")
	if err := s.Patch("alpha", []byte(`{"name":"renamed"}`)); err != nil {
		t.Fatalf("rename: %v", err)
	}
	identityAssertGroup(t, s, id, "renamed")
	if got, ok := s.Identity("renamed"); !ok || got != id {
		t.Fatalf("rename changed identity: %q %v", got, ok)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	identityAssertGroup(t, reopened, id, "renamed")
	if err := reopened.Delete("renamed"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok := reopened.GetByIdentity(id); ok {
		t.Fatal("deleted group still resolves by old identity")
	}
	newID := identityCreateGroup(t, reopened, "renamed")
	if newID == id {
		t.Fatal("recreated group reused old identity")
	}
	if _, ok := reopened.GetByIdentity(id); ok {
		t.Fatal("old identity resolved after recreate")
	}
}

// TestIdentityReplacePreservesExistingAndRotatesRemoved 覆盖批量替换保留保留项身份并清理移除项。
func TestIdentityReplacePreservesExistingAndRotatesRemoved(t *testing.T) {
	s, dir := openTestStore(t)
	keep := identityCreateGroup(t, s, "keep")
	gone := identityCreateGroup(t, s, "gone")
	removed, added, err := s.ReplaceTracked([]Group{{Name: "keep"}, {Name: "fresh"}})
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if len(removed) != 1 || removed[0] != gone || len(added) != 1 || added[0] == "" || added[0] == keep {
		t.Fatalf("tracked changes removed=%v added=%v", removed, added)
	}
	if got, ok := s.Identity("keep"); !ok || got != keep {
		t.Fatalf("replace changed kept identity: %q %v", got, ok)
	}
	if _, ok := s.GetByIdentity(gone); ok {
		t.Fatal("removed identity still present")
	}
	identityAssertGroup(t, s, added[0], "fresh")
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got, _ := reopened.Identity("keep"); got != keep {
		t.Fatalf("reopen kept identity = %q, want %q", got, keep)
	}
}

// TestIdentityDeleteWithIdentityAndLegacyMigration 覆盖带身份删除与旧文件迁移持久化。
func TestIdentityDeleteWithIdentityAndLegacyMigration(t *testing.T) {
	s, _ := openTestStore(t)
	id := identityCreateGroup(t, s, "combo")
	removed, err := s.DeleteWithIdentity("combo")
	if err != nil || removed != id {
		t.Fatalf("DeleteWithIdentity = %q %v", removed, err)
	}
	legacyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(legacyDir, "groups.json"), []byte(`[{"name":"legacy"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy, err := Open(legacyDir)
	if err != nil {
		t.Fatalf("open legacy: %v", err)
	}
	if _, ok := legacy.Identity("legacy"); ok {
		t.Fatal("legacy group should not persist identity before first use")
	}
	legacyID, ok, err := legacy.EnsureIdentity("legacy")
	if err != nil || !ok || legacyID == "" {
		t.Fatalf("ensure legacy identity = %q %v %v", legacyID, ok, err)
	}
	reopened, err := Open(legacyDir)
	if err != nil {
		t.Fatalf("reopen legacy: %v", err)
	}
	if got, _ := reopened.Identity("legacy"); got != legacyID {
		t.Fatalf("legacy identity not persisted: %q != %q", got, legacyID)
	}
}
