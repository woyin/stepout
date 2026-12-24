package manager

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func extraEnvelope(t *testing.T, r *httptest.ResponseRecorder) (string, any, map[string]any) {
	t.Helper()
	var env struct {
		Status string          `json:"status"`
		Data   json.RawMessage `json:"data"`
		Error  map[string]any  `json:"error"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &env); err != nil {
		t.Fatalf("invalid envelope %q: %v", r.Body.String(), err)
	}
	var data any
	if len(env.Data) > 0 {
		_ = json.Unmarshal(env.Data, &data)
	}
	return env.Status, data, env.Error
}

type extraGistMock struct {
	mu      sync.Mutex
	method  string
	path    string
	auth    string
	name    string
	content string
	fail    bool
}

func (m *extraGistMock) roundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.method, m.path, m.auth = req.Method, req.URL.Path, req.Header.Get("Authorization")
	if m.fail {
		return stepoutResponse(http.StatusInternalServerError, `{"message":"fail"}`), nil
	}
	if req.Method == http.MethodGet {
		payload, _ := json.Marshal(map[string]any{
			"files": map[string]any{m.name: map[string]any{"content": m.content}},
		})
		return stepoutResponse(http.StatusOK, string(payload)), nil
	}
	var upload struct {
		Files map[string]struct {
			Content string `json:"content"`
		} `json:"files"`
	}
	if json.Unmarshal(body, &upload) == nil {
		for name, file := range upload.Files {
			m.name, m.content = name, file.Content
		}
	}
	status := http.StatusOK
	if req.Method == http.MethodPost {
		status = http.StatusCreated
	}
	return stepoutResponse(status, `{"id":"gist1234567"}`), nil
}

func (m *extraGistMock) setFail(fail bool) {
	m.mu.Lock()
	m.fail = fail
	m.mu.Unlock()
}

func (m *extraGistMock) snapshot() (string, string, string, string, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.method, m.path, m.auth, m.name, m.content
}

func TestExtraArtifactsSettingsArchivesStorage(t *testing.T) {
	h := newTestHandler(t, nil)
	base := "/" + testKey + "/api/"
	if r := request(t, h, "GET", base+"artifacts", nil); r.Code != 200 {
		t.Fatalf("list artifacts: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "POST", base+"artifacts", map[string]any{"name": "art1", "type": "file", "source": "f1", "extra": "x"}); r.Code != 201 {
		t.Fatalf("create artifact: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "POST", base+"artifacts", map[string]any{"name": "art1"}); r.Code != 400 {
		t.Fatalf("duplicate artifact: %d", r.Code)
	}
	if r := request(t, h, "POST", base+"artifacts", map[string]any{"name": ""}); r.Code != 400 {
		t.Fatalf("invalid artifact: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"artifact/art1", nil); r.Code != 200 {
		t.Fatalf("get artifact: %d", r.Code)
	}
	if r := request(t, h, "PATCH", base+"artifact/art1", map[string]any{"extra": "y"}); r.Code != 200 {
		t.Fatalf("patch artifact: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "PATCH", base+"artifact/missing", map[string]any{"extra": "y"}); r.Code != 404 {
		t.Fatalf("patch missing artifact: %d", r.Code)
	}
	if r := request(t, h, "PATCH", base+"artifact/art1", map[string]any{"name": "other"}); r.Code != 400 {
		t.Fatalf("rename artifact accepted: %d", r.Code)
	}
	if r := request(t, h, "PUT", base+"artifacts", []any{map[string]any{"name": "art2"}}); r.Code != 200 {
		t.Fatalf("replace artifacts: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "GET", base+"artifact/art1", nil); r.Code != 404 {
		t.Fatalf("old artifact survived replace: %d", r.Code)
	}
	if r := request(t, h, "DELETE", base+"artifact/art2", nil); r.Code != 200 {
		t.Fatalf("delete artifact: %d", r.Code)
	}
	if r := request(t, h, "DELETE", base+"artifact/art2", nil); r.Code != 404 {
		t.Fatalf("delete missing artifact: %d", r.Code)
	}
	if r := request(t, h, "POST", base+"artifact/art2", nil); r.Code != 405 {
		t.Fatalf("artifact method: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"artifact", nil); r.Code != 404 {
		t.Fatalf("artifact wrong shape: %d", r.Code)
	}
	if r := request(t, h, "PUT", base+"artifacts", nil); r.Code != 400 {
		t.Fatalf("null replace artifacts: %d", r.Code)
	}

	if r := request(t, h, "GET", base+"settings", nil); r.Code != 200 {
		t.Fatalf("get settings: %d", r.Code)
	}
	if r := request(t, h, "PATCH", base+"settings", map[string]any{"gistToken": "ghp_setting"}); r.Code != 200 {
		t.Fatalf("patch settings: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "PATCH", base+"settings", nil); r.Code != 400 {
		t.Fatalf("null settings patch: %d", r.Code)
	}
	if r := request(t, h, "DELETE", base+"settings", nil); r.Code != 405 {
		t.Fatalf("settings method: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"settings/extra", nil); r.Code != 404 {
		t.Fatalf("settings wrong shape: %d", r.Code)
	}

	archive, err := h.extras.AddArchive("file", "old", json.RawMessage(`{"name":"old"}`))
	if err != nil {
		t.Fatal(err)
	}
	if r := request(t, h, "GET", base+"archives", nil); r.Code != 200 || !strings.Contains(r.Body.String(), archive.ID) {
		t.Fatalf("list archives: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "GET", base+"archives/"+archive.ID, nil); r.Code != 200 {
		t.Fatalf("get archive: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"archives/missing", nil); r.Code != 404 {
		t.Fatalf("get missing archive: %d", r.Code)
	}
	if r := request(t, h, "DELETE", base+"archives/"+archive.ID, nil); r.Code != 200 {
		t.Fatalf("delete archive: %d", r.Code)
	}
	if r := request(t, h, "DELETE", base+"archives/"+archive.ID, nil); r.Code != 404 {
		t.Fatalf("delete missing archive: %d", r.Code)
	}
	if r := request(t, h, "POST", base+"archives", nil); r.Code != 405 {
		t.Fatalf("archives method: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"archives/a/b", nil); r.Code != 404 {
		t.Fatalf("archives wrong shape: %d", r.Code)
	}

	if r := request(t, h, "POST", base+"files", map[string]any{"name": "snap-file", "source": "local", "content": "x"}); r.Code != 201 {
		t.Fatalf("create file for snapshot: %d", r.Code)
	}
	if r := request(t, h, "POST", base+"collections", map[string]any{"name": "snap-col"}); r.Code != 201 {
		t.Fatalf("create collection for snapshot: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"storage", nil); r.Code != 200 {
		t.Fatalf("storage: %d %s", r.Code, r.Body.String())
	}
	status, data, _ := extraEnvelope(t, request(t, h, "GET", base+"storage", nil))
	snap, _ := data.(map[string]any)
	if status != "success" || snap == nil {
		t.Fatalf("storage envelope: %s %#v", status, data)
	}
	for _, key := range []string{"subscriptions", "collections", "files", "artifacts", "settings", "archives"} {
		if _, ok := snap[key]; !ok {
			t.Fatalf("storage snapshot missing %s", key)
		}
	}
	if r := request(t, h, "POST", base+"storage", nil); r.Code != 405 {
		t.Fatalf("storage method: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"storage/extra", nil); r.Code != 404 {
		t.Fatalf("storage wrong shape: %d", r.Code)
	}
}

func TestExtraSyncArtifactsAndBackup(t *testing.T) {
	h := newTestHandler(t, nil)
	base := "/" + testKey + "/api/"
	if r := request(t, h, "POST", base+"files", map[string]any{"name": "f1", "source": "local", "content": "hello-file"}); r.Code != 201 {
		t.Fatalf("create file: %d", r.Code)
	}
	if r := request(t, h, "POST", base+"subs", map[string]any{"name": "s1", "source": "local", "content": stepoutClashNodes}); r.Code != 201 {
		t.Fatalf("create sub: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "POST", base+"collections", map[string]any{"name": "c1", "subscriptions": []string{"s1"}}); r.Code != 201 {
		t.Fatalf("create collection: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "PATCH", base+"settings", map[string]any{"gistToken": "ghp_setting"}); r.Code != 200 {
		t.Fatalf("settings token: %d", r.Code)
	}
	for _, artifact := range []map[string]any{
		{"name": "file-art", "type": "file", "source": "f1"},
		{"name": "sub-art", "type": "subscription", "source": "s1", "platform": "mihomo"},
		{"name": "col-art", "type": "collection", "source": "c1"},
		{"name": "f1"},
		{"name": "alias-art", "kind": "file", "resource": "f1"},
	} {
		if r := request(t, h, "POST", base+"artifacts", artifact); r.Code != 201 {
			t.Fatalf("create artifact %v: %d", artifact, r.Code)
		}
	}
	mock := &extraGistMock{}
	oldTransport := http.DefaultTransport
	http.DefaultTransport = stepoutRoundTrip(mock.roundTrip)
	t.Cleanup(func() { http.DefaultTransport = oldTransport })

	if r := request(t, h, "GET", base+"sync/artifact/file-art", nil); r.Code != 200 {
		t.Fatalf("sync file artifact: %d %s", r.Code, r.Body.String())
	}
	method, path, auth, name, content := mock.snapshot()
	if method != http.MethodPost || !strings.HasSuffix(path, "/gists") || auth != "Bearer ghp_setting" || name != "file-art" || content != "hello-file" {
		t.Fatalf("gist upload mismatch: %s %s %s %s %q", method, path, auth, name, content)
	}
	for _, artifact := range []string{"sub-art", "col-art", "f1", "alias-art"} {
		if r := request(t, h, "GET", base+"sync/artifact/"+artifact, nil); r.Code != 200 {
			t.Fatalf("sync %s: %d %s", artifact, r.Code, r.Body.String())
		}
		_, _, _, uploaded, body := mock.snapshot()
		if uploaded != artifact || body == "" {
			t.Fatalf("sync %s upload mismatch: %s %q", artifact, uploaded, body)
		}
	}
	if r := request(t, h, "GET", base+"sync/artifacts", nil); r.Code != 200 || !strings.Contains(r.Body.String(), "file-art") {
		t.Fatalf("sync all: %d %s", r.Code, r.Body.String())
	}

	if r := request(t, h, "GET", base+"sync/artifact/missing", nil); r.Code != 404 {
		t.Fatalf("sync missing artifact: %d", r.Code)
	}
	if r := request(t, h, "POST", base+"sync/artifacts", nil); r.Code != 405 {
		t.Fatalf("sync method: %d", r.Code)
	}
	if r := request(t, h, "POST", base+"sync/artifact/file-art", nil); r.Code != 405 {
		t.Fatalf("sync item method: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"sync/other", nil); r.Code != 404 {
		t.Fatalf("sync wrong shape: %d", r.Code)
	}
	if r := request(t, h, "POST", base+"artifacts", map[string]any{"name": "bad-type", "type": "bogus", "source": "f1"}); r.Code != 201 {
		t.Fatalf("create bad type: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"sync/artifact/bad-type", nil); r.Code != 400 {
		t.Fatalf("bad type accepted: %d", r.Code)
	}
	if r := request(t, h, "DELETE", base+"artifact/bad-type", nil); r.Code != 200 {
		t.Fatal(r.Code)
	}
	if r := request(t, h, "POST", base+"artifacts", map[string]any{"name": "missing-res", "type": "file", "source": "nope"}); r.Code != 201 {
		t.Fatalf("create missing res: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"sync/artifact/missing-res", nil); r.Code != 404 {
		t.Fatalf("missing resource sync: %d", r.Code)
	}
	if r := request(t, h, "DELETE", base+"artifact/missing-res", nil); r.Code != 200 {
		t.Fatal(r.Code)
	}
	mock.setFail(true)
	if r := request(t, h, "GET", base+"sync/artifact/file-art", nil); r.Code != 502 {
		t.Fatalf("sync gist failure: %d", r.Code)
	}
	mock.setFail(false)

	if r := request(t, h, "PATCH", base+"settings", map[string]any{"gistToken": ""}); r.Code != 200 {
		t.Fatal(r.Code)
	}
	h.cfg.GistToken = "ghp_cfg"
	if r := request(t, h, "GET", base+"sync/artifact/file-art", nil); r.Code != 200 {
		t.Fatalf("sync cfg token: %d", r.Code)
	}
	if _, _, auth, _, _ = mock.snapshot(); auth != "Bearer ghp_cfg" {
		t.Fatalf("cfg token not used: %s", auth)
	}

	if r := request(t, h, "GET", base+"utils/backup?action=upload&name=custom.tgz&token=ghp_query", nil); r.Code != 200 || !strings.Contains(r.Body.String(), "gist1234567") {
		t.Fatalf("backup upload: %d %s", r.Code, r.Body.String())
	}
	if _, _, auth, name, content = mock.snapshot(); auth != "Bearer ghp_query" || name != "custom.tgz" || !strings.Contains(content, "gistsync-binary-v1") {
		t.Fatalf("backup upload mismatch: %s %s %q", auth, name, content[:min(len(content), 60)])
	}
	if r := request(t, h, "GET", base+"utils/backup?action=download&id=gist1234567&name=custom.tgz&token=ghp_query", nil); r.Code != 200 || !strings.Contains(r.Body.String(), "restored") {
		t.Fatalf("backup download: %d %s", r.Code, r.Body.String())
	}
	if r := request(t, h, "GET", base+"utils/backup?action=bogus", nil); r.Code != 400 {
		t.Fatalf("backup bad action: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"utils/backup", nil); r.Code != 400 {
		t.Fatalf("backup missing action: %d", r.Code)
	}
	if r := request(t, h, "POST", base+"utils/backup?action=upload", nil); r.Code != 405 {
		t.Fatalf("backup method: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"utils/other", nil); r.Code != 404 {
		t.Fatalf("utils wrong path: %d", r.Code)
	}
	mock.setFail(true)
	if r := request(t, h, "GET", base+"utils/backup?action=upload&name=custom.tgz", nil); r.Code != 502 {
		t.Fatalf("backup upload failure: %d", r.Code)
	}
	if r := request(t, h, "GET", base+"utils/backup?action=download&id=gist1234567&name=custom.tgz", nil); r.Code != 502 {
		t.Fatalf("backup download failure: %d", r.Code)
	}
	mock.setFail(false)
}
