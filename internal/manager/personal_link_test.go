package manager

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// personalLinkTestDir 返回个人凭据目录下的合成测试子目录。
func personalLinkTestDir(dataDir string) string {
	return filepath.Join(dataDir, personalLinkDirName)
}

// personalLinkTestID 生成 32 位小写十六进制合成订阅 ID。
func personalLinkTestID(ch byte) string {
	return strings.Repeat(string(ch), 32)
}

// personalLinkTestOpen 打开合成数据目录上的个人凭据存储。
func personalLinkTestOpen(t *testing.T, dir string) *PersonalLinks {
	t.Helper()
	s, err := OpenPersonalLinks(dir)
	if err != nil {
		t.Fatalf("open personal links: %v", err)
	}
	return s
}

// personalLinkTestEnsureSub 获取订阅个人链接并断言成功。
func personalLinkTestEnsureSub(t *testing.T, s *PersonalLinks, id string) PersonalLink {
	t.Helper()
	link, err := s.EnsureSubscription(id)
	if err != nil {
		t.Fatalf("ensure subscription link: %v", err)
	}
	return link
}

// personalLinkTestEnsureCol 获取组合个人链接并断言成功。
func personalLinkTestEnsureCol(t *testing.T, s *PersonalLinks, name string) PersonalLink {
	t.Helper()
	link, err := s.EnsureCollection(name)
	if err != nil {
		t.Fatalf("ensure collection link: %v", err)
	}
	return link
}

// personalLinkTestReadFile 读取并解码持久化文件，供篡改与断言使用。
func personalLinkTestReadFile(t *testing.T, dataDir string) personalLinkFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(personalLinkTestDir(dataDir), personalLinkFileName))
	if err != nil {
		t.Fatalf("read links file: %v", err)
	}
	var file personalLinkFile
	if err = json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("decode links file: %v", err)
	}
	return file
}

// personalLinkTestWriteFile 将篡改后的结构写回合成数据目录。
func personalLinkTestWriteFile(t *testing.T, dataDir string, file personalLinkFile) {
	t.Helper()
	raw, err := json.Marshal(file)
	if err != nil {
		t.Fatalf("encode links file: %v", err)
	}
	path := filepath.Join(personalLinkTestDir(dataDir), personalLinkFileName)
	if err = os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write links file: %v", err)
	}
	if err = os.Chmod(path, 0o600); err != nil {
		t.Fatalf("chmod links file: %v", err)
	}
}

// personalLinkTestAssertPath 校验个人链接地址不含名称与密钥且形状固定。
func personalLinkTestAssertPath(t *testing.T, link PersonalLink) {
	t.Helper()
	wantPrefix := "/share/p/" + link.OpaqueID + "/" + link.Token
	if link.Path != wantPrefix {
		t.Fatalf("path = %q, want %q", link.Path, wantPrefix)
	}
	if !personalLinkOpaqueID.MatchString(link.OpaqueID) || !personalLinkTokenValue.MatchString(link.Token) {
		t.Fatalf("unexpected opaque/token shape: %q %q", link.OpaqueID, link.Token)
	}
	if strings.Contains(link.Path, "?") || strings.Contains(link.Path, "target=") {
		t.Fatalf("base path must not carry query: %q", link.Path)
	}
}

