package grants

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s, dir
}

func storePath(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".grants-") {
			continue
		}
		return filepath.Join(dir, e.Name())
	}
	t.Fatal("no persisted file found")
	return ""
}

func TestIssueGeneratedTokenAndDiskDigest(t *testing.T) {
	s, dir := newStore(t)
	g, err := s.Issue(Grant{Kind: "api", Name: "alice", Count: 2, Expires: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if g.Token == "" {
		t.Fatal("generated token is empty")
	}
	if g.Kind != "api" || g.Name != "alice" || g.Count != 2 || g.Used != 0 {
		t.Fatalf("unexpected grant: %+v", g)
	}
	raw, err := os.ReadFile(storePath(t, dir))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(raw), g.Token) {
		t.Fatal("plaintext token leaked to disk")
	}
	sum := sha256.Sum256([]byte(g.Token))
	if !strings.Contains(string(raw), hex.EncodeToString(sum[:])) {
		t.Fatal("token digest missing from disk")
	}
	if !strings.Contains(string(raw), "\"kind\"") || !strings.Contains(string(raw), "\"digest\"") {
		t.Fatalf("expected lowercase json keys, got %s", raw)
	}
	info, err := os.Stat(storePath(t, dir))
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("store file too permissive: %v", info.Mode().Perm())
	}
}

func TestIssueImportsLegacyPlaintext(t *testing.T) {
	s, dir := newStore(t)
	const legacy = "legacy-plain-token-123"
	g, err := s.Issue(Grant{Kind: "v2ray", Name: "bob", Token: legacy, Count: 1})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if g.Token != legacy {
		t.Fatalf("imported token changed: %q", g.Token)
	}
	raw, err := os.ReadFile(storePath(t, dir))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(raw), legacy) {
		t.Fatal("legacy plaintext token leaked to disk")
	}
	if !s.Consume("v2ray", "bob", legacy) {
		t.Fatal("imported token should consume")
	}
	if s.Consume("v2ray", "bob", legacy) {
		t.Fatal("imported token should be exhausted")
	}
}

func TestIssueValidationAndDuplicates(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.Issue(Grant{Kind: "k", Name: "n", Token: "dup", Count: 1}); err != nil {
		t.Fatalf("first Issue: %v", err)
	}
	if _, err := s.Issue(Grant{Kind: "k", Name: "n", Token: "dup", Count: 1}); err == nil {
		t.Fatal("duplicate token should fail")
	}
	if _, err := s.Issue(Grant{Kind: "k", Name: "n", Count: -1}); err == nil {
		t.Fatal("negative count should fail")
	}
	if _, err := s.Issue(Grant{Kind: "k", Name: "n", Expires: -1}); err == nil {
		t.Fatal("negative expiry should fail")
	}
}

func TestConsumeMatchingAndUnlimited(t *testing.T) {
	s, _ := newStore(t)
	g, err := s.Issue(Grant{Kind: "k", Name: "n", Count: 0})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if !s.Consume("k", "n", g.Token) {
		t.Fatal("first unlimited consume failed")
	}
	if !s.Consume("k", "n", g.Token) {
		t.Fatal("second unlimited consume failed")
	}
	if s.Consume("other", "n", g.Token) {
		t.Fatal("wrong kind should fail")
	}
	if s.Consume("k", "other", g.Token) {
		t.Fatal("wrong name should fail")
	}
	if s.Consume("k", "n", "wrong-token") {
		t.Fatal("wrong token should fail")
	}
	if s.Consume("k", "n", "") {
		t.Fatal("empty token should fail")
	}
	list := s.List()
	if len(list) != 1 || list[0].Used != 2 {
		t.Fatalf("unexpected list: %+v", list)
	}
}

func TestConsumeExpiry(t *testing.T) {
	s, _ := newStore(t)
	now := time.Now().Unix()
	gExpired, err := s.Issue(Grant{Kind: "k", Name: "expired", Count: 1, Expires: now - 10})
	if err != nil {
		t.Fatalf("Issue expired: %v", err)
	}
	if s.Consume("k", "expired", gExpired.Token) {
		t.Fatal("expired token should fail")
	}
	gLive, err := s.Issue(Grant{Kind: "k", Name: "live", Count: 1, Expires: now + 60})
	if err != nil {
		t.Fatalf("Issue live: %v", err)
	}
	if !s.Consume("k", "live", gLive.Token) {
		t.Fatal("live token should succeed")
	}
	// Expires 等于当前秒时视为过期，避免最后一秒歧义。
	gEdge, err := s.Issue(Grant{Kind: "k", Name: "edge", Count: 1, Expires: time.Now().Unix()})
	if err != nil {
		t.Fatalf("Issue edge: %v", err)
	}
	if gEdge.Expires >= time.Now().Unix()+1 {
		t.Skip("clock advanced unexpectedly")
	}
	if gEdge.Expires == time.Now().Unix() && s.Consume("k", "edge", gEdge.Token) {
		t.Fatal("token at exact expiry second should fail")
	}
	gNever, err := s.Issue(Grant{Kind: "k", Name: "never", Count: 1, Expires: 0})
	if err != nil {
		t.Fatalf("Issue never: %v", err)
	}
	if !s.Consume("k", "never", gNever.Token) {
		t.Fatal("zero expiry token should succeed")
	}
}

