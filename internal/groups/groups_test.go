package groups

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/script-hub-org/script-hub/internal/subscription"
)

func openTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s, dir
}

func mustCreate(t *testing.T, s *Store, raw string) {
	t.Helper()
	var g Group
	if err := json.Unmarshal([]byte(raw), &g); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	if err := s.Create(g); err != nil {
		t.Fatalf("Create: %v", err)
	}
}

func mustGet(t *testing.T, s *Store, name string) Group {
	t.Helper()
	g, ok := s.Get(name)
	if !ok {
		t.Fatalf("Get(%q) missing", name)
	}
	return g
}

func marshalObject(t *testing.T, g Group) map[string]json.RawMessage {
	t.Helper()
	data, err := json.Marshal(g)
	if err != nil {
		t.Fatalf("marshal group: %v", err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("unmarshal marshaled group: %v", err)
	}
	return obj
}

func TestCRUDPersistenceAndOrder(t *testing.T) {
	s, dir := openTestStore(t)
	if rows := s.List(); rows == nil || len(rows) != 0 {
		t.Fatalf("empty List = %#v", rows)
	}
	mustCreate(t, s, `{"name":"alpha","subscriptions":["z","a","m"],"processing":{"include":"a","exclude":"b","deduplicate":true,"sort":true,"rename":[{"pattern":"x","replacement":"y"}]},"script":"return proxies","icon":"data:icon","process":[{"type":"dep","disabled":true}]}`)
	if err := s.Create(Group{Name: "beta"}); err != nil {
		t.Fatalf("Create beta: %v", err)
	}
	rows := s.List()
	if len(rows) != 2 || rows[0].Name != "alpha" || rows[1].Name != "beta" {
		t.Fatalf("List order = %#v", rows)
	}
	if rows[1].Subscriptions == nil || len(rows[1].Subscriptions) != 0 {
		t.Fatalf("nil subscriptions not normalized: %#v", rows[1].Subscriptions)
	}
	alpha := mustGet(t, s, "alpha")
	if strings.Join(alpha.Subscriptions, ",") != "z,a,m" {
		t.Fatalf("source order changed: %v", alpha.Subscriptions)
	}
	if alpha.Processing.Include != "a" || !alpha.Processing.Sort || len(alpha.Processing.Rename) != 1 {
		t.Fatalf("processing lost: %#v", alpha.Processing)
	}
	alpha.Subscriptions[0] = "mutated"
	alpha.Processing.Rename[0].Pattern = "mutated"
	alpha.Script = "mutated"
	again := mustGet(t, s, "alpha")
	if again.Subscriptions[0] != "z" || again.Processing.Rename[0].Pattern != "x" || again.Script != "return proxies" {
		t.Fatalf("Get leaked internal state: %#v", again)
	}
	obj := marshalObject(t, again)
	for _, key := range []string{"name", "subscriptions", "processing", "script", "icon", "process"} {
		if _, ok := obj[key]; !ok {
			t.Fatalf("missing json key %q in %v", key, obj)
		}
	}
	if _, ok := obj["Name"]; ok {
		t.Fatalf("unexpected capitalized key")
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	rows = reopened.List()
	if len(rows) != 2 || rows[0].Name != "alpha" || rows[1].Name != "beta" {
		t.Fatalf("reopened order = %#v", rows)
	}
	if err := reopened.Delete("alpha"); err != nil {
		t.Fatalf("Delete alpha: %v", err)
	}
	if _, ok := reopened.Get("alpha"); ok {
		t.Fatalf("alpha still present after delete")
	}
	if err := reopened.Delete("alpha"); err == nil {
		t.Fatalf("deleting missing group succeeded")
	}
	if err := reopened.Delete("beta"); err != nil {
		t.Fatalf("Delete beta: %v", err)
	}
	if rows := reopened.List(); rows == nil || len(rows) != 0 {
		t.Fatalf("List after clearing = %#v", rows)
	}
	reopened2, err := Open(dir)
	if err != nil || len(reopened2.List()) != 0 {
		t.Fatalf("reopen empty: %v rows=%v", err, reopened2)
	}
}

func TestCreateGuards(t *testing.T) {
	s, _ := openTestStore(t)
	mustCreate(t, s, `{"name":"alpha","script":"old"}`)
	if err := s.Create(Group{Name: "alpha", Script: "new"}); err == nil {
		t.Fatalf("duplicate Create succeeded")
	}
	if got := mustGet(t, s, "alpha"); got.Script != "old" {
		t.Fatalf("duplicate Create overwrote script: %q", got.Script)
	}
	cases := []Group{
		{Name: "  "},
		{Name: "a\nb"},
		{Name: strings.Repeat("n", maxNameBytes+1)},
		{Name: string([]byte{0x62, 0x61, 0x64, 0xff})},
		{Name: "many", Subscriptions: make([]string, maxSubscriptions+1)},
		{Name: "long-source", Subscriptions: []string{strings.Repeat("s", maxNameBytes+1)}},
		{Name: "blank-source", Subscriptions: []string{" "}},
		{Name: "control-source", Subscriptions: []string{"a\nb"}},
		{Name: "long-script", Script: strings.Repeat("x", maxScriptBytes+1)},
		{Name: "bad-script", Script: string([]byte{0xff})},
		{Name: "bad-regex", Processing: subscription.Options{Include: "["}},
	}
	for i, g := range cases {
		if err := s.Create(g); err == nil {
			t.Fatalf("case %d accepted invalid group %#v", i, g)
		}
	}
	if len(s.List()) != 1 {
		t.Fatalf("invalid creates changed store: %#v", s.List())
	}
	full := make([]Group, 0, maxGroups)
	for i := 0; i < maxGroups; i++ {
		full = append(full, Group{Name: fmt.Sprintf("g%d", i)})
	}
	if err := s.Replace(full); err != nil {
		t.Fatalf("Replace max groups: %v", err)
	}
	if err := s.Create(Group{Name: "overflow"}); err == nil {
		t.Fatalf("Create beyond group limit succeeded")
	}
}

func TestUnknownFieldsAndProcess(t *testing.T) {
	s, _ := openTestStore(t)
	fixture := `{"name":"combo","subscriptions":["s2","s1"],"processing":{"include":"a","deduplicate":true,"x-opt":{"k":[1,2]}},"script":"return","icon":"data:image/png;base64,AA","process":[{"type":"rename","args":{},"disabled":true}],"meta":{"nested":true}}`
	mustCreate(t, s, fixture)
	obj := marshalObject(t, mustGet(t, s, "combo"))
	if string(obj["icon"]) != `"data:image/png;base64,AA"` || string(obj["meta"]) != `{"nested":true}` {
		t.Fatalf("unknown fields lost: %v %v", obj["icon"], obj["meta"])
	}
	var processing map[string]json.RawMessage
	if err := json.Unmarshal(obj["processing"], &processing); err != nil {
		t.Fatalf("decode processing: %v", err)
	}
	if _, ok := processing["x-opt"]; !ok || string(processing["include"]) != `"a"` {
		t.Fatalf("processing extras lost: %v", processing)
	}
	var ops []map[string]json.RawMessage
	if err := json.Unmarshal(obj["process"], &ops); err != nil || len(ops) != 1 {
		t.Fatalf("process lost: %v %s", err, obj["process"])
	}
	if err := s.Patch("combo", []byte(`{"script":"updated","meta":{"other":2}}`)); err != nil {
		t.Fatalf("Patch unknown fields: %v", err)
	}
	obj = marshalObject(t, mustGet(t, s, "combo"))
	if string(obj["script"]) != `"updated"` || string(obj["meta"]) != `{"other":2}` {
		t.Fatalf("Patch did not update fields: %s %s", obj["script"], obj["meta"])
	}
	if _, ok := obj["icon"]; !ok {
		t.Fatalf("Patch dropped icon")
	}
	if err := s.Patch("combo", []byte(`{"process":[{"type":"new","disabled":true}]}`)); err != nil {
		t.Fatalf("Patch disabled process: %v", err)
	}
	if !strings.Contains(string(marshalObject(t, mustGet(t, s, "combo"))["process"]), "new") {
		t.Fatalf("disabled process patch not stored")
	}
	for _, patch := range []string{`{"process":[{"type":"x"}]}`, `{"process":[{"type":"x","disabled":false}]}`, `{"process":{}}`} {
		if err := s.Patch("combo", []byte(patch)); err == nil {
			t.Fatalf("enabled/invalid process patch succeeded: %s", patch)
		}
	}
	var bad Group
	if err := json.Unmarshal([]byte(`{"name":"bad","process":[{"type":"x"}]}`), &bad); err != nil {
		t.Fatalf("decode bad fixture: %v", err)
	}
	if err := s.Replace([]Group{bad}); err == nil {
		t.Fatalf("Replace accepted enabled process")
	}
	if got := mustGet(t, s, "combo"); got.Script != "updated" {
		t.Fatalf("rejected Replace changed store: %#v", got)
	}
}

func TestProcessMatrix(t *testing.T) {
	s, _ := openTestStore(t)
	cases := []struct {
		raw     string
		wantErr bool
	}{
		{`null`, false},
		{`[]`, false},
		{`[{"disabled":true}]`, false},
		{`[{"disabled":true,"extra":1}]`, false},
		{`[{"disabled":false}]`, true},
		{`[{}]`, true},
		{`{}`, true},
		{`"x"`, true},
		{`[null]`, true},
		{`[{"disabled":"yes"}]`, true},
		{`[[]]`, true},
	}
	for i, tc := range cases {
		name := fmt.Sprintf("p%d", i)
		raw := fmt.Sprintf(`{"name":%q,"process":%s}`, name, tc.raw)
		var g Group
		if err := json.Unmarshal([]byte(raw), &g); err != nil {
			t.Fatalf("case %d unmarshal: %v", i, err)
		}
		err := s.Create(g)
		if tc.wantErr && err == nil {
			t.Fatalf("case %d accepted %s", i, tc.raw)
		}
		if !tc.wantErr && err != nil {
			t.Fatalf("case %d rejected %s: %v", i, tc.raw, err)
		}
		if tc.wantErr {
			if _, ok := s.Get(name); ok {
				t.Fatalf("case %d stored rejected group", i)
			}
		}
	}
}

func TestReplaceAndGuards(t *testing.T) {
	s, dir := openTestStore(t)
	mustCreate(t, s, `{"name":"old"}`)
	all := []Group{
		{Name: "second", Subscriptions: []string{"s3", "s1"}},
		{Name: "first", Subscriptions: []string{"a", "b"}},
	}
	if err := s.Replace(all); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	rows := s.List()
	if len(rows) != 2 || rows[0].Name != "second" || rows[1].Name != "first" {
		t.Fatalf("Replace order = %#v", rows)
	}
	if strings.Join(rows[0].Subscriptions, ",") != "s3,s1" {
		t.Fatalf("Replace source order = %v", rows[0].Subscriptions)
	}
	if _, ok := s.Get("old"); ok {
		t.Fatalf("Replace kept old group")
	}
	before := marshalStore(t, dir)
	if err := s.Replace([]Group{{Name: "dup"}, {Name: "dup"}}); err == nil {
		t.Fatalf("Replace accepted duplicate names")
	}
	if err := s.Replace([]Group{{Name: " "}}); err == nil {
		t.Fatalf("Replace accepted invalid group")
	}
	tooMany := make([]Group, maxGroups+1)
	for i := range tooMany {
		tooMany[i].Name = fmt.Sprintf("g%d", i)
	}
	if err := s.Replace(tooMany); err == nil {
		t.Fatalf("Replace accepted too many groups")
	}
	if after := marshalStore(t, dir); after != before {
		t.Fatalf("failed Replace modified store")
	}
	if err := s.Replace(nil); err != nil {
		t.Fatalf("Replace nil: %v", err)
	}
	if rows := s.List(); rows == nil || len(rows) != 0 {
		t.Fatalf("Replace nil did not clear: %#v", rows)
	}
}

func marshalStore(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "groups.json"))
	if err != nil {
		t.Fatalf("read store: %v", err)
	}
	return string(data)
}