// TestPersonalLinkLazyEnsureRestartIsolation 覆盖按需创建、重复获取、重启复用与资源隔离。
func TestPersonalLinkLazyEnsureRestartIsolation(t *testing.T) {
	dataDir := t.TempDir()
	legacy := filepath.Join(dataDir, "legacy-resource.json")
	legacyBody := []byte("{\"id\":\"synthetic\",\"spec\":{\"name\":\"syn\"}}")
	if err := os.WriteFile(legacy, legacyBody, 0o600); err != nil {
		t.Fatal(err)
	}
	s := personalLinkTestOpen(t, dataDir)
	if _, err := os.Stat(personalLinkTestDir(dataDir)); !os.IsNotExist(err) {
		t.Fatalf("directory must not be created before explicit copy: %v", err)
	}
	if _, err := s.Resolve(personalLinkTestID('a')[:22], personalLinkTestID('a')); err == nil {
		t.Fatal("resolve on empty store must fail")
	}
	if _, err := os.Stat(personalLinkTestDir(dataDir)); !os.IsNotExist(err) {
		t.Fatalf("failed resolve must not create directory: %v", err)
	}

	idA, idB := personalLinkTestID('a'), personalLinkTestID('b')
	linkA := personalLinkTestEnsureSub(t, s, idA)
	personalLinkTestAssertPath(t, linkA)
	if linkA.Kind != PersonalLinkKindSub || linkA.Resource != idA {
		t.Fatalf("unexpected binding: %+v", linkA)
	}
	again := personalLinkTestEnsureSub(t, s, idA)
	if again != linkA {
		t.Fatalf("repeated ensure changed link: %+v != %+v", again, linkA)
	}
	linkB := personalLinkTestEnsureSub(t, s, idB)
	if linkB.OpaqueID == linkA.OpaqueID || linkB.Token == linkA.Token || linkB.Path == linkA.Path {
		t.Fatal("different resources must receive independent opaque ID and token")
	}

	personalLinkTestAssertPrivateStorage(t, dataDir, linkA.Token)
	if got, err := os.ReadFile(legacy); err != nil || !bytes.Equal(got, legacyBody) {
		t.Fatalf("existing business data changed: %q %v", got, err)
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("unexpected files created in data dir: %v", entries)
	}

	reopened := personalLinkTestOpen(t, dataDir)
	restarted := personalLinkTestEnsureSub(t, reopened, idA)
	if restarted != linkA {
		t.Fatalf("link changed after restart: %+v != %+v", restarted, linkA)
	}
	binding, err := reopened.Resolve(linkA.OpaqueID, linkA.Token)
	if err != nil {
		t.Fatalf("resolve after restart: %v", err)
	}
	if binding.Kind != PersonalLinkKindSub || binding.Resource != idA || binding.Incarnation != "" {
		t.Fatalf("unexpected subscription binding: %+v", binding)
	}
	if bindingB, errB := reopened.Resolve(linkB.OpaqueID, linkB.Token); errB != nil || bindingB.Resource != idB {
		t.Fatalf("resolve second resource: %+v %v", bindingB, errB)
	}
}

// personalLinkTestAssertPrivateStorage 验证目录 0700、密钥与文件 0600 且无明文令牌落盘。
func personalLinkTestAssertPrivateStorage(t *testing.T, dataDir, token string) {
	t.Helper()
	dir := personalLinkTestDir(dataDir)
	dirInfo, err := os.Stat(dir)
	if err != nil || dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("storage dir mode = %v err=%v", dirInfo.Mode().Perm(), err)
	}
	for _, name := range []string{personalLinkKeyFileName, personalLinkFileName} {
		path := filepath.Join(dir, name)
		info, statErr := os.Lstat(path)
		if statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %v err=%v", name, info.Mode(), statErr)
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read %s: %v", name, readErr)
		}
		if bytes.Contains(raw, []byte(token)) {
			t.Fatalf("%s leaked plaintext token", name)
		}
	}
	keyInfo, err := os.Stat(filepath.Join(dir, personalLinkKeyFileName))
	if err != nil || keyInfo.Size() != 32 {
		t.Fatalf("key file size = %d err=%v", keyInfo.Size(), err)
	}
}

// TestPersonalLinkResolveRejectsWrongCredentials 覆盖错令牌、错地址、格式错误与统一拒绝语义。
func TestPersonalLinkResolveRejectsWrongCredentials(t *testing.T) {
	dataDir := t.TempDir()
	s := personalLinkTestOpen(t, dataDir)
	linkA := personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
	linkB := personalLinkTestEnsureSub(t, s, personalLinkTestID('b'))

	cases := []struct {
		name    string
		opaque  string
		token   string
		wantErr error
	}{
		{"wrong token for opaque", linkA.OpaqueID, linkB.Token, ErrPersonalLinkInvalid},
		{"wrong opaque for token", linkB.OpaqueID, linkA.Token, ErrPersonalLinkInvalid},
		{"malformed token", linkA.OpaqueID, "short", ErrPersonalLinkInvalid},
		{"malformed opaque", "bad id", linkA.Token, ErrPersonalLinkInvalid},
		{"empty credentials", "", "", ErrPersonalLinkInvalid},
		{"unknown opaque", strings.Repeat("Z", 22), linkA.Token, ErrPersonalLinkNotFound},
	}
	for _, tc := range cases {
		_, err := s.Resolve(tc.opaque, tc.token)
		if !errors.Is(err, tc.wantErr) {
			t.Fatalf("%s: err = %v, want %v", tc.name, err, tc.wantErr)
		}
		if err != nil && ((tc.token != "" && strings.Contains(err.Error(), tc.token)) || (tc.opaque != "" && strings.Contains(err.Error(), tc.opaque))) {
			t.Fatalf("%s: error leaked credential: %v", tc.name, err)
		}
	}
	if _, err := s.EnsureSubscription("not-a-valid-id"); !errors.Is(err, ErrPersonalLinkInput) {
		t.Fatalf("invalid subscription id err = %v", err)
	}
	if _, err := s.EnsureSubscription(personalLinkTestID('A')); !errors.Is(err, ErrPersonalLinkInput) {
		t.Fatalf("uppercase subscription id err = %v", err)
	}
}

