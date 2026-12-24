package subextras

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// newTestStore 创建测试用存储。
func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	return s, dir
}

// raw 构造 JSON 原始值。
func raw(v string) json.RawMessage {
	return json.RawMessage(v)
}

// artifact 构造合法产物。
func artifact(name, value string) Artifact {
	return Artifact{"name": raw(`"` + name + `"`), "value": raw(value)}
}

// writeDataFile 直接写入数据文件内容。
func writeDataFile(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte(content), filePerm); err != nil {
		t.Fatalf("写入数据文件失败: %v", err)
	}
}

// TestOpenPermissions 验证 Open 创建目录和文件及权限。
func TestOpenPermissions(t *testing.T) {
	s, dir := newTestStore(t)
	if s == nil {
		t.Fatal("Store 不应为空")
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat 目录失败: %v", err)
	}
	if info.Mode().Perm() != dirPerm {
		t.Fatalf("目录权限 = %o, 期望 %o", info.Mode().Perm(), dirPerm)
	}
	finfo, err := os.Stat(filepath.Join(dir, fileName))
	if err != nil {
		t.Fatalf("数据文件未创建: %v", err)
	}
	if finfo.Mode().Perm() != filePerm {
		t.Fatalf("文件权限 = %o, 期望 %o", finfo.Mode().Perm(), filePerm)
	}
}

// TestOpenErrors 验证 Open 的各类错误路径。
func TestOpenErrors(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Fatal("空目录应报错")
	}
	filePath := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), filePerm); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	if _, err := Open(filePath); err == nil {
		t.Fatal("目录为文件时应报错")
	}
	dir := t.TempDir()
	writeDataFile(t, dir, "{bad json")
	if _, err := Open(dir); err == nil {
		t.Fatal("损坏 JSON 应报错")
	}
}

// TestOpenOversizedFile 验证超大文件被拒绝。
func TestOpenOversizedFile(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, fileName))
	if err != nil {
		t.Fatalf("创建文件失败: %v", err)
	}
	if err := f.Truncate(maxFileSize + 1); err != nil {
		t.Fatalf("截断文件失败: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("关闭文件失败: %v", err)
	}
	if _, err := Open(dir); err == nil {
		t.Fatal("超过 8 MiB 应报错")
	}
}

// TestOpenInvalidStoredData 验证落盘数据校验。
func TestOpenInvalidStoredData(t *testing.T) {
	cases := []string{
		`{"artifacts":[{"value":1}]}`,
		`{"artifacts":[{"name":"a","value":bad}]}`,
		`{"artifacts":[{"name":"a"},{"name":"a"}]}`,
		`{"settings":{"k":bad}}`,
		`{"archives":[{"id":"","kind":"k","name":"n","archivedAt":"t","item":1}]}`,
		`{"archives":[{"id":"1","kind":"k","name":"n","archivedAt":"","item":1}]}`,
		`{"archives":[{"id":"1","kind":"","name":"n","archivedAt":"t","item":1}]}`,
		`{"archives":[{"id":"1","kind":"k","name":"","archivedAt":"t","item":1}]}`,
		`{"archives":[{"id":"1","kind":"k","name":"n","archivedAt":"t","item":bad}]}`,
		`{"archives":[{"id":"1","kind":"k","name":"n","archivedAt":"t","item":1},{"id":"1","kind":"k","name":"n","archivedAt":"t","item":1}]}`,
	}
	for _, c := range cases {
		dir := t.TempDir()
		writeDataFile(t, dir, c)
		if _, err := Open(dir); err == nil {
			t.Fatalf("非法数据应报错: %s", c)
		}
	}
}

// TestOpenEmptyObject 验证空对象被规范化为空集合。
func TestOpenEmptyObject(t *testing.T) {
	dir := t.TempDir()
	writeDataFile(t, dir, "{}")
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	if len(s.Artifacts()) != 0 || len(s.Settings()) != 0 || len(s.Archives()) != 0 {
		t.Fatal("空对象应得到空集合")
	}
}

