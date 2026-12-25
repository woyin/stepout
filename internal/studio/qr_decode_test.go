package studio

import (
	"errors"
	"fmt"
	"math/bits"
)

// 本文件实现仅用于测试的独立二维码解码器：从像素图重新定位、采样、读取格式信息并解调字节流，
// 不调用 qr.js 的内部矩阵结果，用于真实验证离线二维码绘制输出可被扫码回读。

// qrAlignmentPositions 是 QR 各版本（1-40）的对齐图形中心坐标表。
var qrAlignmentPositions = [][]int{
	{},
	{6, 18},
	{6, 22},
	{6, 26},
	{6, 30},
	{6, 34},
	{6, 22, 38},
	{6, 24, 42},
	{6, 26, 46},
	{6, 28, 50},
	{6, 30, 54},
	{6, 32, 58},
	{6, 34, 62},
	{6, 26, 46, 66},
	{6, 26, 48, 70},
	{6, 26, 50, 74},
	{6, 30, 54, 78},
	{6, 30, 56, 82},
	{6, 30, 58, 86},
	{6, 34, 62, 90},
	{6, 28, 50, 72, 94},
	{6, 26, 50, 74, 98},
	{6, 30, 54, 78, 102},
	{6, 28, 54, 80, 106},
	{6, 32, 58, 84, 110},
	{6, 30, 58, 86, 114},
	{6, 34, 62, 90, 118},
	{6, 26, 50, 74, 98, 122},
	{6, 30, 54, 78, 102, 126},
	{6, 26, 52, 78, 104, 130},
	{6, 30, 56, 82, 108, 134},
	{6, 34, 60, 86, 112, 138},
	{6, 30, 58, 86, 114, 142},
	{6, 34, 62, 90, 118, 146},
	{6, 30, 54, 78, 102, 126, 150},
	{6, 24, 50, 76, 102, 128, 154},
	{6, 28, 54, 80, 106, 132, 158},
	{6, 32, 58, 84, 110, 136, 162},
	{6, 26, 54, 82, 110, 138, 166},
	{6, 30, 58, 86, 114, 142, 170},
}

// qrRSBlocksM 是 QR 版本 1-40 在纠错级别 M 下的 RS 分块参数（块数、总码字、数据码字）。
var qrRSBlocksM = [][]int{
	{1, 26, 16},
	{1, 44, 28},
	{1, 70, 44},
	{2, 50, 32},
	{2, 67, 43},
	{4, 43, 27},
	{4, 49, 31},
	{2, 60, 38, 2, 61, 39},
	{3, 58, 36, 2, 59, 37},
	{4, 69, 43, 1, 70, 44},
	{1, 80, 50, 4, 81, 51},
	{6, 58, 36, 2, 59, 37},
	{8, 59, 37, 1, 60, 38},
	{4, 64, 40, 5, 65, 41},
	{5, 65, 41, 5, 66, 42},
	{7, 73, 45, 3, 74, 46},
	{10, 74, 46, 1, 75, 47},
	{9, 69, 43, 4, 70, 44},
	{3, 70, 44, 11, 71, 45},
	{3, 67, 41, 13, 68, 42},
	{17, 68, 42},
	{17, 74, 46},
	{4, 75, 47, 14, 76, 48},
	{6, 73, 45, 14, 74, 46},
	{8, 75, 47, 13, 76, 48},
	{19, 74, 46, 4, 75, 47},
	{22, 73, 45, 3, 74, 46},
	{3, 73, 45, 23, 74, 46},
	{21, 73, 45, 7, 74, 46},
	{19, 75, 47, 10, 76, 48},
	{2, 74, 46, 29, 75, 47},
	{10, 74, 46, 23, 75, 47},
	{14, 74, 46, 21, 75, 47},
	{14, 74, 46, 23, 75, 47},
	{12, 75, 47, 26, 76, 48},
	{6, 75, 47, 34, 76, 48},
	{29, 74, 46, 14, 75, 47},
	{13, 74, 46, 32, 75, 47},
	{40, 75, 47, 7, 76, 48},
	{18, 75, 47, 31, 76, 48},
}