// TestPersonalLinkFailClosedStorage 覆盖密钥缺失/损坏、权限放宽、文件损坏、篡改与符号链接。
func TestPersonalLinkFailClosedStorage(t *testing.T) {
	t.Run("missing key with existing records", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		_ = personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
		if err := os.Remove(filepath.Join(personalLinkTestDir(dataDir), personalLinkKeyFileName)); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("open without key err = %v", err)
		}
		if _, err := s.EnsureSubscription(personalLinkTestID('a')); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("ensure without key err = %v", err)
		}
	})
	t.Run("insecure permissions", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		_ = personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
		keyPath := filepath.Join(personalLinkTestDir(dataDir), personalLinkKeyFileName)
		if err := os.Chmod(keyPath, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("open with loose key mode err = %v", err)
		}
		if err := os.Chmod(keyPath, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(personalLinkTestDir(dataDir), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("open with loose dir mode err = %v", err)
		}
	})
	t.Run("corrupt links file", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		_ = personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
		path := filepath.Join(personalLinkTestDir(dataDir), personalLinkFileName)
		if err := os.WriteFile(path, []byte("{not-json"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("open corrupt links err = %v", err)
		}
		if _, err := s.EnsureSubscription(personalLinkTestID('a')); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("ensure corrupt links err = %v", err)
		}
	})
	t.Run("unknown field and bad version", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		_ = personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
		path := filepath.Join(personalLinkTestDir(dataDir), personalLinkFileName)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		extra := bytes.Replace(raw, []byte("{"), []byte("{\"unknown\":true,"), 1)
		if err = os.WriteFile(path, extra, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err = OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("open unknown field err = %v", err)
		}
		file := personalLinkTestReadFile(t, dataDir)
		file.Version = 2
		personalLinkTestWriteFile(t, dataDir, file)
		if _, err = OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("open bad version err = %v", err)
		}
	})
	t.Run("sealed token tamper and resource swap", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		linkA := personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
		file := personalLinkTestReadFile(t, dataDir)
		if len(file.Links) != 1 {
			t.Fatalf("links = %d", len(file.Links))
		}
		file.Links[0].Resource = personalLinkTestID('b')
		personalLinkTestWriteFile(t, dataDir, file)
		if _, err := s.Resolve(linkA.OpaqueID, linkA.Token); !errors.Is(err, ErrPersonalLinkInvalid) {
			t.Fatalf("resolve after resource swap err = %v", err)
		}
		if _, err := s.EnsureSubscription(personalLinkTestID('b')); err == nil {
			t.Fatal("ensure after resource swap must fail closed")
		}
		if _, err := s.Rotate(PersonalLinkKindSub, personalLinkTestID('b')); err == nil {
			t.Fatal("rotate after resource swap must fail closed")
		}
	})
	t.Run("sealed tokens swapped between records", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		linkA := personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
		linkB := personalLinkTestEnsureSub(t, s, personalLinkTestID('b'))
		file := personalLinkTestReadFile(t, dataDir)
		if len(file.Links) != 2 {
			t.Fatalf("links = %d", len(file.Links))
		}
		file.Links[0].SealedToken, file.Links[1].SealedToken = file.Links[1].SealedToken, file.Links[0].SealedToken
		personalLinkTestWriteFile(t, dataDir, file)
		if _, err := s.Resolve(linkA.OpaqueID, linkA.Token); !errors.Is(err, ErrPersonalLinkInvalid) {
			t.Fatalf("resolve swapped token err = %v", err)
		}
		if _, err := s.Resolve(linkB.OpaqueID, linkB.Token); !errors.Is(err, ErrPersonalLinkInvalid) {
			t.Fatalf("resolve swapped token B err = %v", err)
		}
	})
	t.Run("symlink and oversize", func(t *testing.T) {
		dataDir := t.TempDir()
		target := t.TempDir()
		if err := os.Symlink(target, personalLinkTestDir(dataDir)); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("open symlink dir err = %v", err)
		}
		oversizeDir := t.TempDir()
		if err := os.Mkdir(personalLinkTestDir(oversizeDir), 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(personalLinkTestDir(oversizeDir), personalLinkFileName)
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Chmod(0o600); err != nil {
			t.Fatal(err)
		}
		if err = f.Truncate(personalLinkMaxFileBytes + 1); err != nil {
			t.Fatal(err)
		}
		f.Close()
		if _, err = OpenPersonalLinks(oversizeDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("open oversize links err = %v", err)
		}
	})
	t.Run("key corruption and symlinked links", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		_ = personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
		dir := personalLinkTestDir(dataDir)
		if err := os.WriteFile(filepath.Join(dir, personalLinkKeyFileName), []byte("short"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("open corrupt key err = %v", err)
		}
		if err := os.Remove(filepath.Join(dir, personalLinkKeyFileName)); err != nil {
			t.Fatal(err)
		}
		linksPath := filepath.Join(dir, personalLinkFileName)
		realPath := filepath.Join(dir, "real-links.json")
		if err := os.Rename(linksPath, realPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realPath, linksPath); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("open symlink links err = %v", err)
		}
	})
}

