package subscription

import (
	"encoding/base64"
	"errors"
)

// renderV2RayNodes 将节点渲染为 Base64 编码的 URI 列表（每行一个 URI）。
// 该输出与旧 v2ray 别名（shadowrocket）字节一致，便于兼容旧链接。
func renderV2RayNodes(nodes []Node) ([]byte, error) {
	var out extraOutput
	for i, node := range nodes {
		line, err := toURI(node)
		if err != nil {
			return nil, extraNodeError(i, err)
		}
		if err := out.appendLine(line); err != nil {
			return nil, err
		}
	}
	if base64.StdEncoding.EncodedLen(len(out.data)) > maxExtraOutputBytes {
		return nil, errors.New("output exceeds 8 MiB limit")
	}
	encoded := make([]byte, base64.StdEncoding.EncodedLen(len(out.data)))
	base64.StdEncoding.Encode(encoded, out.data)
	return encoded, nil
}
