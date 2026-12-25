package subscription

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

type failWriter struct{ err error }

func (f failWriter) Write(p []byte) (int, error) { return 0, f.err }

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return len(p) - 1, nil
}

func TestWriteJSONNodesGolden(t *testing.T) {
	nodes := []Node{
		{
			"name":       "合成 JSON 节点 <&>",
			"type":       "vmess",
			"server":     "json.example.com",
			"port":       443,
			"uuid":       "11111111-1111-4111-8111-111111111111",
			"cipher":     "auto",
			"alterId":    0,
			"tls":        true,
			"servername": "sni.example.com",
			"network":    "ws",
			"ws-opts": map[string]any{
				"path":    "/ws?ed=1&x=<>&",
				"headers": map[string]any{"Host": "cdn.example.com"},
			},
			"alpn":         []any{"h2", "http/1.1"},
			"reality-opts": map[string]any{"public-key": "pub", "short-id": "08"},
			"custom-note":  "保留原字段 \"引号\" \\ 斜杠",
		},
		{
			"name":     "SS 第二节点",
			"type":     "ss",
			"server":   "ss.example.com",
			"port":     8388,
			"cipher":   "aes-128-gcm",
			"password": "secret-json",
		},
	}
	want := `[
  {
    "alpn": [
      "h2",
      "http/1.1"
    ],
    "alterId": 0,
    "cipher": "auto",
    "custom-note": "保留原字段 \"引号\" \\ 斜杠",
    "name": "合成 JSON 节点 <&>",
    "network": "ws",
    "port": 443,
    "reality-opts": {
      "public-key": "pub",
      "short-id": "08"
    },
    "server": "json.example.com",
    "servername": "sni.example.com",
    "tls": true,
    "type": "vmess",
    "uuid": "11111111-1111-4111-8111-111111111111",
    "ws-opts": {
      "headers": {
        "Host": "cdn.example.com"
      },
      "path": "/ws?ed=1&x=<>&"
    }
  },
  {
    "cipher": "aes-128-gcm",
    "name": "SS 第二节点",
    "password": "secret-json",
    "port": 8388,
    "server": "ss.example.com",
    "type": "ss"
  }
]`
	var buf bytes.Buffer
	if err := WriteJSONNodes(&buf, nodes); err != nil {
		t.Fatalf("WriteJSONNodes returned error: %v", err)
	}
	if got := buf.String(); got != want {
		t.Fatalf("JSON golden mismatch\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestWriteJSONNodesIndependentParseAndNonMutation(t *testing.T) {
	original := Node{
		"name":     "合成 SS 转义",
		"type":     "SS",
		"server":   "ss.example.com",
		"port":     "8388",
		"cipher":   "aes-128-gcm",
		"password": "p\"a\\ss<&>\u4e2d",
		"udp":      true,
		"ws-opts":  map[string]any{"path": "/x", "headers": map[string]any{"Host": "h"}},
	}
	var buf bytes.Buffer
	if err := WriteJSONNodes(&buf, []Node{original}); err != nil {
		t.Fatalf("WriteJSONNodes returned error: %v", err)
	}
	if !strings.Contains(buf.String(), "<&>") || !strings.Contains(buf.String(), "中") {
		t.Fatalf("JSON escaping or unicode lost: %s", buf.String())
	}
	var parsed []map[string]any
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatalf("independent JSON parse failed: %v", err)
	}
	if len(parsed) != 1 {
		t.Fatalf("want 1 node, got %d", len(parsed))
	}
	if parsed[0]["name"] != "合成 SS 转义" || parsed[0]["type"] != "ss" || parsed[0]["port"] != float64(8388) {
		t.Fatalf("unexpected normalized node: %+v", parsed[0])
	}
	if parsed[0]["password"] != "p\"a\\ss<&>中" {
		t.Fatalf("password round-trip mismatch: %+v", parsed[0]["password"])
	}
	if parsed[0]["udp"] != true {
		t.Fatalf("udp flag not preserved: %+v", parsed[0])
	}
	if original["type"] != "SS" || original["port"] != "8388" {
		t.Fatalf("input node mutated: %+v", original)
	}
}

func TestWriteJSONNodesRejectsInvalidInputs(t *testing.T) {
	valid := Node{"name": "a", "type": "ss", "server": "a.example.com", "port": 8388, "cipher": "aes-128-gcm", "password": "p"}
	if err := WriteJSONNodes(nil, []Node{valid}); err == nil {
		t.Fatal("nil writer must fail")
	}
	if err := WriteJSONNodes(io.Discard, nil); err == nil {
		t.Fatal("empty node list must fail")
	}
	many := make([]Node, MaxNodes+1)
	for i := range many {
		many[i] = Node{"name": "n", "type": "ss", "server": "a.example.com", "port": 8388, "cipher": "aes-128-gcm", "password": "p"}
	}
	if err := WriteJSONNodes(io.Discard, many); err == nil {
		t.Fatal("node count over limit must fail")
	}
	dup := []Node{valid, {"name": "a", "type": "ss", "server": "b.example.com", "port": 8388, "cipher": "aes-128-gcm", "password": "q"}}
	if err := WriteJSONNodes(io.Discard, dup); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate names must fail, got %v", err)
	}
	bad := []Node{{"name": "a", "type": "ss", "server": "a.example.com", "port": 0}}
	if err := WriteJSONNodes(io.Discard, bad); err == nil {
		t.Fatal("invalid node must fail")
	}
	if err := WriteJSONNodes(io.Discard, []Node{nil}); err == nil {
		t.Fatal("nil node must fail")
	}
	if _, err := encodeClientJSON([]Node{valid}, 0); err == nil {
		t.Fatal("non-positive output limit must fail")
	}
	if err := WriteJSONNodes(io.Discard, []Node{{"name": "a", "type": "ss", "server": "a.example.com", "port": 1, "fn": func() {}}}); err == nil {
		t.Fatal("unencodable JSON value must fail")
	}
	if _, err := encodeClientJSON([]Node{valid}, 8); err == nil {
		t.Fatal("output limit must fail")
	}
	wErr := errors.New("sink failed")
	if err := WriteJSONNodes(failWriter{err: wErr}, []Node{valid}); !errors.Is(err, wErr) {
		t.Fatalf("writer error must propagate, got %v", err)
	}
	if err := WriteJSONNodes(shortWriter{}, []Node{valid}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short write must return ErrShortWrite, got %v", err)
	}
}