// TestPersonalLinkStructuralValidation 覆盖组合身份不一致、重复记录与非法密文编码。
func TestPersonalLinkStructuralValidation(t *testing.T) {
	invalidOpaque := strings.Repeat("Z", 22)
	t.Run("collection identity mismatch", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		_ = personalLinkTestEnsureCol(t, s, "合成组合-校验")
		file := personalLinkTestReadFile(t, dataDir)
		file.Collections["合成组合-校验"] = invalidOpaque
		personalLinkTestWriteFile(t, dataDir, file)
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("mismatched collection map err = %v", err)
		}
	})
	t.Run("collection record missing map entry", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		_ = personalLinkTestEnsureCol(t, s, "合成组合-校验")
		file := personalLinkTestReadFile(t, dataDir)
		file.Collections = map[string]string{}
		personalLinkTestWriteFile(t, dataDir, file)
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("missing collection incarnation err = %v", err)
		}
	})
	t.Run("subscription carrying incarnation", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		_ = personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
		file := personalLinkTestReadFile(t, dataDir)
		file.Links[0].Incarnation = invalidOpaque
		personalLinkTestWriteFile(t, dataDir, file)
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("subscription incarnation err = %v", err)
		}
	})
	t.Run("duplicate opaque and binding", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		_ = personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
		_ = personalLinkTestEnsureSub(t, s, personalLinkTestID('b'))
		original := personalLinkTestReadFile(t, dataDir)
		dupOpaque := original
		dupOpaque.Links = append([]personalLinkRecord(nil), original.Links...)
		dupOpaque.Links[1].OpaqueID = dupOpaque.Links[0].OpaqueID
		personalLinkTestWriteFile(t, dataDir, dupOpaque)
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("duplicate opaque err = %v", err)
		}
		dupBinding := original
		dupBinding.Links = append([]personalLinkRecord(nil), original.Links...)
		dupBinding.Links[1].Resource = dupBinding.Links[0].Resource
		personalLinkTestWriteFile(t, dataDir, dupBinding)
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("duplicate binding err = %v", err)
		}
	})
	t.Run("bad sealed token and multi document", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		_ = personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
		original := personalLinkTestReadFile(t, dataDir)
		badToken := original
		badToken.Links = append([]personalLinkRecord(nil), original.Links...)
		badToken.Links[0].SealedToken = "!!!"
		personalLinkTestWriteFile(t, dataDir, badToken)
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("bad sealed token err = %v", err)
		}
		personalLinkTestWriteFile(t, dataDir, original)
		path := filepath.Join(personalLinkTestDir(dataDir), personalLinkFileName)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, append(raw, []byte("{}")...), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err = OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("multi document err = %v", err)
		}
	})
	t.Run("lazy no-op invalidation and missing key resolve", func(t *testing.T) {
		emptyDir := t.TempDir()
		empty := personalLinkTestOpen(t, emptyDir)
		if err := empty.InvalidateAll(); err != nil {
			t.Fatalf("empty invalidate all: %v", err)
		}
		if err := empty.InvalidateResource(PersonalLinkKindCol, "合成组合"); err != nil {
			t.Fatalf("empty invalidate collection: %v", err)
		}
		if err := empty.InvalidateResource(PersonalLinkKindSub, personalLinkTestID('a')); err != nil {
			t.Fatalf("empty invalidate sub: %v", err)
		}
		if _, err := os.Stat(personalLinkTestDir(emptyDir)); !os.IsNotExist(err) {
			t.Fatalf("no-op invalidation created storage: %v", err)
		}
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		link := personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
		if err := os.Remove(filepath.Join(personalLinkTestDir(dataDir), personalLinkKeyFileName)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Resolve(link.OpaqueID, link.Token); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("resolve without key err = %v", err)
		}
	})
	t.Run("symlinked key", func(t *testing.T) {
		dataDir := t.TempDir()
		s := personalLinkTestOpen(t, dataDir)
		_ = personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
		dir := personalLinkTestDir(dataDir)
		keyPath := filepath.Join(dir, personalLinkKeyFileName)
		realPath := filepath.Join(dir, "real-key.bin")
		if err := os.Rename(keyPath, realPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realPath, keyPath); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenPersonalLinks(dataDir); !errors.Is(err, ErrPersonalLinkStorage) {
			t.Fatalf("symlink key err = %v", err)
		}
	})
}