// qrDecodeFromPixels 按 width×height 像素网格（'1' 为黑、'0' 为白）独立解码二维码文本。
func qrDecodeFromPixels(width, height int, pixels string) (string, error) {
	dark, err := qrPixelsToDark(width, height, pixels)
	if err != nil {
		return "", err
	}
	matrix, modules, err := qrSampleMatrix(dark, width, height)
	if err != nil {
		return "", err
	}
	version := (modules - 17) / 4
	mask, err := qrReadMask(matrix, modules)
	if err != nil {
		return "", err
	}
	codewords := qrReadCodewords(matrix, modules, mask)
	data, err := qrDeinterleaveData(codewords, version)
	if err != nil {
		return "", err
	}
	return qrParseBytePayload(data, version)
}

// qrPixelsToDark 校验像素网格只包含 0/1 并转换为布尔暗点表。
func qrPixelsToDark(width, height int, pixels string) ([]bool, error) {
	if width <= 0 || height <= 0 || len(pixels) != width*height {
		return nil, fmt.Errorf("像素网格尺寸无效: %dx%d len=%d", width, height, len(pixels))
	}
	dark := make([]bool, len(pixels))
	for i := 0; i < len(pixels); i++ {
		switch pixels[i] {
		case '0':
		case '1':
			dark[i] = true
		default:
			return nil, fmt.Errorf("像素网格包含非黑白值: %q", pixels[i])
		}
	}
	return dark, nil
}

// qrSampleMatrix 从像素图定位暗色包围盒、估计模块边长并采样出模块矩阵。
func qrSampleMatrix(dark []bool, width, height int) ([]bool, int, error) {
	minX, maxX, minY, maxY := width, -1, height, -1
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			if !dark[y*width+x] {
				continue
			}
			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
			if y < minY {
				minY = y
			}
			if y > maxY {
				maxY = y
			}
		}
	}
	if maxX < minX || maxY < minY {
		return nil, 0, errors.New("图像中没有二维码暗模块")
	}
	run := 0
	for x := minX; x <= maxX && dark[minY*width+x]; x++ {
		run++
	}
	if run < 7 || run%7 != 0 {
		return nil, 0, fmt.Errorf("定位图形首行暗块长度无效: %d", run)
	}
	moduleSize := run / 7
	spanX := maxX - minX + 1
	spanY := maxY - minY + 1
	if spanX != spanY || spanX%moduleSize != 0 {
		return nil, 0, fmt.Errorf("二维码符号尺寸无效: %dx%d cell=%d", spanX, spanY, moduleSize)
	}
	modules := spanX / moduleSize
	if modules < 21 || modules > 177 || (modules-17)%4 != 0 {
		return nil, 0, fmt.Errorf("二维码模块数无效: %d", modules)
	}
	matrix := make([]bool, modules*modules)
	for r := 0; r < modules; r++ {
		for c := 0; c < modules; c++ {
			x := minX + c*moduleSize + moduleSize/2
			y := minY + r*moduleSize + moduleSize/2
			matrix[r*modules+c] = dark[y*width+x]
		}
	}
	return matrix, modules, nil
}

// qrReadFormat 读取并校验两份格式信息，返回纠错级别编码与掩码编号。
func qrReadFormat(m []bool, n int) (int, int, error) {
	vertical := 0
	horizontal := 0
	for i := 0; i < 15; i++ {
		r, c := qrFormatVerticalPos(i, n)
		if m[r*n+c] {
			vertical |= 1 << i
		}
		r2, c2 := qrFormatHorizontalPos(i, n)
		if m[r2*n+c2] {
			horizontal |= 1 << i
		}
	}
	if vertical != horizontal {
		return 0, 0, fmt.Errorf("格式信息两份副本不一致: %04x != %04x", vertical, horizontal)
	}
	raw := vertical ^ 0x5412
	data := raw >> 10
	if qrBCHTypeInfo(data) != vertical {
		return 0, 0, fmt.Errorf("格式信息 BCH 校验失败: %04x", vertical)
	}
	ec := data >> 3
	mask := data & 7
	if ec != 0 {
		return 0, 0, fmt.Errorf("测试解码器仅支持纠错级别 M，实际编码=%d", ec)
	}
	if mask < 0 || mask > 7 {
		return 0, 0, fmt.Errorf("掩码编号无效: %d", mask)
	}
	return ec, mask, nil
}