// TestValidName 验证名称校验规则。
func TestValidName(t *testing.T) {
	if validName("") || validName(strings.Repeat("a", 257)) || validName("a"+string(rune(10))+"b") || validName("a"+string(rune(127))+"b") {
		t.Fatal("非法名称应被拒绝")
	}
	if !validName("a") || !validName(strings.Repeat("a", 256)) || !validName("中文 名称") {
		t.Fatal("合法名称应被接受")
	}
}

// TestParseName 验证名称解析错误。
func TestParseName(t *testing.T) {
	if _, err := parseName(nil); err == nil {
		t.Fatal("空值应报错")
	}
	if _, err := parseName(raw("123")); err == nil {
		t.Fatal("非字符串应报错")
	}
	if _, err := parseName(raw(`""`)); err == nil {
		t.Fatal("空字符串应报错")
	}
	if n, err := parseName(raw(`"ok"`)); err != nil || n != "ok" {
		t.Fatalf("合法名称解析失败: %v", err)
	}
}

// TestCreateAndGetArtifact 验证产物新增、查询及副本隔离。
func TestCreateAndGetArtifact(t *testing.T) {
	s, dir := newTestStore(t)
	a := artifact("a", "1")
	if err := s.CreateArtifact(a); err != nil {
		t.Fatalf("CreateArtifact 失败: %v", err)
	}
	if err := s.CreateArtifact(a); err == nil {
		t.Fatal("重复名称应报错")
	}
	if err := s.CreateArtifact(nil); err == nil {
		t.Fatal("nil 产物应报错")
	}
	if err := s.CreateArtifact(Artifact{"name": raw(`"a"`), "bad": nil}); err == nil {
		t.Fatal("无效字段应报错")
	}
	got, ok := s.GetArtifact("a")
	if !ok || string(got["value"]) != "1" {
		t.Fatal("GetArtifact 结果错误")
	}
	got["value"][0] = '9'
	again, _ := s.GetArtifact("a")
	if string(again["value"]) != "1" {
		t.Fatal("返回值修改不应影响存储")
	}
	if _, ok := s.GetArtifact("missing"); ok {
		t.Fatal("不存在的产物不应找到")
	}
	list := s.Artifacts()
	if len(list) != 1 {
		t.Fatalf("产物数量 = %d", len(list))
	}
	list[0]["value"][0] = '8'
	if got2, _ := s.GetArtifact("a"); string(got2["value"]) != "1" {
		t.Fatal("列表修改不应影响存储")
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("重新打开失败: %v", err)
	}
	if got3, ok := reopened.GetArtifact("a"); !ok || string(got3["value"]) != "1" {
		t.Fatal("重新加载后数据不一致")
	}
}

// TestArtifactSizeLimit 验证写入超过 8 MiB 时失败且不改变状态。
func TestArtifactSizeLimit(t *testing.T) {
	s, _ := newTestStore(t)
	big := `"` + strings.Repeat("a", maxFileSize+1024) + `"`
	a := Artifact{"name": raw(`"big"`), "value": raw(big)}
	if err := s.CreateArtifact(a); err == nil {
		t.Fatal("超过 8 MiB 应报错")
	}
	if len(s.Artifacts()) != 0 {
		t.Fatal("失败写入不应改变状态")
	}
}