// TestPersonalLinkCollectionLifecycleAndInvalidation 覆盖组合稳定身份、删除重建隔离与生命周期钩子。
func TestPersonalLinkCollectionLifecycleAndInvalidation(t *testing.T) {
	dataDir := t.TempDir()
	s := personalLinkTestOpen(t, dataDir)
	nameA, nameB := "合成组合-甲", "合成组合-乙"
	linkA := personalLinkTestEnsureCol(t, s, nameA)
	personalLinkTestAssertPath(t, linkA)
	if linkA.Kind != PersonalLinkKindCol || linkA.Resource != nameA {
		t.Fatalf("unexpected collection link: %+v", linkA)
	}
	if again := personalLinkTestEnsureCol(t, s, nameA); again != linkA {
		t.Fatalf("repeated collection ensure changed link: %+v != %+v", again, linkA)
	}
	linkB := personalLinkTestEnsureCol(t, s, nameB)
	if linkB.OpaqueID == linkA.OpaqueID || linkB.Token == linkA.Token {
		t.Fatal("distinct collections must get distinct credentials")
	}
	binding, err := s.Resolve(linkA.OpaqueID, linkA.Token)
	if err != nil || binding.Kind != PersonalLinkKindCol || binding.Resource != nameA || binding.Incarnation == "" {
		t.Fatalf("collection resolve = %+v err=%v", binding, err)
	}
	reopened := personalLinkTestOpen(t, dataDir)
	restarted := personalLinkTestEnsureCol(t, reopened, nameA)
	if restarted != linkA {
		t.Fatalf("collection link changed after restart: %+v != %+v", restarted, linkA)
	}
	if bindingAfter, errAfter := reopened.Resolve(linkA.OpaqueID, linkA.Token); errAfter != nil || bindingAfter.Incarnation != binding.Incarnation {
		t.Fatalf("incarnation not stable across restart: %+v %v", bindingAfter, errAfter)
	}

	if err = reopened.InvalidateCollection(nameA); err != nil {
		t.Fatalf("invalidate collection: %v", err)
	}
	if _, err = reopened.Resolve(linkA.OpaqueID, linkA.Token); !errors.Is(err, ErrPersonalLinkNotFound) {
		t.Fatalf("old collection link after invalidation err = %v", err)
	}
	if kept, errKept := reopened.Resolve(linkB.OpaqueID, linkB.Token); errKept != nil || kept.Resource != nameB {
		t.Fatalf("invalidation affected other collection: %+v %v", kept, errKept)
	}
	recreated := personalLinkTestEnsureCol(t, reopened, nameA)
	if recreated.Path == linkA.Path || recreated.OpaqueID == linkA.OpaqueID || recreated.Token == linkA.Token {
		t.Fatal("recreated collection inherited old link")
	}
	newBinding, err := reopened.Resolve(recreated.OpaqueID, recreated.Token)
	if err != nil {
		t.Fatalf("resolve recreated collection: %v", err)
	}
	if newBinding.Incarnation == binding.Incarnation {
		t.Fatal("recreated collection reused old incarnation")
	}
	if err = reopened.InvalidateCollection("不存在组合"); err != nil {
		t.Fatalf("idempotent collection invalidation: %v", err)
	}

	idA, idB := personalLinkTestID('a'), personalLinkTestID('b')
	subLinkA := personalLinkTestEnsureSub(t, reopened, idA)
	subLinkB := personalLinkTestEnsureSub(t, reopened, idB)
	if err = reopened.InvalidateSubscription(idA); err != nil {
		t.Fatalf("invalidate subscription: %v", err)
	}
	if _, err = reopened.Resolve(subLinkA.OpaqueID, subLinkA.Token); !errors.Is(err, ErrPersonalLinkNotFound) {
		t.Fatalf("invalidated subscription link err = %v", err)
	}
	if _, err = reopened.Resolve(subLinkB.OpaqueID, subLinkB.Token); err != nil {
		t.Fatalf("subscription invalidation affected other resource: %v", err)
	}
	if err = reopened.InvalidateAll(); err != nil {
		t.Fatalf("invalidate all: %v", err)
	}
	if _, err = reopened.Resolve(subLinkB.OpaqueID, subLinkB.Token); !errors.Is(err, ErrPersonalLinkNotFound) {
		t.Fatalf("invalidate all kept subscription link: %v", err)
	}
	if _, err = reopened.Resolve(recreated.OpaqueID, recreated.Token); !errors.Is(err, ErrPersonalLinkNotFound) {
		t.Fatalf("invalidate all kept collection link: %v", err)
	}
	if err = reopened.InvalidateResource("bad", idA); !errors.Is(err, ErrPersonalLinkInput) {
		t.Fatalf("invalid resource kind err = %v", err)
	}
}

