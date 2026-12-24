package grants

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestIssueDeviceIDAndLastUsedAt(t *testing.T) {
	s, dir := newStore(t)
	before := time.Now().Unix()
	g, err := s.Issue(Grant{Kind: "download", Name: "file-a", DeviceName: "phone", Count: 2, Expires: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if g.ID == "" || g.ID == g.Token {
		t.Fatalf("expected independent random ID, got id=%q token=%q", g.ID, g.Token)
	}
	if g.DeviceName != "phone" || g.LastUsedAt != 0 {
		t.Fatalf("unexpected fields: %+v", g)
	}
	list := s.List()
	if len(list) != 1 || list[0].ID != g.ID || list[0].DeviceName != "phone" || list[0].LastUsedAt != 0 {
		t.Fatalf("unexpected list: %+v", list)
	}
	if !s.Consume("download", "file-a", g.Token) {
		t.Fatal("consume failed")
	}
	after := time.Now().Unix()
	list = s.List()
	if list[0].Used != 1 || list[0].LastUsedAt < before || list[0].LastUsedAt > after {
		t.Fatalf("lastUsedAt not updated: %+v", list[0])
	}
	raw, err := os.ReadFile(storePath(t, dir))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(raw), g.Token) {
		t.Fatal("plaintext token leaked to disk")
	}
	if !strings.Contains(string(raw), hashToken(g.Token)) {
		t.Fatal("token digest missing from disk")
	}
	if !strings.Contains(string(raw), g.ID) || !strings.Contains(string(raw), "deviceName") || !strings.Contains(string(raw), "lastUsedAt") {
		t.Fatalf("new fields missing on disk: %s", raw)
	}
}

func TestRevokeByIDAndRestart(t *testing.T) {
	s, dir := newStore(t)
	keep, err := s.Issue(Grant{Kind: "download", Name: "keep", DeviceName: "a", Count: 0})
	if err != nil {
		t.Fatalf("Issue keep: %v", err)
	}
	drop, err := s.Issue(Grant{Kind: "download", Name: "drop", DeviceName: "b", Count: 1})
	if err != nil {
		t.Fatalf("Issue drop: %v", err)
	}
	if err := s.RevokeByID(""); err == nil {
		t.Fatal("empty id should fail")
	}
	if err := s.RevokeByID("missing-id"); err == nil {
		t.Fatal("unknown id should fail")
	}
	if err := s.RevokeByID(drop.ID); err != nil {
		t.Fatalf("RevokeByID: %v", err)
	}
	if s.Consume("download", "drop", drop.Token) {
		t.Fatal("revoked-by-id token should fail")
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if list := reopened.List(); len(list) != 1 || list[0].ID != keep.ID || list[0].DeviceName != "a" {
		t.Fatalf("unexpected persisted list: %+v", list)
	}
	if !reopened.Consume("download", "keep", keep.Token) {
		t.Fatal("kept grant should work after restart")
	}
	if err := reopened.RevokeByID(keep.ID); err != nil {
		t.Fatalf("RevokeByID after restart: %v", err)
	}
	if reopened.Consume("download", "keep", keep.Token) {
		t.Fatal("revoked grant should fail")
	}
}

func TestLegacyRecordMigrationAssignsID(t *testing.T) {
	dir := t.TempDir()
	token := "legacy-token-for-migration"
	legacy := `{"version":1,"grants":[{"kind":"download","name":"old","digest":"` + hashToken(token) + `","count":2,"used":1,"expires":0}]}`
	if err := os.WriteFile(filepath.Join(dir, storeFileName), []byte(legacy), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open legacy: %v", err)
	}
	list := s.List()
	if len(list) != 1 || list[0].ID == "" || list[0].DeviceName != "" || list[0].LastUsedAt != 0 {
		t.Fatalf("legacy migration unexpected: %+v", list)
	}
	id := list[0].ID
	if !s.Consume("download", "old", token) {
		t.Fatal("migrated grant should consume")
	}
	raw, err := os.ReadFile(filepath.Join(dir, storeFileName))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(raw), id) {
		t.Fatalf("migrated id not persisted: %s", raw)
	}
	if strings.Contains(string(raw), token) {
		t.Fatal("legacy token leaked to disk")
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	list = reopened.List()
	if len(list) != 1 || list[0].ID != id || list[0].Used != 2 {
		t.Fatalf("migration not stable after restart: %+v", list)
	}
	if reopened.Consume("download", "old", token) {
		t.Fatal("exhausted migrated grant should fail")
	}
}

func TestNewFieldValidationAndLimits(t *testing.T) {
	s, _ := newStore(t)
	bad := []Grant{
		{Kind: strings.Repeat("k", maxKindBytes+1), Name: "n"},
		{Kind: "k", Name: strings.Repeat("n", maxNameBytes+1)},
		{Kind: "k", Name: "n", DeviceName: strings.Repeat("d", maxDeviceNameBytes+1)},
		{Kind: "k", Name: "n", Token: strings.Repeat("t", maxTokenBytes+1)},
		{Kind: "k", Name: "n", ID: strings.Repeat("i", maxIDBytes+1)},
		{Kind: "k", Name: "n", LastUsedAt: -1},
	}
	for _, g := range bad {
		if _, err := s.Issue(g); err == nil {
			t.Fatalf("expected validation error for %+v", g)
		}
	}
	first, err := s.Issue(Grant{Kind: "k", Name: "n", ID: "fixed-id", DeviceName: "dev"})
	if err != nil {
		t.Fatalf("Issue fixed ID: %v", err)
	}
	if first.ID != "fixed-id" {
		t.Fatalf("provided ID changed: %+v", first)
	}
	if _, err := s.Issue(Grant{Kind: "k", Name: "n2", ID: "fixed-id"}); err == nil {
		t.Fatal("duplicate ID should fail")
	}
}

func TestConsumeRollbackRestoresLastUsedAt(t *testing.T) {
	s, dir := newStore(t)
	g, err := s.Issue(Grant{Kind: "k", Name: "n", DeviceName: "dev", Count: 3})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if !s.Consume("k", "n", g.Token) {
		t.Fatal("first consume failed")
	}
	before := s.List()[0]
	backup := dir + "-backup"
	if err := os.Rename(dir, backup); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if err := os.WriteFile(dir, []byte("blocker"), 0o600); err != nil {
		t.Fatalf("WriteFile blocker: %v", err)
	}
	if s.Consume("k", "n", g.Token) {
		t.Fatal("consume should fail on persist failure")
	}
	after := s.List()[0]
	if after.Used != before.Used || after.LastUsedAt != before.LastUsedAt {
		t.Fatalf("lastUsedAt/used not rolled back: before=%+v after=%+v", before, after)
	}
	if err := s.RevokeByID(g.ID); err == nil {
		t.Fatal("RevokeByID should fail on persist failure")
	}
	if len(s.List()) != 1 {
		t.Fatal("revoke rollback failed")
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
	if err := s.RevokeByID(g.ID); err != nil {
		t.Fatalf("RevokeByID after restore: %v", err)
	}
}

func TestExpiredConsumeDoesNotUpdateLastUsedAt(t *testing.T) {
	s, _ := newStore(t)
	g, err := s.Issue(Grant{Kind: "k", Name: "expired", DeviceName: "dev", Count: 1, Expires: time.Now().Unix() - 5})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if s.Consume("k", "expired", g.Token) {
		t.Fatal("expired token should fail")
	}
	list := s.List()
	if len(list) != 1 || list[0].Used != 0 || list[0].LastUsedAt != 0 {
		t.Fatalf("expired consume mutated state: %+v", list)
	}
}

func TestConcurrentConsumeTracksLastUsedAndCount(t *testing.T) {
	s, dir := newStore(t)
	g, err := s.Issue(Grant{Kind: "k", Name: "race", DeviceName: "dev", Count: 5})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	var okCount int64
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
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
	list := s.List()
	if len(list) != 1 || list[0].Used != 5 || list[0].LastUsedAt == 0 {
		t.Fatalf("unexpected concurrent state: %+v", list)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	list = reopened.List()
	if len(list) != 1 || list[0].Used != 5 || list[0].LastUsedAt == 0 || list[0].ID != g.ID {
		t.Fatalf("unexpected persisted concurrent state: %+v", list)
	}
}

func TestListJSONDoesNotLeakDigestOrToken(t *testing.T) {
	s, _ := newStore(t)
	g, err := s.Issue(Grant{Kind: "k", Name: "n", DeviceName: "dev", Count: 1})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	raw, err := json.Marshal(s.List())
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	text := string(raw)
	if strings.Contains(text, g.Token) || strings.Contains(text, hashToken(g.Token)) {
		t.Fatalf("list leaked token or digest: %s", text)
	}
	for _, want := range []string{`"id"`, `"deviceName"`, `"used"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("list JSON missing %s: %s", want, text)
		}
	}
	if strings.Contains(text, `"digest"`) || strings.Contains(text, `"Token"`) {
		t.Fatalf("list JSON exposed internal fields: %s", text)
	}
}

func TestOpenRejectsInvalidNewFields(t *testing.T) {
	cases := []string{
		`{"version":1,"grants":[{"kind":"k","name":"n","digest":"a","deviceName":"` + strings.Repeat("d", maxDeviceNameBytes+1) + `"}]}`,
		`{"version":1,"grants":[{"kind":"k","name":"n","digest":"a","id":"` + strings.Repeat("i", maxIDBytes+1) + `"}]}`,
		`{"version":1,"grants":[{"kind":"k","name":"n","digest":"a","lastUsedAt":-1}]}`,
		`{"version":1,"grants":[{"kind":"k","name":"n","digest":"a","id":"dup"},{"kind":"k","name":"m","digest":"b","id":"dup"}]}`,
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
