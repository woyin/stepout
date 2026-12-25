package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// layoutWriteFile 创建父目录并写入测试数据文件。
func layoutWriteFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

// layoutReadFile 读取测试数据文件内容用于校验未被改写。
func layoutReadFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

// layoutWriteEmptyMain 写入线上空 main 占位布局，含空扩展与备份状态。
func layoutWriteEmptyMain(t *testing.T, mainDir string) {
	t.Helper()
	for _, sub := range []string{"extras", "permissions", "device-health", "runtime", "collections"} {
		if err := os.MkdirAll(filepath.Join(mainDir, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	layoutWriteFile(t, filepath.Join(mainDir, "extras", "subextras.json"),
		`{"artifacts":[],"settings":{},"archives":[]}`)
	layoutWriteFile(t, filepath.Join(mainDir, "runtime", "backup-state.json"),
		`{"fingerprint":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","snapshot":""}`)
}

// layoutSeedSubstoreOne 在 substore 写入一个订阅资源，作为冲突测试的另一侧数据。
func layoutSeedSubstoreOne(t *testing.T, cfgDir, dataDir string) {
	t.Helper()
	isoSeedManager(t, cfgDir, dataDir, managerTestKey, "layout-sub", "trojan://pass@a.example:443#layout")
}

// TestStoreLayoutRegressionNestedVersionsSingleRootAndRestart 验证仅嵌套版本历史的旧根被选中并保留重启稳定。
func TestStoreLayoutRegressionNestedVersionsSingleRootAndRestart(t *testing.T) {
	cfg := ucConfig(t)
	root := cfg.ManagerDataDir
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	mainDir := filepath.Join(root, "main")
	layoutWriteEmptyMain(t, mainDir)
	versionFile := filepath.Join(mainDir, "versions", "res12345678", "v1.json.gz")
	layoutWriteFile(t, versionFile, "nested-version-payload")
	if !hasBusinessData(mainDir) {
		t.Fatalf("nested versions should be detected as business data")
	}
	resolved, err := resolveBusinessRoot(root)
	if err != nil || resolved != mainDir {
		t.Fatalf("resolved=%s err=%v want main", resolved, err)
	}
	srv := New(cfg)
	if srv.startupErr != nil {
		t.Fatalf("startup err=%v", srv.startupErr)
	}
	if got := layoutReadFile(t, versionFile); got != "nested-version-payload" {
		t.Fatalf("version file changed=%q", got)
	}
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	srv2 := New(cfg)
	if srv2.startupErr != nil {
		t.Fatalf("restart startup err=%v", srv2.startupErr)
	}
	_ = srv2.Shutdown(context.Background())
	if got := layoutReadFile(t, versionFile); got != "nested-version-payload" {
		t.Fatalf("version file after restart=%q", got)
	}
}

// TestStoreLayoutRegressionNestedVersionsConflict 验证仅嵌套版本历史与另一侧资源冲突时拒绝启动且不改文件。
func TestStoreLayoutRegressionNestedVersionsConflict(t *testing.T) {
	cfg := ucConfig(t)
	root := cfg.ManagerDataDir
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	mainDir := filepath.Join(root, "main")
	layoutWriteEmptyMain(t, mainDir)
	versionFile := filepath.Join(mainDir, "versions", "res87654321", "v2.json.gz")
	layoutWriteFile(t, versionFile, "conflict-version")
	subDir := filepath.Join(root, "substore")
	layoutSeedSubstoreOne(t, root, subDir)
	subBefore := isoActiveDocs(t, subDir)
	srv := New(cfg)
	if srv.startupErr == nil || !strings.Contains(srv.startupErr.Error(), "multiple management roots") {
		if srv.management != nil {
			_ = srv.Shutdown(context.Background())
		}
		t.Fatalf("conflict startup err=%v", srv.startupErr)
	}
	if got := layoutReadFile(t, versionFile); got != "conflict-version" {
		t.Fatalf("version file changed after conflict=%q", got)
	}
	if got := isoActiveDocs(t, subDir); got != subBefore {
		t.Fatalf("substore docs changed after conflict=%d want %d", got, subBefore)
	}
	if got := layoutReadFile(t, filepath.Join(mainDir, "extras", "subextras.json")); got != `{"artifacts":[],"settings":{},"archives":[]}` {
		t.Fatalf("empty extras changed=%q", got)
	}
}

// TestStoreLayoutRegressionOversizeExtrasSingleAndConflict 验证超过 256 KiB 合法扩展数据被识别并保护冲突。
func TestStoreLayoutRegressionOversizeExtrasSingleAndConflict(t *testing.T) {
	cfg := ucConfig(t)
	root := cfg.ManagerDataDir
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	mainDir := filepath.Join(root, "main")
	layoutWriteEmptyMain(t, mainDir)
	big := strings.Repeat("x", 300<<10)
	extras := `{"artifacts":[],"settings":{"blob":"` + big + `"},"archives":[]}`
	extrasFile := filepath.Join(mainDir, "extras", "subextras.json")
	layoutWriteFile(t, extrasFile, extras)
	if !hasBusinessData(mainDir) {
		t.Fatalf("oversize extras should be detected as business data")
	}
	resolved, err := resolveBusinessRoot(root)
	if err != nil || resolved != mainDir {
		t.Fatalf("resolved=%s err=%v want main", resolved, err)
	}
	srv := New(cfg)
	if srv.startupErr != nil {
		t.Fatalf("startup err=%v", srv.startupErr)
	}
	_ = srv.Shutdown(context.Background())
	if got := layoutReadFile(t, extrasFile); got != extras {
		t.Fatalf("oversize extras changed after startup")
	}
	subDir := filepath.Join(root, "substore")
	layoutSeedSubstoreOne(t, root, subDir)
	srv2 := New(cfg)
	if srv2.startupErr == nil || !strings.Contains(srv2.startupErr.Error(), "multiple management roots") {
		if srv2.management != nil {
			_ = srv2.Shutdown(context.Background())
		}
		t.Fatalf("conflict startup err=%v", srv2.startupErr)
	}
	if got := layoutReadFile(t, extrasFile); got != extras {
		t.Fatalf("oversize extras changed after conflict")
	}
}

// layoutBuildGrants 构造超过 256 KiB 且字段合法的授权 JSON。
func layoutBuildGrants() string {
	var b strings.Builder
	b.WriteString(`{"version":1,"grants":[`)
	device := strings.Repeat("d", 120)
	for i := 0; i < 1100; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"kind":"sub","name":"layout-sub","digest":"%064x","id":"layout-id-%06d","count":0,"used":0,"expires":0,"deviceName":"%s"}`,
			i+1, i, device)
	}
	b.WriteString(`]}`)
	return b.String()
}

// TestStoreLayoutRegressionOversizeGrantsAndDevices 验证超过 256 KiB 合法授权/设备记录被识别且启动保留。
func TestStoreLayoutRegressionOversizeGrantsAndDevices(t *testing.T) {
	cfg := ucConfig(t)
	root := cfg.ManagerDataDir
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	mainDir := filepath.Join(root, "main")
	layoutWriteEmptyMain(t, mainDir)
	grants := layoutBuildGrants()
	if len(grants) <= 256<<10 {
		t.Fatalf("test grants too small=%d", len(grants))
	}
	grantsFile := filepath.Join(mainDir, "permissions", "grants.json")
	layoutWriteFile(t, grantsFile, grants)
	if !hasBusinessData(mainDir) {
		t.Fatalf("oversize grants should be detected as business data")
	}
	resolved, err := resolveBusinessRoot(root)
	if err != nil || resolved != mainDir {
		t.Fatalf("resolved=%s err=%v want main", resolved, err)
	}
	srv := New(cfg)
	if srv.startupErr != nil {
		t.Fatalf("startup err=%v", srv.startupErr)
	}
	_ = srv.Shutdown(context.Background())
	if got := layoutReadFile(t, grantsFile); got != grants {
		t.Fatalf("oversize grants changed after startup")
	}
	deviceDir := filepath.Join(mainDir, "device-health")
	os.Remove(grantsFile)
	devices := `{"version":1,"devices":[{"id":"dev-1","name":"` + strings.Repeat("n", 120) + `","blob":"` + strings.Repeat("z", 300<<10) + `"}]}`
	layoutWriteFile(t, filepath.Join(deviceDir, "devices.json"), devices)
	if !hasBusinessData(mainDir) {
		t.Fatalf("oversize devices should be detected as business data")
	}
	subDir := filepath.Join(root, "substore")
	layoutSeedSubstoreOne(t, root, subDir)
	srv2 := New(cfg)
	if srv2.startupErr == nil || !strings.Contains(srv2.startupErr.Error(), "multiple management roots") {
		if srv2.management != nil {
			_ = srv2.Shutdown(context.Background())
		}
		t.Fatalf("conflict startup err=%v", srv2.startupErr)
	}
}

// TestStoreLayoutRegressionMalformedAndSymlink 验证畸形文件保守判为有数据且软链不被跟随。
func TestStoreLayoutRegressionMalformedAndSymlink(t *testing.T) {
	root := t.TempDir()
	mainDir := filepath.Join(root, "main")
	layoutWriteEmptyMain(t, mainDir)
	layoutWriteFile(t, filepath.Join(mainDir, "extras", "subextras.json"), `{"artifacts":[]`)
	if !hasBusinessData(mainDir) {
		t.Fatalf("malformed extras should conservatively count as business data")
	}
	layoutWriteFile(t, filepath.Join(mainDir, "extras", "subextras.json"),
		`{"artifacts":[],"settings":{},"archives":[]}`)
	subDir := filepath.Join(root, "substore")
	layoutWriteFile(t, filepath.Join(subDir, "real-version.json.gz"), "sub-version")
	if err := os.MkdirAll(filepath.Join(mainDir, "versions"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(subDir, "real-version.json.gz"),
		filepath.Join(mainDir, "versions", "linked.json.gz")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(subDir, filepath.Join(mainDir, "backups")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(mainDir, "collections")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(subDir, "linked-dir"), filepath.Join(mainDir, "collections")); err != nil {
		t.Fatal(err)
	}
	if hasBusinessData(mainDir) {
		t.Fatalf("symlink entries must not be followed as business data")
	}
	resolved, err := resolveBusinessRoot(root)
	if err != nil || resolved != subDir {
		t.Fatalf("resolved=%s err=%v want substore", resolved, err)
	}
}

// TestStoreLayoutRegressionOnlineV8LayoutRestart 模拟线上 main 空占位 + substore 8/5/7 并验证重启稳定。
func TestStoreLayoutRegressionOnlineV8LayoutRestart(t *testing.T) {
	cfg := ucConfig(t)
	root := cfg.ManagerDataDir
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	layoutWriteFile(t, filepath.Join(root, "stepout-sessions.json"), `{"version":1,"sessions":[]}`)
	mainDir := filepath.Join(root, "main")
	layoutWriteEmptyMain(t, mainDir)
	mainBefore := layoutReadFile(t, filepath.Join(mainDir, "extras", "subextras.json"))
	seed := ucSeedLegacySubstore(t, cfg)
	resolved, err := resolveBusinessRoot(root)
	if err != nil || resolved != filepath.Join(root, "substore") {
		t.Fatalf("resolved=%s err=%v want substore", resolved, err)
	}
	ts, stop := ucStartServer(t, cfg)
	ucCheckDefaultStudioLists(t, ts, seed)
	stop()
	ts2, stop2 := ucStartServer(t, cfg)
	defer stop2()
	ucCheckDefaultStudioLists(t, ts2, seed)
	if got := layoutReadFile(t, filepath.Join(mainDir, "extras", "subextras.json")); got != mainBefore {
		t.Fatalf("empty main extras changed=%q", got)
	}
	if got := layoutReadFile(t, filepath.Join(mainDir, "runtime", "backup-state.json")); !strings.Contains(got, "fingerprint") {
		t.Fatalf("backup-state missing or changed=%q", got)
	}
}
