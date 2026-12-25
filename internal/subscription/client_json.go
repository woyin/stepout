package subscription

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const maxClientOutputBytes = 32 << 20

var errClientOutputTooLarge = errors.New("client export output too large")

// limitedBuffer 在受控内存上限内累积编码结果，超过上限立即失败。
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

// Write 追加字节，超出上限时返回固定错误，防止无界内存增长。
func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > l.limit {
		return 0, errClientOutputTooLarge
	}
	return l.buf.Write(p)
}

// encodeClientJSON 以两空格缩进编码 JSON 并保留 HTML 字符字面量，限制输出内存。
func encodeClientJSON(v any, limit int) ([]byte, error) {
	if limit <= 0 {
		return nil, errors.New("invalid client output limit")
	}
	buf := &limitedBuffer{limit: limit}
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		if errors.Is(err, errClientOutputTooLarge) {
			return nil, fmt.Errorf("client output exceeds %d bytes", limit)
		}
		return nil, fmt.Errorf("encode client json: %w", err)
	}
	out := buf.buf.Bytes()
	if n := len(out); n > 0 && out[n-1] == '\n' {
		out = out[:n-1]
	}
	return out, nil
}

// writeClientBytes 完整写出渲染结果，拒绝 nil writer、写入错误与短写。
func writeClientBytes(w io.Writer, b []byte) error {
	if w == nil {
		return errors.New("writer is nil")
	}
	n, err := w.Write(b)
	if err != nil {
		return err
	}
	if n != len(b) {
		return io.ErrShortWrite
	}
	return nil
}

// prepareClientNodes 复制并校验节点数量、基础字段与重名，可选严格目标字段校验。
func prepareClientNodes(nodes []Node, strict bool) ([]Node, error) {
	if len(nodes) == 0 || len(nodes) > MaxNodes {
		return nil, fmt.Errorf("node count must be 1–%d", MaxNodes)
	}
	copies := make([]Node, len(nodes))
	seen := make(map[string]struct{}, len(nodes))
	for i, node := range nodes {
		if node == nil {
			return nil, fmt.Errorf("node %d: node must be an object", i+1)
		}
		copyNode := Node{}
		for k, v := range node {
			copyNode[k] = v
		}
		if err := validate(copyNode); err != nil {
			return nil, fmt.Errorf("node %d: %w", i+1, err)
		}
		name := text(copyNode["name"])
		if _, duplicated := seen[name]; duplicated {
			return nil, fmt.Errorf("duplicate node name %q; rename or deduplicate before export", name)
		}
		seen[name] = struct{}{}
		if strict {
			if err := validateTransport(copyNode); err != nil {
				return nil, fmt.Errorf("node %q (%s): %w", name, text(copyNode["type"]), err)
			}
		}
		copies[i] = copyNode
	}
	return copies, nil
}

// WriteJSONNodes 按 Sub-Store 原版内部节点语义写出两空格缩进 JSON 数组。
func WriteJSONNodes(w io.Writer, nodes []Node) error {
	if w == nil {
		return errors.New("writer is nil")
	}
	prepared, err := prepareClientNodes(nodes, false)
	if err != nil {
		return err
	}
	body, err := encodeClientJSON(prepared, maxClientOutputBytes)
	if err != nil {
		return err
	}
	return writeClientBytes(w, body)
}