// TestPersonalLinkCollectionInputValidation 覆盖组合名称长度、控制字符与空值校验。
func TestPersonalLinkCollectionInputValidation(t *testing.T) {
	s := personalLinkTestOpen(t, t.TempDir())
	bad := []string{"", "line\nbreak", "nul\x00byte", strings.Repeat("名", 90)}
	for _, name := range bad {
		if _, err := s.EnsureCollection(name); !errors.Is(err, ErrPersonalLinkInput) {
			t.Fatalf("EnsureCollection(%q) err = %v", name, err)
		}
	}
	if _, err := s.Rotate("bad", "x"); !errors.Is(err, ErrPersonalLinkInput) {
		t.Fatalf("rotate invalid kind err = %v", err)
	}
	if _, err := s.Rotate(PersonalLinkKindSub, personalLinkTestID('a')); !errors.Is(err, ErrPersonalLinkNotFound) {
		t.Fatalf("rotate missing err = %v", err)
	}
	if _, err := s.Revoke("bad id"); !errors.Is(err, ErrPersonalLinkInput) {
		t.Fatalf("revoke invalid opaque err = %v", err)
	}
	if removed, err := s.Revoke(strings.Repeat("Z", 22)); err != nil || removed {
		t.Fatalf("revoke unknown = %v %v", removed, err)
	}
	if removed, err := s.RevokeResource("bad", "x"); !errors.Is(err, ErrPersonalLinkInput) || removed {
		t.Fatalf("revoke resource invalid kind = %v %v", removed, err)
	}
	if removed, err := s.RevokeResource(PersonalLinkKindSub, "bad id"); !errors.Is(err, ErrPersonalLinkInput) || removed {
		t.Fatalf("revoke resource invalid id = %v %v", removed, err)
	}
}

// TestPersonalLinkRevokeRotate 覆盖显式撤销、换新与旧地址立即失效。
func TestPersonalLinkRevokeRotate(t *testing.T) {
	dataDir := t.TempDir()
	s := personalLinkTestOpen(t, dataDir)
	idA, idB := personalLinkTestID('a'), personalLinkTestID('b')
	linkA := personalLinkTestEnsureSub(t, s, idA)
	linkB := personalLinkTestEnsureSub(t, s, idB)
	rotated, err := s.Rotate(PersonalLinkKindSub, idA)
	if err != nil {
		t.Fatalf("rotate subscription: %v", err)
	}
	personalLinkTestAssertPath(t, rotated)
	if rotated.Path == linkA.Path || rotated.OpaqueID == linkA.OpaqueID || rotated.Token == linkA.Token {
		t.Fatal("rotation must replace opaque ID and token")
	}
	if _, err = s.Resolve(linkA.OpaqueID, linkA.Token); !errors.Is(err, ErrPersonalLinkNotFound) {
		t.Fatalf("old link after rotate err = %v", err)
	}
	if binding, errB := s.Resolve(rotated.OpaqueID, rotated.Token); errB != nil || binding.Resource != idA {
		t.Fatalf("new link after rotate = %+v %v", binding, errB)
	}
	if again := personalLinkTestEnsureSub(t, s, idA); again != rotated {
		t.Fatal("ensure after rotate must return rotated link")
	}
	if _, err = s.Resolve(linkB.OpaqueID, linkB.Token); err != nil {
		t.Fatalf("rotation affected other resource: %v", err)
	}

	name := "合成组合-丙"
	colLink := personalLinkTestEnsureCol(t, s, name)
	colRotated, err := s.Rotate(PersonalLinkKindCol, name)
	if err != nil || colRotated.Path == colLink.Path {
		t.Fatalf("rotate collection = %+v err=%v", colRotated, err)
	}
	if _, err = s.Resolve(colLink.OpaqueID, colLink.Token); !errors.Is(err, ErrPersonalLinkNotFound) {
		t.Fatalf("old collection link after rotate err = %v", err)
	}

	if removed, errRem := s.RevokeResource(PersonalLinkKindSub, idA); errRem != nil || !removed {
		t.Fatalf("revoke resource sub = %v %v", removed, errRem)
	}
	if _, err = s.Resolve(rotated.OpaqueID, rotated.Token); !errors.Is(err, ErrPersonalLinkNotFound) {
		t.Fatalf("revoked link still resolves: %v", err)
	}
	if removed, errRem := s.RevokeResource(PersonalLinkKindSub, idA); errRem != nil || removed {
		t.Fatalf("second revoke should be no-op = %v %v", removed, errRem)
	}
	fresh := personalLinkTestEnsureSub(t, s, idA)
	if fresh.Path == rotated.Path {
		t.Fatal("ensure after revoke must issue new credentials")
	}
	if _, err = s.Resolve(fresh.OpaqueID, fresh.Token); err != nil {
		t.Fatalf("fresh link after revoke does not resolve: %v", err)
	}
	if removed, errRem := s.Revoke(fresh.OpaqueID); errRem != nil || !removed {
		t.Fatalf("explicit revoke = %v %v", removed, errRem)
	}
	if _, err = s.Resolve(fresh.OpaqueID, fresh.Token); !errors.Is(err, ErrPersonalLinkNotFound) {
		t.Fatalf("explicit revoke still resolves: %v", err)
	}
	if kept, errKept := s.Resolve(linkB.OpaqueID, linkB.Token); errKept != nil || kept.Resource != idB {
		t.Fatalf("revoke affected other resource: %+v %v", kept, errKept)
	}
	personalLinkTestAssertPrivateStorage(t, dataDir, fresh.Token)
}