func TestRevoke(t *testing.T) {
	s, _ := newStore(t)
	g, err := s.Issue(Grant{Kind: "k", Name: "n", Token: "revocable", Count: 1})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if err := s.Revoke(g.Token); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if s.Consume("k", "n", g.Token) {
		t.Fatal("revoked token should fail")
	}
	if len(s.List()) != 0 {
		t.Fatalf("revoked grant still listed: %+v", s.List())
	}
	if err := s.Revoke("does-not-exist"); err == nil {
		t.Fatal("revoking unknown token should error")
	}
}

func TestPersistenceAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	live, err := s.Issue(Grant{Kind: "k", Name: "live", Count: 3, Expires: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatalf("Issue live: %v", err)
	}
	revoked, err := s.Issue(Grant{Kind: "k", Name: "revoked", Token: "to-revoke", Count: 1})
	if err != nil {
		t.Fatalf("Issue revoked: %v", err)
	}
	if !s.Consume("k", "live", live.Token) {
		t.Fatal("consume before restart failed")
	}
	if err := s.Revoke(revoked.Token); err != nil {
		t.Fatalf("Revoke: %v", err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	list := reopened.List()
	if len(list) != 1 || list[0].Used != 1 || list[0].Count != 3 {
		t.Fatalf("unexpected persisted list: %+v", list)
	}
	if list[0].Token != "" {
		t.Fatalf("List leaked token: %+v", list[0])
	}
	if reopened.Consume("k", "revoked", revoked.Token) {
		t.Fatal("revoked token revived after restart")
	}
	if !reopened.Consume("k", "live", live.Token) {
		t.Fatal("live token failed after restart")
	}
	if !reopened.Consume("k", "live", live.Token) {
		t.Fatal("second persisted consume failed")
	}
	if reopened.Consume("k", "live", live.Token) {
		t.Fatal("exhausted persisted token should fail")
	}
}

func TestListDoesNotLeakToken(t *testing.T) {
	s, _ := newStore(t)
	g, err := s.Issue(Grant{Kind: "k", Name: "n", Token: "secret-token", Count: 1})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	list := s.List()
	if len(list) != 1 {
		t.Fatalf("unexpected list: %+v", list)
	}
	if list[0].Token != "" {
		t.Fatalf("List leaked token: %q", list[0].Token)
	}
	list[0].Used = 99
	if again := s.List(); again[0].Used != 0 {
		t.Fatal("List exposed internal state")
	}
	raw, err := json.Marshal(s.List())
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(raw), g.Token) || strings.Contains(string(raw), "secret-token") {
		t.Fatalf("List JSON leaked token: %s", raw)
	}
	if strings.Contains(string(raw), "\"Token\"") {
		t.Fatalf("expected lowercase json tags: %s", raw)
	}
}

func TestConcurrentConsumeAtomic(t *testing.T) {
	s, dir := newStore(t)
	g, err := s.Issue(Grant{Kind: "k", Name: "race", Count: 5})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	var okCount int64
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.Consume("k", "race", g.Token) {
				atomic.AddInt64(&okCount, 1)
			}
		}()
	}
	wg.Wait()
	if okCount != 5 {
		t.Fatalf("expected exactly 5 successes, got %d", okCount)
	}
	if list := s.List(); len(list) != 1 || list[0].Used != 5 {
		t.Fatalf("unexpected state after race: %+v", list)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if list := reopened.List(); len(list) != 1 || list[0].Used != 5 {
		t.Fatalf("persisted state mismatch: %+v", list)
	}
}

func TestOpenErrorsAndEmptyDir(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Fatal("empty dir should fail")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := Open(file); err == nil {
		t.Fatal("file path should fail")
	}
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, storeFileName), []byte("{bad"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := Open(badDir); err == nil {
		t.Fatal("corrupt store should fail")
	}
	s, d := newStore(t)
	if _, err := s.Issue(Grant{Kind: "k", Name: "n", Token: "persisted", Count: 1}); err != nil {
		t.Fatalf("Issue: %v", err)
	}
	empty, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open fresh: %v", err)
	}
	if empty.List() != nil && len(empty.List()) != 0 {
		t.Fatalf("fresh store should be empty: %+v", empty.List())
	}
	if _, err := os.Stat(filepath.Join(d, storeFileName)); err != nil {
		t.Fatalf("expected persisted file: %v", err)
	}
}

