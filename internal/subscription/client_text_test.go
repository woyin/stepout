package subscription

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

type extraFailWriter struct{}

func (extraFailWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func extraSSNode(name string) Node {
	return Node{"name": name, "type": "ss", "server": "s.example", "port": 443, "cipher": "aes-128-gcm", "password": "pass"}
}

func TestWriteExtraNodesRejectsUnknownTargetAndBadInput(t *testing.T) {
	if err := WriteExtraNodes(io.Discard, []Node{extraSSNode("a")}, "wireguard"); err == nil || !strings.Contains(err.Error(), "unknown target") {
		t.Fatalf("unknown target error = %v", err)
	}
	if err := WriteExtraNodes(nil, []Node{extraSSNode("a")}, "surfboard"); err == nil {
		t.Fatal("nil writer accepted")
	}
	if err := WriteExtraNodes(io.Discard, nil, "surfboard"); err == nil || !strings.Contains(err.Error(), "node count") {
		t.Fatalf("empty nodes error = %v", err)
	}
	many := make([]Node, MaxNodes+1)
	for i := range many {
		many[i] = extraSSNode("n")
	}
	if err := WriteExtraNodes(io.Discard, many, "surfboard"); err == nil || !strings.Contains(err.Error(), "node count") {
		t.Fatalf("too many nodes error = %v", err)
	}
	dup := []Node{extraSSNode("same"), extraSSNode("same")}
	if err := WriteExtraNodes(io.Discard, dup, "surfboard"); err == nil || !strings.Contains(err.Error(), "duplicate node name") {
		t.Fatalf("duplicate error = %v", err)
	}
	for _, target := range []string{"Surfboard", "QX", "SurgeMac", "V2Ray"} {
		err := WriteExtraNodes(io.Discard, []Node{extraSSNode("a")}, target)
		if err == nil || !strings.Contains(err.Error(), "unknown target") {
			t.Fatalf("alias %q accepted: %v", target, err)
		}
	}
}

func TestWriteExtraNodesDoesNotMutateInput(t *testing.T) {
	n := extraSSNode("a")
	n["type"] = "SS"
	n["port"] = "443"
	nodes := []Node{n}
	if err := WriteExtraNodes(io.Discard, nodes, "surfboard"); err != nil {
		t.Fatalf("render failed: %v", err)
	}
	if n["type"] != "SS" || n["port"] != "443" {
		t.Fatalf("input mutated: %#v", n)
	}
}

func TestWriteExtraNodesErrorRedaction(t *testing.T) {
	for _, target := range []string{"surfboard", "quantumultx", "surgemac", "v2ray"} {
		bad := Node{"name": "SECRETNAME", "type": "wireguard", "server": "secret.example", "port": 443, "password": "SUPERSECRET", "uuid": "SECRETUUID"}
		err := WriteExtraNodes(io.Discard, []Node{bad}, target)
		if err == nil {
			t.Fatalf("%s accepted unsupported protocol", target)
		}
		if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "secret.example") {
			t.Fatalf("%s error leaked payload: %v", target, err)
		}
	}
	bad := extraSSNode("SECRETNAME")
	bad["server"] = "secret.example"
	bad["password"] = "SUPERSECRET"
	bad["tfo"] = true
	err := WriteExtraNodes(io.Discard, []Node{bad}, "surfboard")
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("surfboard tfo error = %v", err)
	}
	if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "secret.example") {
		t.Fatalf("surfboard error leaked payload: %v", err)
	}
}

func TestWriteExtraNodesOutputLimitAndWriterFailure(t *testing.T) {
	big := extraSSNode("big")
	big["password"] = strings.Repeat("a", maxExtraOutputBytes+16)
	for _, target := range []string{"surfboard", "quantumultx", "surgemac", "v2ray"} {
		err := WriteExtraNodes(io.Discard, []Node{big}, target)
		if err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("%s output limit error = %v", target, err)
		}
		err = WriteExtraNodes(extraFailWriter{}, []Node{extraSSNode("w")}, target)
		if err == nil {
			t.Fatalf("%s writer failure ignored", target)
		}
	}
}

func TestWriteExtraNodesConcurrentUse(t *testing.T) {
	nodes := []Node{extraSSNode("c1"), extraSSNode("c2")}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, target := range []string{"surfboard", "quantumultx", "surgemac", "v2ray"} {
				var buf bytes.Buffer
				if err := WriteExtraNodes(&buf, nodes, target); err != nil {
					t.Errorf("%s: %v", target, err)
				}
				if buf.Len() == 0 {
					t.Errorf("%s empty output", target)
				}
			}
		}()
	}
	wg.Wait()
}