// TestPersonalLinkLimitsAndIndependentKeys 覆盖容量上限、按需触发与独立于管理密钥。
func TestPersonalLinkLimitsAndIndependentKeys(t *testing.T) {
	dataDir := t.TempDir()
	s := personalLinkTestOpen(t, dataDir)
	s.maxLinks = 1
	linkA := personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
	if _, err := s.EnsureSubscription(personalLinkTestID('b')); !errors.Is(err, ErrPersonalLinkLimit) {
		t.Fatalf("second link over limit err = %v", err)
	}
	if again := personalLinkTestEnsureSub(t, s, personalLinkTestID('a')); again != linkA {
		t.Fatal("existing link must remain available at capacity")
	}
	if _, err := s.Rotate(PersonalLinkKindSub, personalLinkTestID('a')); err != nil {
		t.Fatalf("rotate at capacity: %v", err)
	}

	keyOne := strings.Repeat("K", 40)
	keyTwo := strings.Repeat("M", 40)
	dataOne := t.TempDir()
	_, err := New(Config{BackendKey: keyOne, DataDir: dataOne})
	if err != nil {
		t.Fatalf("new handler with key one: %v", err)
	}
	first := personalLinkTestOpen(t, dataOne)
	link := personalLinkTestEnsureCol(t, first, "合成组合-丁")
	_, err = New(Config{BackendKey: keyTwo, DataDir: dataOne})
	if err != nil {
		t.Fatalf("new handler with rotated key: %v", err)
	}
	second := personalLinkTestOpen(t, dataOne)
	if again := personalLinkTestEnsureCol(t, second, "合成组合-丁"); again != link {
		t.Fatalf("rotating backend key changed personal link: %+v != %+v", again, link)
	}
	if _, err = second.Resolve(link.OpaqueID, link.Token); err != nil {
		t.Fatalf("resolve after key rotation: %v", err)
	}
	dir := personalLinkTestDir(dataOne)
	keyRaw, err := os.ReadFile(filepath.Join(dir, personalLinkKeyFileName))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(keyRaw, []byte(keyOne)) || bytes.Contains(keyRaw, []byte(keyTwo)) {
		t.Fatal("personal link key must be independent from management key")
	}
}