func TestPersistenceFailureRollsBack(t *testing.T) {
	s, dir := newStore(t)
	g, err := s.Issue(Grant{Kind: "k", Name: "n", Count: 1})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	backup := dir + "-backup"
	if err := os.Rename(dir, backup); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if err := os.WriteFile(dir, []byte("blocker"), 0o600); err != nil {
		t.Fatalf("WriteFile blocker: %v", err)
	}
	if s.Consume("k", "n", g.Token) {
		t.Fatal("consume should fail when persist fails")
	}
	if list := s.List(); len(list) != 1 || list[0].Used != 0 {
		t.Fatalf("state not rolled back: %+v", list)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatalf("Remove blocker: %v", err)
	}
	if err := os.Rename(backup, dir); err != nil {
		t.Fatalf("Rename backup: %v", err)
	}
	if !s.Consume("k", "n", g.Token) {
		t.Fatal("consume should work after restore")
	}
}

func TestIssueAdditionalValidation(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.Issue(Grant{Kind: "k", Name: "n", Token: "x", Count: 1, Used: 2}); err == nil {
		t.Fatal("used greater than count should fail")
	}
	if _, err := s.Issue(Grant{Kind: "k", Name: "n", Token: "x", Count: 1, Used: -1}); err == nil {
		t.Fatal("negative used should fail")
	}
}

func TestRevokeAndIssuePersistenceFailureRollback(t *testing.T) {
	s, dir := newStore(t)
	g, err := s.Issue(Grant{Kind: "k", Name: "n", Token: "keep", Count: 1})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	backup := dir + "-backup"
	if err := os.Rename(dir, backup); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if err := os.WriteFile(dir, []byte("blocker"), 0o600); err != nil {
		t.Fatalf("WriteFile blocker: %v", err)
	}
	if err := s.Revoke(g.Token); err == nil {
		t.Fatal("Revoke should fail when persist fails")
	}
	if _, err := s.Issue(Grant{Kind: "k", Name: "n2", Token: "new"}); err == nil {
		t.Fatal("Issue should fail when persist fails")
	}
	if list := s.List(); len(list) != 1 || list[0].Name != "n" {
		t.Fatalf("state not rolled back: %+v", list)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatalf("Remove blocker: %v", err)
	}
	if err := os.Rename(backup, dir); err != nil {
		t.Fatalf("Rename backup: %v", err)
	}
	if !s.Consume("k", "n", g.Token) {
		t.Fatal("state should still be usable after restore")
	}
	if _, err := s.Issue(Grant{Kind: "k", Name: "n2", Token: "new"}); err != nil {
		t.Fatalf("Issue should work after restore: %v", err)
	}
}

func TestRevokeEmptyToken(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Revoke(""); err == nil {
		t.Fatal("empty token revoke should fail")
	}
}

func TestOpenValidationErrors(t *testing.T) {
	cases := []string{
		`{"version":2,"grants":[]}`,
		`{"version":1,"grants":[{"kind":"k","name":"n","digest":""}]}`,
		`{"version":1,"grants":[{"kind":"k","name":"n","digest":"a","count":-1}]}`,
		`{"version":1,"grants":[{"kind":"k","name":"n","digest":"a","used":-1}]}`,
		`{"version":1,"grants":[{"kind":"k","name":"n","digest":"a","expires":-1}]}`,
		`{"version":1,"grants":[{"kind":"k","name":"n","digest":"a","count":1,"used":2}]}`,
		`{"version":1,"grants":[{"kind":"k","name":"n","digest":"a"},{"kind":"k","name":"m","digest":"a"}]}`,
	}
	for _, data := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, storeFileName), []byte(data), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if _, err := Open(dir); err == nil {
			t.Fatalf("expected error for %s", data)
		}
	}
}

func TestListOrderingAndEmptyList(t *testing.T) {
	s, _ := newStore(t)
	for _, g := range []Grant{
		{Kind: "b", Name: "n", Token: "t1"},
		{Kind: "a", Name: "z", Token: "t2"},
		{Kind: "a", Name: "a", Token: "t3"},
	} {
		if _, err := s.Issue(g); err != nil {
			t.Fatalf("Issue: %v", err)
		}
	}
	list := s.List()
	if len(list) != 3 || list[0].Kind != "a" || list[0].Name != "a" || list[1].Name != "z" || list[2].Kind != "b" {
		t.Fatalf("unexpected order: %+v", list)
	}
}

func TestUnlimitedGrantPersistsUsed(t *testing.T) {
	s, dir := newStore(t)
	g, err := s.Issue(Grant{Kind: "k", Name: "n", Token: "unlimited"})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if !s.Consume("k", "n", g.Token) || !s.Consume("k", "n", g.Token) {
		t.Fatal("unlimited consumes failed")
	}
	if !s.Consume("k", "n", g.Token) {
		t.Fatal("third unlimited consume failed")
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if list := reopened.List(); len(list) != 1 || list[0].Used != 3 || list[0].Count != 0 {
		t.Fatalf("unexpected persisted unlimited grant: %+v", list)
	}
}

func TestOpenRejectsOversizedFile(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, storeFileName))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := f.Truncate(maxStoreBytes + 1); err != nil {
		f.Close()
		t.Fatalf("Truncate: %v", err)
	}
	_ = f.Close()
	if _, err := Open(dir); err == nil {
		t.Fatal("oversized store should fail")
	}
}