func processingEmpty(o subscription.Options) bool {
	return o.Include == "" && o.Exclude == "" && len(o.Rename) == 0 && !o.Deduplicate && !o.Sort
}

func TestPatchSemantics(t *testing.T) {
	s, _ := openTestStore(t)
	mustCreate(t, s, `{"name":"alpha","subscriptions":["s1","s2"],"processing":{"include":"a"},"script":"old","icon":"keep"}`)
	if err := s.Create(Group{Name: "beta"}); err != nil {
		t.Fatalf("Create beta: %v", err)
	}
	if err := s.Patch("alpha", []byte(`{"subscriptions":["s3","s1"],"script":"new"}`)); err != nil {
		t.Fatalf("Patch fields: %v", err)
	}
	got := mustGet(t, s, "alpha")
	if strings.Join(got.Subscriptions, ",") != "s3,s1" || got.Script != "new" || got.Processing.Include != "a" {
		t.Fatalf("Patch shallow fields wrong: %#v", got)
	}
	if err := s.Patch("alpha", []byte(`{"processing":{"sort":true,"custom":1}}`)); err != nil {
		t.Fatalf("Patch processing: %v", err)
	}
	obj := marshalObject(t, mustGet(t, s, "alpha"))
	if !strings.Contains(string(obj["processing"]), "custom") || !strings.Contains(string(obj["processing"]), "sort") {
		t.Fatalf("processing patch wrong: %s", obj["processing"])
	}
	if strings.Contains(string(obj["processing"]), `"include"`) {
		t.Fatalf("processing patch should replace whole object: %s", obj["processing"])
	}
	if string(obj["icon"]) != `"keep"` {
		t.Fatalf("Patch dropped unknown icon: %s", obj["icon"])
	}
	if err := s.Patch("alpha", []byte(`{"name":"renamed"}`)); err != nil {
		t.Fatalf("Patch rename: %v", err)
	}
	if _, ok := s.Get("alpha"); ok {
		t.Fatalf("old name remained after rename")
	}
	if got := mustGet(t, s, "renamed"); got.Script != "new" {
		t.Fatalf("rename lost fields: %#v", got)
	}
	if err := s.Patch("renamed", []byte(`{"name":"beta"}`)); err == nil {
		t.Fatalf("Patch duplicate rename succeeded")
	}
	if _, ok := s.Get("renamed"); !ok {
		t.Fatalf("failed rename removed group")
	}
	badPatches := []string{`{`, `[]`, `null`, `"x"`, `123`, `{"name":null}`, `{"name":""}`, `{"name":" "}`, `{"subscriptions":"bad"}`, `{"subscriptions":[1]}`, `{"processing":"bad"}`, `{"processing":{"include":"["}}`, `{"script":123}`}
	for _, patch := range badPatches {
		if err := s.Patch("renamed", []byte(patch)); err == nil {
			t.Fatalf("Patch accepted bad payload %s", patch)
		}
	}
	if got := mustGet(t, s, "renamed"); got.Script != "new" {
		t.Fatalf("bad Patch mutated group: %#v", got)
	}
	if err := s.Patch("missing", []byte(`{}`)); err == nil {
		t.Fatalf("Patch missing succeeded")
	}
	if err := s.Patch("renamed", []byte(`{"processing":null,"subscriptions":null,"extra":"v"}`)); err != nil {
		t.Fatalf("Patch null clearing: %v", err)
	}
	got = mustGet(t, s, "renamed")
	if !processingEmpty(got.Processing) || len(got.Subscriptions) != 0 || got.Subscriptions == nil {
		t.Fatalf("null patch fields wrong: %#v", got)
	}
	obj = marshalObject(t, got)
	if string(obj["extra"]) != `"v"` {
		t.Fatalf("new unknown field missing: %s", obj["extra"])
	}
	if err := s.Patch("renamed", []byte(`{}`)); err != nil {
		t.Fatalf("empty patch object: %v", err)
	}
	if err := s.Patch("renamed", []byte(`{"name":"renamed"}`)); err != nil {
		t.Fatalf("same-name patch: %v", err)
	}
}