// TestPersonalLinkConcurrencyAndCrossInstance 覆盖并发获取、并发换新、跨实例重载与注册表复用。
func TestPersonalLinkConcurrencyAndCrossInstance(t *testing.T) {
	dataDir := t.TempDir()
	s := personalLinkTestOpen(t, dataDir)
	idA := personalLinkTestID('a')
	initial := personalLinkTestEnsureSub(t, s, idA)

	var wg sync.WaitGroup
	results := make([]PersonalLink, 8)
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = s.EnsureSubscription(idA)
		}(i)
	}
	wg.Wait()
	for i := range results {
		if errs[i] != nil || results[i] != initial {
			t.Fatalf("concurrent ensure[%d] = %+v err=%v", i, results[i], errs[i])
		}
	}

	const distinct = 6
	distinctChars := []byte("abcdef")
	distinctLinks := make([]PersonalLink, distinct)
	distinctErrs := make([]error, distinct)
	for i := 0; i < distinct; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := personalLinkTestID(distinctChars[idx])
			distinctLinks[idx], distinctErrs[idx] = s.EnsureSubscription(id)
		}(i)
	}
	wg.Wait()
	seen := map[string]bool{}
	for i := 0; i < distinct; i++ {
		if distinctErrs[i] != nil {
			t.Fatalf("distinct ensure[%d] err=%v", i, distinctErrs[i])
		}
		binding, err := s.Resolve(distinctLinks[i].OpaqueID, distinctLinks[i].Token)
		if err != nil || binding.Resource != personalLinkTestID(distinctChars[i]) {
			t.Fatalf("distinct resolve[%d] = %+v err=%v", i, binding, err)
		}
		if seen[distinctLinks[i].Token] {
			t.Fatal("duplicate token issued for distinct resources")
		}
		seen[distinctLinks[i].Token] = true
	}

	rotated := make([]PersonalLink, 4)
	rotatedErrs := make([]error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rotated[idx], rotatedErrs[idx] = s.Rotate(PersonalLinkKindSub, idA)
		}(i)
	}
	wg.Wait()
	resolveSuccess := 0
	for i := 0; i < 4; i++ {
		if rotatedErrs[i] != nil {
			t.Fatalf("concurrent rotate[%d] err=%v", i, rotatedErrs[i])
		}
		if rotated[i].Path == initial.Path {
			t.Fatal("rotation reused initial path")
		}
		if _, err := s.Resolve(rotated[i].OpaqueID, rotated[i].Token); err == nil {
			resolveSuccess++
		}
	}
	if resolveSuccess != 1 {
		t.Fatalf("after concurrent rotations resolve success = %d, want 1", resolveSuccess)
	}
	if _, err := s.Resolve(initial.OpaqueID, initial.Token); !errors.Is(err, ErrPersonalLinkNotFound) {
		t.Fatalf("initial link after rotations err = %v", err)
	}

	other, err := OpenPersonalLinks(dataDir)
	if err != nil {
		t.Fatalf("second instance open: %v", err)
	}
	final := personalLinkTestEnsureSub(t, other, idA)
	if _, err = other.Resolve(final.OpaqueID, final.Token); err != nil {
		t.Fatalf("cross-instance resolve: %v", err)
	}
	if removed, errRem := other.RevokeResource(PersonalLinkKindSub, idA); errRem != nil || !removed {
		t.Fatalf("cross-instance revoke = %v %v", removed, errRem)
	}
	if _, err = s.Resolve(final.OpaqueID, final.Token); !errors.Is(err, ErrPersonalLinkNotFound) {
		t.Fatalf("first instance did not observe revoke: %v", err)
	}

	registryDir := t.TempDir()
	regOne, err := PersonalLinksFor(registryDir)
	if err != nil {
		t.Fatalf("registry open: %v", err)
	}
	regTwo, err := PersonalLinksFor(registryDir)
	if err != nil || regOne != regTwo {
		t.Fatalf("registry did not reuse instance: %v", err)
	}
	otherReg, err := PersonalLinksFor(t.TempDir())
	if err != nil || otherReg == regOne {
		t.Fatalf("registry shared instance across directories: %v", err)
	}
	_ = personalLinkTestReadFile(t, dataDir)
	personalLinkTestAssertPrivateStorage(t, dataDir, final.Token)
}

// TestPersonalLinkExplicitTokenAndKeyIsolation 验证令牌随机高熵、记录不可互换且无明文泄漏。
func TestPersonalLinkExplicitTokenAndKeyIsolation(t *testing.T) {
	dataDir := t.TempDir()
	s := personalLinkTestOpen(t, dataDir)
	link := personalLinkTestEnsureSub(t, s, personalLinkTestID('a'))
	rawToken, err := base64.RawURLEncoding.DecodeString(link.Token)
	if err != nil || len(rawToken) != 32 {
		t.Fatalf("token is not 32-byte base64url: len=%d err=%v", len(rawToken), err)
	}
	opaqueRaw, err := base64.RawURLEncoding.DecodeString(link.OpaqueID)
	if err != nil || len(opaqueRaw) != 16 {
		t.Fatalf("opaque ID is not 16-byte base64url: len=%d err=%v", len(opaqueRaw), err)
	}
	file := personalLinkTestReadFile(t, dataDir)
	if len(file.Links) != 1 || file.Links[0].SealedToken == link.Token {
		t.Fatalf("record sealed token malformed: %+v", file.Links)
	}
	sealedRaw, err := base64.RawURLEncoding.DecodeString(file.Links[0].SealedToken)
	if err != nil || len(sealedRaw) != personalLinkSealedTokenBytes {
		t.Fatalf("sealed token decoded length = %d err=%v", len(sealedRaw), err)
	}
	keyRaw, err := os.ReadFile(filepath.Join(personalLinkTestDir(dataDir), personalLinkKeyFileName))
	if err != nil || bytes.Equal(keyRaw, rawToken) || bytes.Equal(keyRaw, opaqueRaw) {
		t.Fatalf("key file must be independent random material: %v", err)
	}
	if !bytes.Contains(mustMarshalTest(t, file), []byte(link.OpaqueID)) {
		t.Fatal("expected local record to map opaque ID for reload")
	}
}

// mustMarshalTest 序列化测试结构并在失败时终止测试。
func mustMarshalTest(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}