// qrReadMask 读取格式信息并返回掩码编号，兼容便于测试的简化入口。
func qrReadMask(m []bool, n int) (int, error) {
	_, mask, err := qrReadFormat(m, n)
	return mask, err
}

// qrFormatVerticalPos 返回格式信息第 i 位在左上/左下竖向副本中的坐标。
func qrFormatVerticalPos(i, n int) (int, int) {
	switch {
	case i < 6:
		return i, 8
	case i < 8:
		return i + 1, 8
	default:
		return n - 15 + i, 8
	}
}

// qrFormatHorizontalPos 返回格式信息第 i 位在右上/左上横向副本中的坐标。
func qrFormatHorizontalPos(i, n int) (int, int) {
	switch {
	case i < 8:
		return 8, n - 1 - i
	case i == 8:
		return 8, 7
	default:
		return 8, 14 - i
	}
}

// qrBCHTypeInfo 按 QR 规范计算 5 位格式数据对应的 15 位 BCH 码。
func qrBCHTypeInfo(data int) int {
	const g15 = (1 << 10) | (1 << 8) | (1 << 5) | (1 << 4) | (1 << 2) | (1 << 1) | 1
	d := data << 10
	for bits.Len(uint(d))-bits.Len(uint(g15)) >= 0 {
		d ^= g15 << (bits.Len(uint(d)) - bits.Len(uint(g15)))
	}
	return ((data << 10) | d) ^ 0x5412
}

// qrReadCodewords 按 QR 蛇形路径读取并去掩码，输出打包后的码字。
func qrReadCodewords(m []bool, n, mask int) []byte {
	fn := qrBuildFunctionMap(n, (n-17)/4)
	bitList := make([]int, 0, n*n)
	col := n - 1
	up := true
	for col > 0 {
		if col == 6 {
			col--
		}
		for step := 0; step < n; step++ {
			row := step
			if up {
				row = n - 1 - step
			}
			for c := 0; c < 2; c++ {
				cc := col - c
				if fn[row*n+cc] {
					continue
				}
				dark := m[row*n+cc]
				if qrMaskBit(mask, row, cc) {
					dark = !dark
				}
				if dark {
					bitList = append(bitList, 1)
				} else {
					bitList = append(bitList, 0)
				}
			}
		}
		col -= 2
		up = !up
	}
	out := make([]byte, len(bitList)/8)
	for i := range out {
		val := 0
		for b := 0; b < 8; b++ {
			val = (val << 1) | bitList[i*8+b]
		}
		out[i] = byte(val)
	}
	return out
}

// qrMaskBit 计算指定掩码编号在 (row,col) 处是否翻转。
func qrMaskBit(mask, row, col int) bool {
	switch mask {
	case 0:
		return (row+col)%2 == 0
	case 1:
		return row%2 == 0
	case 2:
		return col%3 == 0
	case 3:
		return (row+col)%3 == 0
	case 4:
		return (row/2+col/3)%2 == 0
	case 5:
		return (row*col)%2+(row*col)%3 == 0
	case 6:
		return ((row*col)%2+(row*col)%3)%2 == 0
	default:
		return ((row*col)%3+(row+col)%2)%2 == 0
	}
}

