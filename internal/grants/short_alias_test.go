package grants

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAliasIssueConsumeListAndReload 验证别名签发、核销、列表脱敏与持久化重载。
func TestAliasIssueConsumeListAndReload(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Issue(Grant{Kind: "file", Name: "f1", Alias: "my-alias", Token: "custom"}); err == nil {
		t.Fatal("alias with custom token must fail")
	}
	g, err := s.Issue(Grant{Kind: "file", Name: "f1", Alias: "my-alias", Count: 2})
	if err != nil || g.Token == "" || g.Alias != "my-alias" {
		t.Fatalf("issue alias: %+v err=%v", g, err)
	}
	if len(g.Token) < 40 {
		t.Fatalf("token too short: %q", g.Token)
	}
	list := s.List()
	if len(list) != 1 || list[0].Alias != "my-alias" || list[0].Token != "" {
		t.Fatalf("unexpected list: %+v", list)
	}
	if _, _, ok := s.ConsumeAlias("", g.Token); ok {
		t.Fatal("empty alias accepted")
	}
	if _, _, ok := s.ConsumeAlias("my-alias", ""); ok {
		t.Fatal("empty token accepted")
	}
	if _, _, ok := s.ConsumeAlias("other-alias", g.Token); ok {
		t.Fatal("wrong alias accepted")
	}
	if _, _, ok := s.ConsumeAlias("my-alias", g.Token+"x"); ok {
		t.Fatal("wrong token accepted")
	}
	kind, name, ok := s.ConsumeAlias("my-alias", g.Token)
	if !ok || kind != "file" || name != "f1" {
		t.Fatalf("consume alias failed: %s %s %v", kind, name, ok)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "grants.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), g.Token) || !strings.Contains(string(raw), "my-alias") {
		t.Fatalf("persistence leaked or lost alias: %s", string(raw))
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := reopened.ConsumeAlias("my-alias", g.Token); !ok {
		t.Fatal("reloaded alias token rejected")
	}
	if _, _, ok := reopened.ConsumeAlias("my-alias", g.Token); ok {
		t.Fatal("exhausted alias token accepted")
	}
	if err := reopened.RevokeByID(g.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := reopened.ConsumeAlias("my-alias", g.Token); ok {
		t.Fatal("revoked alias token accepted")
	}
	again, err := reopened.Issue(Grant{Kind: "file", Name: "f1", Alias: "my-alias", Count: 1})
	if err != nil || again.Alias != "my-alias" {
		t.Fatalf("alias not reusable after revoke: %+v err=%v", again, err)
	}
	if err := reopened.Revoke(again.Token); err != nil {
		t.Fatal(err)
	}
}

// TestAliasValidationAndStoredRecords 验证别名格式校验与磁盘旧记录兼容。
func TestAliasValidationAndStoredRecords(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bad := []string{"ab", "-abc", "abc-", "a_bc", "ABC", "a b c", strings.Repeat("a", 33)}
	for _, alias := range bad {
		if _, err := s.Issue(Grant{Kind: "file", Name: "f1", Alias: alias}); err == nil {
			t.Fatalf("invalid alias accepted: %q", alias)
		}
	}
	if _, err := s.Issue(Grant{Kind: "file", Name: "f1", Alias: "a1b"}); err != nil {
		t.Fatalf("short valid alias rejected: %v", err)
	}
	if _, err := s.Issue(Grant{Kind: "file", Name: "f1", Alias: "a1b"}); err == nil {
		t.Fatal("duplicate alias accepted")
	}
	if _, err := s.Issue(Grant{Kind: "file", Name: "f1", Alias: strings.Repeat("a", 32)}); err != nil {
		t.Fatalf("max valid alias rejected: %v", err)
	}
	for _, alias := range []string{"Bad", "-x-", strings.Repeat("z", 33)} {
		if validAlias(alias) {
			t.Fatalf("validAlias accepted %q", alias)
		}
	}
	// 旧记录没有别名仍可加载，且不会被别名索引影响。
	oldDir := t.TempDir()
	old := `{"version":1,"grants":[{"kind":"file","name":"old","digest":"` + hashToken("old-token") + `","count":0,"expires":0,"id":"old-id"}]}`
	if err := os.WriteFile(filepath.Join(oldDir, "grants.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(oldDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := store.ConsumeAlias("missing", "old-token"); ok {
		t.Fatal("aliasless old record accepted short path")
	}
	if _, ok := store.grants[hashToken("old-token")]; !ok {
		t.Fatal("old record missing after load")
	}
	// 磁盘别名格式无效或重复时拒绝加载。
	badAlias := `{"version":1,"grants":[{"kind":"file","name":"x","digest":"` + hashToken("x") + `","alias":"Bad","id":"id-x"}]}`
	if err := os.WriteFile(filepath.Join(oldDir, "grants.json"), []byte(badAlias), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(oldDir); err == nil {
		t.Fatal("invalid stored alias loaded")
	}
	dupAlias := `{"version":1,"grants":[{"kind":"file","name":"x","digest":"` + hashToken("x") + `","alias":"dup","id":"id-x"},{"kind":"file","name":"y","digest":"` + hashToken("y") + `","alias":"dup","id":"id-y"}]}`
	if err := os.WriteFile(filepath.Join(oldDir, "grants.json"), []byte(dupAlias), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(oldDir); err == nil {
		t.Fatal("duplicate stored alias loaded")
	}
}
