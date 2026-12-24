package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStepoutHubLegacyAndAPIs(t *testing.T) {
	cfg := managerConfig(t)
	cfg.HubHost = hubSite
	s := openApp(t, cfg)

	ask(t, s, hubSite, "GET", "/healthz", "", "", 200)
	ask(t, s, hubSite, "GET", "/formats", "", "", 200)
	ask(t, s, hubSite, "GET", "/api/convert", "", "", 200)

	out := ask(t, s, hubSite, "POST", "/api/convert", "", `{"type":"qx-rewrite","target":"surge-module","args":{"localtext":"^https?://hub.example url reject"}}`, 200)
	if !strings.Contains(out, "hub") || !strings.Contains(out, "reject") {
		t.Fatalf("api convert output: %s", out)
	}

	old := ask(t, s, hubSite, "GET", fileURL("qx-rewrite", "surge-module", `^https?://legacy\.example url reject`), "", "", 200)
	if !strings.Contains(old, "legacy") || !strings.Contains(old, "reject") {
		t.Fatalf("legacy file output: %s", old)
	}
}

func TestStepoutSubStoreUserAgentTargetInference(t *testing.T) {
	s := openApp(t, managerConfig(t))
	base := "/" + altKey + "/api/"
	ask(t, s, subSite, "POST", base+"subs", "", `{"name":"ua-node","source":"local","content":"trojan://password@a.example:443#alpha"}`, 201)

	cases := []struct {
		ua        string
		markers   []string
		decodeB64 bool
	}{
		{"Surge iOS/3500", []string{"[Proxy]", "alpha = trojan"}, false},
		{"mihomo/1.18.0", []string{"proxies:", "type: trojan"}, false},
		{"Loon/2.1.0", []string{"alpha = Trojan"}, false},
		{"Egern/1.0", []string{"proxies:", "trojan:"}, false},
		{"Shadowrocket/2000", []string{"trojan://", "alpha"}, true},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", "/"+altKey+"/download/ua-node", nil)
		req.Host = subSite
		req.Header.Set("User-Agent", tc.ua)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("UA %q status=%d body=%s", tc.ua, w.Code, w.Body.String())
		}
		body := w.Body.String()
		if tc.decodeB64 {
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body))
			if err != nil {
				t.Fatalf("UA %q base64 decode: %v body=%s", tc.ua, err, body)
			}
			body = string(decoded)
		}
		for _, marker := range tc.markers {
			if !strings.Contains(body, marker) {
				t.Fatalf("UA %q missing %q in body: %s", tc.ua, marker, body)
			}
		}
	}
}

func TestStepoutHubHostRejectsUnknownHost(t *testing.T) {
	cfg := managerConfig(t)
	cfg.HubHost = hubSite
	s := openApp(t, cfg)

	ask(t, s, "unknown.example", "GET", "/", "", "", 404)
	ask(t, s, "unknown.example", "GET", "/formats", "", "", 404)
	ask(t, s, "unknown.example", "GET", "/healthz", "", "", 200)
}

func TestStepoutStudioHostRedirectsStudio(t *testing.T) {
	s := openApp(t, managerConfig(t))
	req := httptest.NewRequest("GET", "/studio", nil)
	req.Host = adminSite
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status=%d want 307", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "/studio/" {
		t.Fatalf("Location=%q want /studio/", loc)
	}
}

func TestStepoutManagerQueueRejectsWithRetryAfter(t *testing.T) {
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	arrived := make(chan struct{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case arrived <- struct{}{}:
		default:
		}
		<-release
		w.Write([]byte("trojan://password@proxy.example:443#slow"))
	}))
	t.Cleanup(upstream.Close)

	cfg := managerConfig(t)
	cfg.ManagerMaxQueue = 1
	s := openApp(t, cfg)
	raw := ask(t, s, adminSite, "POST", "/api/v1/subscriptions", managerTestKey,
		`{"name":"slow","source":"remote","urls":["`+upstream.URL+`"]}`, 201)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(raw), &created); err != nil || created.ID == "" {
		t.Fatalf("create response: %s", raw)
	}

	doExport := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/v1/subscriptions/"+created.ID+"/export?target="+target, nil)
		req.Host = adminSite
		req.Header.Set("Authorization", "Bearer "+managerTestKey)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}

	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- doExport("surge") }()
	select {
	case <-arrived:
	case <-time.After(3 * time.Second):
		t.Fatal("first export never reached upstream")
	}

	second := make(chan *httptest.ResponseRecorder, 1)
	go func() { second <- doExport("loon") }()
	time.Sleep(150 * time.Millisecond)

	rejected := doExport("egern")
	if rejected.Code != http.StatusServiceUnavailable {
		t.Fatalf("queue overflow status=%d want 503 body=%s", rejected.Code, rejected.Body.String())
	}
	if rejected.Header().Get("Retry-After") == "" {
		t.Fatal("queue overflow missing Retry-After")
	}

	close(release)
	select {
	case w := <-first:
		if w.Code != http.StatusOK {
			t.Fatalf("first export status=%d body=%s", w.Code, w.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first export did not finish")
	}
	select {
	case w := <-second:
		if w.Code != http.StatusOK {
			t.Fatalf("second export status=%d body=%s", w.Code, w.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("second export did not finish")
	}
}