// TestReplaceArtifacts 验证整体替换及校验。
func TestReplaceArtifacts(t *testing.T) {
	s, _ := newTestStore(t)
	if err := s.ReplaceArtifacts([]Artifact{artifact("a", "1"), artifact("b", "2")}); err != nil {
		t.Fatalf("ReplaceArtifacts 失败: %v", err)
	}
	if len(s.Artifacts()) != 2 {
		t.Fatal("替换后数量错误")
	}
	if err := s.ReplaceArtifacts([]Artifact{artifact("a", "1"), artifact("a", "2")}); err == nil {
		t.Fatal("重复名称应报错")
	}
	if err := s.ReplaceArtifacts([]Artifact{{"name": raw(`"a"`), "bad": nil}}); err == nil {
		t.Fatal("无效产物应报错")
	}
	if err := s.ReplaceArtifacts(nil); err != nil {
		t.Fatalf("空列表替换失败: %v", err)
	}
	if len(s.Artifacts()) != 0 {
		t.Fatal("空列表替换后应为空")
	}
}

// TestPatchArtifact 验证产物补丁合并及错误。
func TestPatchArtifact(t *testing.T) {
	s, _ := newTestStore(t)
	if err := s.CreateArtifact(Artifact{"name": raw(`"a"`), "value": raw("1")}); err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	got, err := s.PatchArtifact("a", raw(`{"value":2,"extra":true}`))
	if err != nil {
		t.Fatalf("PatchArtifact 失败: %v", err)
	}
	if string(got["value"]) != "2" || string(got["extra"]) != "true" {
		t.Fatal("补丁未正确合并")
	}
	got["value"][0] = '9'
	if again, _ := s.GetArtifact("a"); string(again["value"]) != "2" {
		t.Fatal("补丁返回值修改不应影响存储")
	}
	if _, err := s.PatchArtifact("a", raw(`{"name":"a"}`)); err != nil {
		t.Fatalf("同名 name 应允许: %v", err)
	}
	if _, err := s.PatchArtifact("a", raw(`{"name":"b"}`)); err == nil {
		t.Fatal("改名应报错")
	}
	if _, err := s.PatchArtifact("a", raw(`{"name":123}`)); err == nil {
		t.Fatal("非法 name 应报错")
	}
	if _, err := s.PatchArtifact("", raw(`{}`)); err == nil {
		t.Fatal("非法名称应报错")
	}
	if _, err := s.PatchArtifact("a", raw(`null`)); err == nil {
		t.Fatal("非对象补丁应报错")
	}
	if _, err := s.PatchArtifact("a", raw(`{"v":}`)); err == nil {
		t.Fatal("无效 JSON 补丁应报错")
	}
	if _, err := s.PatchArtifact("missing", raw(`{}`)); err == nil {
		t.Fatal("不存在产物应报错")
	}
}

// TestDeleteArtifact 验证产物删除。
func TestDeleteArtifact(t *testing.T) {
	s, _ := newTestStore(t)
	if err := s.DeleteArtifact(""); err == nil {
		t.Fatal("非法名称应报错")
	}
	if err := s.DeleteArtifact("missing"); err == nil {
		t.Fatal("不存在应报错")
	}
	if err := s.CreateArtifact(artifact("a", "1")); err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if err := s.DeleteArtifact("a"); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if _, ok := s.GetArtifact("a"); ok {
		t.Fatal("删除后仍可查询")
	}
}