func TestOpenHandling(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Fatalf("Open empty dir succeeded")
	}
	fileDir := t.TempDir()
	filePath := filepath.Join(fileDir, "file")
	if err := os.WriteFile(filePath, []byte("x"), 0600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if _, err := Open(filePath); err == nil {
		t.Fatalf("Open file path succeeded")
	}
	nested := filepath.Join(t.TempDir(), "a", "b")
	s, err := Open(nested)
	if err != nil {
		t.Fatalf("Open nested: %v", err)
	}
	if info, err := os.Stat(nested); err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("directory permissions wrong: %v %v", info, err)
	}
	if len(s.List()) != 0 {
		t.Fatalf("nested store not empty")
	}
	badFiles := map[string]string{
		"invalid-json":     `{`,
		"null":             `null`,
		"duplicate":        `[{"name":"a"},{"name":"a"}]`,
		"blank-name":       `[{"name":" "}]`,
		"enabled-process":  `[{"name":"a","process":[{"type":"x"}]}]`,
		"not-object-item":  `[[]]`,
		"bad-subscription": `[{"name":"a","subscriptions":"x"}]`,
	}
	for label, content := range badFiles {
		dir := t.TempDir()
		if label == "null" {
			if err := os.WriteFile(filepath.Join(dir, "groups.json"), []byte(content), 0600); err != nil {
				t.Fatalf("write null fixture: %v", err)
			}
			if _, err := Open(dir); err != nil {
				t.Fatalf("Open null should be empty: %v", err)
			}
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, "groups.json"), []byte(content), 0600); err != nil {
			t.Fatalf("write fixture %s: %v", label, err)
		}
		if _, err := Open(dir); err == nil {
			t.Fatalf("Open accepted %s", label)
		}
		after, _ := os.ReadFile(filepath.Join(dir, "groups.json"))
		if string(after) != content {
			t.Fatalf("Open modified corrupt file %s", label)
		}
	}
	oversizedDir := t.TempDir()
	big := bytes.Repeat([]byte(" "), maxDocumentBytes+1)
	if err := os.WriteFile(filepath.Join(oversizedDir, "groups.json"), big, 0600); err != nil {
		t.Fatalf("write oversized: %v", err)
	}
	if _, err := Open(oversizedDir); err == nil {
		t.Fatalf("Open accepted oversized file")
	}
	targetDir := t.TempDir()
	target := filepath.Join(targetDir, "target.json")
	if err := os.WriteFile(target, []byte(`[]`), 0600); err != nil {
		t.Fatalf("write symlink target: %v", err)
	}
	linkDir := t.TempDir()
	if err := os.Symlink(target, filepath.Join(linkDir, "groups.json")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := Open(linkDir); err == nil {
		t.Fatalf("Open followed symlink")
	}
	dirAsFile := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirAsFile, "groups.json"), 0700); err != nil {
		t.Fatalf("mkdir store path: %v", err)
	}
	if _, err := Open(dirAsFile); err == nil {
		t.Fatalf("Open accepted directory as store file")
	}
}