// qrBuildFunctionMap 标记所有功能图形与保留区域，供数据路径跳过。
func qrBuildFunctionMap(n, version int) []bool {
	fn := make([]bool, n*n)
	mark := func(r, c int) {
		if r >= 0 && r < n && c >= 0 && c < n {
			fn[r*n+c] = true
		}
	}
	for r := 0; r <= 8; r++ {
		for c := 0; c <= 8; c++ {
			mark(r, c)
		}
	}
	for r := 0; r <= 8; r++ {
		for c := n - 8; c < n; c++ {
			mark(r, c)
		}
	}
	for r := n - 8; r < n; r++ {
		for c := 0; c <= 8; c++ {
			mark(r, c)
		}
	}
	for i := 0; i < n; i++ {
		mark(6, i)
		mark(i, 6)
	}
	if version > 1 {
		pos := qrAlignmentPositions[version-1]
		last := n - 7
		for _, pr := range pos {
			for _, pc := range pos {
				if (pr == 6 && pc == 6) || (pr == 6 && pc == last) || (pr == last && pc == 6) {
					continue
				}
				for dr := -2; dr <= 2; dr++ {
					for dc := -2; dc <= 2; dc++ {
						mark(pr+dr, pc+dc)
					}
				}
			}
		}
	}
	if version >= 7 {
		for i := 0; i < 18; i++ {
			mark(i/3, n-11+i%3)
			mark(n-11+i%3, i/3)
		}
	}
	mark(n-8, 8)
	return fn
}

// qrDeinterleaveData 按 RS 分块表还原按块交织的数据码字，并拼接成原始比特流字节。
func qrDeinterleaveData(codewords []byte, version int) ([]byte, error) {
	if version < 1 || version > len(qrRSBlocksM) {
		return nil, fmt.Errorf("版本超出范围: %d", version)
	}
	spec := qrRSBlocksM[version-1]
	type block struct{ total, data int }
	var blocks []block
	total := 0
	for i := 0; i+2 < len(spec); i += 3 {
		for j := 0; j < spec[i]; j++ {
			blocks = append(blocks, block{total: spec[i+1], data: spec[i+2]})
			total += spec[i+1]
		}
	}
	if len(codewords) < total {
		return nil, fmt.Errorf("码字数量不足: %d < %d", len(codewords), total)
	}
	blocksData := make([][]byte, len(blocks))
	next := 0
	maxData := 0
	for _, b := range blocks {
		if b.data > maxData {
			maxData = b.data
		}
	}
	for i := 0; i < maxData; i++ {
		for b := range blocks {
			if i < blocks[b].data {
				blocksData[b] = append(blocksData[b], codewords[next])
				next++
			}
		}
	}
	var out []byte
	for _, b := range blocksData {
		out = append(out, b...)
	}
	return out, nil
}

// qrParseBytePayload 从数据比特流读取字节模式段并还原 UTF-8 文本。
func qrParseBytePayload(data []byte, version int) (string, error) {
	reader := &qrBitReader{data: data}
	mode, err := reader.read(4)
	if err != nil {
		return "", err
	}
	if mode != 4 {
		return "", fmt.Errorf("非字节模式: %d", mode)
	}
	lengthBits := 8
	if version >= 10 {
		lengthBits = 16
	}
	length, err := reader.read(lengthBits)
	if err != nil {
		return "", err
	}
	if length < 0 || length*8 > reader.remaining() {
		return "", fmt.Errorf("字节段长度超出数据范围: %d", length)
	}
	raw := make([]byte, length)
	for i := 0; i < length; i++ {
		b, readErr := reader.read(8)
		if readErr != nil {
			return "", readErr
		}
		raw[i] = byte(b)
	}
	return string(raw), nil
}

// qrBitReader 以 MSB 优先方式按位读取数据码字。
type qrBitReader struct {
	data []byte
	pos  int
}

// read 读取 n 位并返回整数值。
func (r *qrBitReader) read(n int) (int, error) {
	if n < 0 || r.pos+n > len(r.data)*8 {
		return 0, fmt.Errorf("比特流读取越界: pos=%d n=%d", r.pos, n)
	}
	val := 0
	for i := 0; i < n; i++ {
		byteIndex := r.pos / 8
		bitIndex := 7 - (r.pos % 8)
		val = (val << 1) | int((r.data[byteIndex]>>bitIndex)&1)
		r.pos++
	}
	return val, nil
}

// remaining 返回尚未读取的比特数量。
func (r *qrBitReader) remaining() int {
	return len(r.data)*8 - r.pos
}