// TestSettings 验证设置读取和补丁。
func TestSettings(t *testing.T) {
	s, dir := newTestStore(t)
	if len(s.Settings()) != 0 {
		t.Fatal("初始设置应为空")
	}
	if _, err := s.PatchSettings(map[string]json.RawMessage{"bad": nil}); err == nil {
		t.Fatal("无效设置值应报错")
	}
	out, err := s.PatchSettings(map[string]json.RawMessage{"k": raw("1")})
	if err != nil || string(out["k"]) != "1" {
		t.Fatalf("PatchSettings 失败: %v", err)
	}
	out["k"][0] = '9'
	if got := s.Settings(); string(got["k"]) != "1" {
		t.Fatal("返回值修改不应影响存储")
	}
	got := s.Settings()
	got["k"][0] = '8'
	if got2 := s.Settings(); string(got2["k"]) != "1" {
		t.Fatal("Settings 修改不应影响存储")
	}
	if _, err := s.PatchSettings(map[string]json.RawMessage{"k2": raw(`{"x":1}`)}); err != nil {
		t.Fatalf("二次补丁失败: %v", err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("重新打开失败: %v", err)
	}
	if len(reopened.Settings()) != 2 {
		t.Fatal("重新加载后设置不一致")
	}
}

// TestArchives 验证归档增删查及校验。
func TestArchives(t *testing.T) {
	s, dir := newTestStore(t)
	if len(s.Archives()) != 0 {
		t.Fatal("初始归档应为空")
	}
	if _, err := s.AddArchive("", "n", raw("1")); err == nil {
		t.Fatal("非法 kind 应报错")
	}
	if _, err := s.AddArchive("k", "", raw("1")); err == nil {
		t.Fatal("非法 name 应报错")
	}
	if _, err := s.AddArchive("k", "n", nil); err == nil {
		t.Fatal("非法 item 应报错")
	}
	a, err := s.AddArchive("k", "n", raw(`{"x":1}`))
	if err != nil {
		t.Fatalf("AddArchive 失败: %v", err)
	}
	if a.ID == "" || a.Kind != "k" || a.Name != "n" || a.ArchivedAt == "" {
		t.Fatalf("归档字段错误: %+v", a)
	}
	a.Item[0] = '9'
	got, ok := s.GetArchive(a.ID)
	if !ok || string(got.Item) != `{"x":1}` {
		t.Fatal("GetArchive 结果错误或副本隔离失效")
	}
	if _, ok := s.GetArchive("missing"); ok {
		t.Fatal("不存在归档不应找到")
	}
	list := s.Archives()
	list[0].Item[0] = '8'
	if got2, _ := s.GetArchive(a.ID); string(got2.Item) != `{"x":1}` {
		t.Fatal("Archives 修改不应影响存储")
	}
	if err := s.DeleteArchive("missing"); err == nil {
		t.Fatal("删除不存在归档应报错")
	}
	if err := s.DeleteArchive(a.ID); err != nil {
		t.Fatalf("DeleteArchive 失败: %v", err)
	}
	if _, ok := s.GetArchive(a.ID); ok {
		t.Fatal("删除后仍可查询")
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("重新打开失败: %v", err)
	}
	if len(reopened.Archives()) != 0 {
		t.Fatal("重新加载后归档不一致")
	}
}

// TestWriteHelpers 验证底层写入辅助函数的错误处理。
func TestWriteHelpers(t *testing.T) {
	if err := writeAtomic(filepath.Join(t.TempDir(), "missing", "x.json"), []byte("{}")); err == nil {
		t.Fatal("不存在的目录应写入失败")
	}
	f, err := os.CreateTemp(t.TempDir(), "closed-*")
	if err != nil {
		t.Fatalf("创建临时文件失败: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}
	if err := writeTemp(f, []byte("x")); err == nil {
		t.Fatal("已关闭文件应写入失败")
	}
}

// TestConcurrentAccess 验证并发读写安全。
func TestConcurrentAccess(t *testing.T) {
	s, _ := newTestStore(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			name := string(rune('a' + idx))
			_ = s.CreateArtifact(artifact(name, "1"))
			_, _ = s.PatchArtifact(name, raw(`{"value":2}`))
			_, _ = s.GetArtifact(name)
			_ = s.Artifacts()
			_, _ = s.PatchSettings(map[string]json.RawMessage{name: raw("1")})
			_ = s.Settings()
			a, err := s.AddArchive("k", name, raw("1"))
			if err == nil {
				_, _ = s.GetArchive(a.ID)
				_ = s.DeleteArchive(a.ID)
			}
			_ = s.Archives()
		}(i)
	}
	wg.Wait()
	if len(s.Artifacts()) != 8 {
		t.Fatalf("并发后产物数量 = %d", len(s.Artifacts()))
	}
}