func TestAtomicWriteFailures(t *testing.T) {
	s, dir := openTestStore(t)
	mustCreate(t, s, `{"name":"alpha","script":"old"}`)
	originalPath := s.path
	s.path = filepath.Join(dir, "missing", "groups.json")
	if err := s.Create(Group{Name: "beta"}); err == nil {
		t.Fatalf("Create with bad target succeeded")
	}
	if _, ok := s.Get("beta"); ok {
		t.Fatalf("failed Create updated memory")
	}
	s.path = originalPath
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".groups-") {
			t.Fatalf("leftover temp file: %s", entry.Name())
		}
	}
	if err := s.Patch("alpha", []byte(`{"script":"new"}`)); err != nil {
		t.Fatalf("Patch after restore: %v", err)
	}
	originalDir := s.dir
	s.dir = filepath.Join(dir, "missing-dir")
	if err := s.Patch("alpha", []byte(`{"script":"bad"}`)); err == nil {
		t.Fatalf("Patch with missing dir succeeded")
	}
	if got := mustGet(t, s, "alpha"); got.Script != "new" {
		t.Fatalf("failed Patch changed memory: %#v", got)
	}
	s.dir = originalDir
	if err := writeAtomic(dir, filepath.Join(dir, "missing", "x.json"), []byte(`[]`)); err == nil {
		t.Fatalf("writeAtomic rename error expected")
	}
	if err := writeAtomic(filepath.Join(dir, "missing-dir"), filepath.Join(dir, "x.json"), []byte(`[]`)); err == nil {
		t.Fatalf("writeAtomic temp error expected")
	}
	if err := syncDirectory(filepath.Join(dir, "missing-dir")); err == nil {
		t.Fatalf("syncDirectory missing dir error expected")
	}
	bigExtra := map[string]json.RawMessage{"blob": json.RawMessage(`"` + strings.Repeat("x", maxDocumentBytes) + `"`)}
	if err := s.persist([]Group{{Name: "big", extra: bigExtra}}); err == nil {
		t.Fatalf("persist oversized document succeeded")
	}
	if err := syncDirectory(dir); err != nil {
		t.Fatalf("syncDirectory: %v", err)
	}
}

