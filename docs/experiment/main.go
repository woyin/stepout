package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/dop251/goja"
	s "github.com/script-hub-org/script-hub/internal/subscription"

	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

func check(e error) {
	if e != nil {
		panic(e)
	}
}
func main() {
	n, e := strconv.Atoi(os.Args[1])
	check(e)
	mode := os.Args[2]
	var raw strings.Builder
	for i := n; i > 0; i-- {
		fmt.Fprintf(&raw, "trojan://test%05d@host%d.example.org:443?sni=example.org#node%05d\n", i, i, i)
	}
	start := time.Now()
	nodes, e := s.Parse([]byte(base64.StdEncoding.EncodeToString([]byte(raw.String()))))
	check(e)
	nodes, e = s.Process(nodes, s.Options{Deduplicate: true, Sort: true})
	check(e)
	if mode != "native" {
		vm := goja.New()
		b, e := json.Marshal(nodes)
		check(e)
		check(vm.Set("input", string(b)))
		v, e := vm.RunString(`JSON.stringify(JSON.parse(input).filter(p=>p.port===443).map(p=>({...p,name:'HK-'+p.name})))`)
		check(e)
		nodes = nil
		check(json.Unmarshal([]byte(v.String()), &nodes))
	} else {
		for _, p := range nodes {
			p["name"] = "HK-" + p["name"].(string)
		}
	}
	if len(nodes) != n {
		panic(len(nodes))
	}
	h := sha256.New()
	if mode == "stream" {
		io.WriteString(h, "proxies:\n")
		seen := map[string]bool{}
		for _, p := range nodes {
			name := p["name"].(string)
			if seen[name] {
				panic(name)
			}
			seen[name] = true
			out, e := s.Export([]s.Node{p}, "clash")
			check(e)
			if !bytes.HasPrefix(out.Body, []byte("proxies:\n")) {
				panic("header")
			}
			h.Write(bytes.TrimPrefix(out.Body, []byte("proxies:\n")))
		}
	} else {
		out, e := s.Export(nodes, "clash")
		check(e)
		h.Write(out.Body)
	}
	peak, e := os.ReadFile("/sys/fs/cgroup/memory.peak")
	check(e)
	fmt.Printf("%d %s %x %v %s", n, mode, h.Sum(nil), time.Since(start), peak)
}