func TestConcurrency(t *testing.T) {
	s, dir := openTestStore(t)
	const workers = 24
	var sameSuccess atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Create(Group{Name: "same"}); err == nil {
				sameSuccess.Add(1)
			}
		}()
	}
	wg.Wait()
	if sameSuccess.Load() != 1 {
		t.Fatalf("same-name creates succeeded %d times", sameSuccess.Load())
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := s.Create(Group{Name: fmt.Sprintf("n-%d", i)}); err != nil {
				t.Errorf("concurrent Create: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if rows := s.List(); len(rows) != workers+1 {
		t.Fatalf("concurrent List len = %d", len(rows))
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.List()
			_, _ = s.Get("same")
			if err := s.Patch("same", []byte(`{"script":"x"}`)); err != nil {
				t.Errorf("concurrent Patch: %v", err)
			}
		}()
	}
	wg.Wait()
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen after concurrency: %v", err)
	}
	if rows := reopened.List(); len(rows) != workers+1 {
		t.Fatalf("reopened len = %d", len(rows))
	}
}

func TestMarshalUnmarshalErrors(t *testing.T) {
	zero := marshalObject(t, Group{})
	if string(zero["name"]) != `""` || string(zero["subscriptions"]) != `[]` || string(zero["processing"]) != `{}` || string(zero["script"]) != `""` {
		t.Fatalf("zero group JSON = %v", zero)
	}
	var g Group
	if err := json.Unmarshal([]byte(`{"name":"a"}`), &g); err != nil {
		t.Fatalf("minimal unmarshal: %v", err)
	}
	if g.Subscriptions == nil || len(g.Subscriptions) != 0 {
		t.Fatalf("missing subscriptions not normalized: %#v", g.Subscriptions)
	}
	bad := []string{`null`, `[]`, `"x"`, `{"name":1}`, `{"subscriptions":"x"}`, `{"subscriptions":[1]}`, `{"processing":true}`, `{"processing":{"include":1}}`, `{"processing":[]}`, `{"script":1}`}
	for _, raw := range bad {
		var out Group
		if err := json.Unmarshal([]byte(raw), &out); err == nil {
			t.Fatalf("Unmarshal accepted %s", raw)
		}
	}
	crafted := Group{Name: "real", extra: map[string]json.RawMessage{"name": json.RawMessage(`"fake"`), "keep": json.RawMessage(`true`)}, processingExtra: map[string]json.RawMessage{"include": json.RawMessage(`"fake"`)}}
	obj := marshalObject(t, crafted)
	if string(obj["name"]) != `"real"` || string(obj["keep"]) != `true` {
		t.Fatalf("crafted extras overwrote known field: %v", obj)
	}
	proc := map[string]json.RawMessage{}
	if err := json.Unmarshal(obj["processing"], &proc); err != nil || string(proc["include"]) != `"fake"` {
		t.Fatalf("crafted processing extra: %v %v", proc, err)
	}
}
