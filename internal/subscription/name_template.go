package subscription

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxNameTemplateBytes = 512

// regionInfo 描述可识别的地区代码、中文名称与别名。
type regionInfo struct {
	code    string
	zh      string
	aliases []string
}

// regionTable 保存常见地区的中英文名称与国家代码映射。
var regionTable = []regionInfo{
	{code: "JP", zh: "日本", aliases: []string{"japan", "东京", "tokyo", "大阪", "osaka"}},
	{code: "US", zh: "美国", aliases: []string{"usa", "united states", "america", "洛杉矶", "los angeles", "硅谷", "seattle", "纽约", "new york"}},
	{code: "HK", zh: "香港", aliases: []string{"hong kong", "hongkong"}},
	{code: "TW", zh: "台湾", aliases: []string{"taiwan", "台北", "taipei"}},
	{code: "MO", zh: "澳门", aliases: []string{"macau", "macao"}},
	{code: "SG", zh: "新加坡", aliases: []string{"singapore"}},
	{code: "KR", zh: "韩国", aliases: []string{"south korea", "korea", "首尔", "seoul"}},
	{code: "KP", zh: "朝鲜", aliases: []string{"north korea"}},
	{code: "GB", zh: "英国", aliases: []string{"uk", "united kingdom", "britain", "england", "伦敦", "london"}},
	{code: "DE", zh: "德国", aliases: []string{"germany", "法兰克福", "frankfurt"}},
	{code: "FR", zh: "法国", aliases: []string{"france", "巴黎", "paris"}},
	{code: "NL", zh: "荷兰", aliases: []string{"netherlands", "holland", "阿姆斯特丹", "amsterdam"}},
	{code: "RU", zh: "俄罗斯", aliases: []string{"russia", "莫斯科", "moscow"}},
	{code: "CA", zh: "加拿大", aliases: []string{"canada", "多伦多", "toronto"}},
	{code: "AU", zh: "澳大利亚", aliases: []string{"australia", "悉尼", "sydney"}},
	{code: "IN", zh: "印度", aliases: []string{"india", "孟买", "mumbai"}},
	{code: "TR", zh: "土耳其", aliases: []string{"turkey", "türkiye"}},
	{code: "BR", zh: "巴西", aliases: []string{"brazil"}},
	{code: "AR", zh: "阿根廷", aliases: []string{"argentina"}},
	{code: "IT", zh: "意大利", aliases: []string{"italy", "米兰", "milan"}},
	{code: "ES", zh: "西班牙", aliases: []string{"spain"}},
	{code: "CH", zh: "瑞士", aliases: []string{"switzerland"}},
	{code: "SE", zh: "瑞典", aliases: []string{"sweden"}},
	{code: "FI", zh: "芬兰", aliases: []string{"finland"}},
	{code: "NO", zh: "挪威", aliases: []string{"norway"}},
	{code: "DK", zh: "丹麦", aliases: []string{"denmark"}},
	{code: "PL", zh: "波兰", aliases: []string{"poland"}},
	{code: "UA", zh: "乌克兰", aliases: []string{"ukraine"}},
	{code: "IE", zh: "爱尔兰", aliases: []string{"ireland"}},
	{code: "BE", zh: "比利时", aliases: []string{"belgium"}},
	{code: "AT", zh: "奥地利", aliases: []string{"austria"}},
	{code: "CZ", zh: "捷克", aliases: []string{"czech", "czechia"}},
	{code: "RO", zh: "罗马尼亚", aliases: []string{"romania"}},
	{code: "IL", zh: "以色列", aliases: []string{"israel"}},
	{code: "AE", zh: "阿联酋", aliases: []string{"uae", "united arab emirates", "dubai", "迪拜"}},
	{code: "SA", zh: "沙特", aliases: []string{"saudi", "saudi arabia"}},
	{code: "TH", zh: "泰国", aliases: []string{"thailand"}},
	{code: "VN", zh: "越南", aliases: []string{"vietnam", "viet nam"}},
	{code: "MY", zh: "马来西亚", aliases: []string{"malaysia"}},
	{code: "ID", zh: "印度尼西亚", aliases: []string{"indonesia", "印尼"}},
	{code: "PH", zh: "菲律宾", aliases: []string{"philippines"}},
	{code: "NZ", zh: "新西兰", aliases: []string{"new zealand"}},
	{code: "MX", zh: "墨西哥", aliases: []string{"mexico"}},
	{code: "CL", zh: "智利", aliases: []string{"chile"}},
	{code: "ZA", zh: "南非", aliases: []string{"south africa"}},
	{code: "EG", zh: "埃及", aliases: []string{"egypt"}},
	{code: "GR", zh: "希腊", aliases: []string{"greece"}},
	{code: "PT", zh: "葡萄牙", aliases: []string{"portugal"}},
	{code: "IS", zh: "冰岛", aliases: []string{"iceland"}},
	{code: "EE", zh: "爱沙尼亚", aliases: []string{"estonia"}},
	{code: "LV", zh: "拉脱维亚", aliases: []string{"latvia"}},
	{code: "LT", zh: "立陶宛", aliases: []string{"lithuania"}},
	{code: "LU", zh: "卢森堡", aliases: []string{"luxembourg"}},
	{code: "BG", zh: "保加利亚", aliases: []string{"bulgaria"}},
	{code: "HU", zh: "匈牙利", aliases: []string{"hungary"}},
	{code: "HR", zh: "克罗地亚", aliases: []string{"croatia"}},
	{code: "RS", zh: "塞尔维亚", aliases: []string{"serbia"}},
	{code: "SK", zh: "斯洛伐克", aliases: []string{"slovakia"}},
	{code: "SI", zh: "斯洛文尼亚", aliases: []string{"slovenia"}},
	{code: "BY", zh: "白俄罗斯", aliases: []string{"belarus"}},
	{code: "KZ", zh: "哈萨克斯坦", aliases: []string{"kazakhstan"}},
	{code: "PK", zh: "巴基斯坦", aliases: []string{"pakistan"}},
	{code: "BD", zh: "孟加拉", aliases: []string{"bangladesh"}},
	{code: "LK", zh: "斯里兰卡", aliases: []string{"sri lanka"}},
	{code: "MM", zh: "缅甸", aliases: []string{"myanmar"}},
	{code: "KH", zh: "柬埔寨", aliases: []string{"cambodia"}},
	{code: "LA", zh: "老挝", aliases: []string{"laos"}},
	{code: "MN", zh: "蒙古", aliases: []string{"mongolia"}},
	{code: "NP", zh: "尼泊尔", aliases: []string{"nepal"}},
	{code: "BN", zh: "文莱", aliases: []string{"brunei"}},
	{code: "CN", zh: "中国", aliases: []string{"china", "mainland"}},
	{code: "IR", zh: "伊朗", aliases: []string{"iran"}},
	{code: "IQ", zh: "伊拉克", aliases: []string{"iraq"}},
	{code: "QA", zh: "卡塔尔", aliases: []string{"qatar"}},
	{code: "KW", zh: "科威特", aliases: []string{"kuwait"}},
	{code: "OM", zh: "阿曼", aliases: []string{"oman"}},
	{code: "BH", zh: "巴林", aliases: []string{"bahrain"}},
	{code: "JO", zh: "约旦", aliases: []string{"jordan"}},
	{code: "LB", zh: "黎巴嫩", aliases: []string{"lebanon"}},
	{code: "CY", zh: "塞浦路斯", aliases: []string{"cyprus"}},
	{code: "MT", zh: "马耳他", aliases: []string{"malta"}},
	{code: "AL", zh: "阿尔巴尼亚", aliases: []string{"albania"}},
	{code: "MD", zh: "摩尔多瓦", aliases: []string{"moldova"}},
	{code: "GE", zh: "格鲁吉亚", aliases: []string{"georgia"}},
	{code: "AM", zh: "亚美尼亚", aliases: []string{"armenia"}},
	{code: "AZ", zh: "阿塞拜疆", aliases: []string{"azerbaijan"}},
	{code: "UZ", zh: "乌兹别克斯坦", aliases: []string{"uzbekistan"}},
	{code: "AF", zh: "阿富汗", aliases: []string{"afghanistan"}},
	{code: "NG", zh: "尼日利亚", aliases: []string{"nigeria"}},
	{code: "KE", zh: "肯尼亚", aliases: []string{"kenya"}},
	{code: "MA", zh: "摩洛哥", aliases: []string{"morocco"}},
	{code: "TN", zh: "突尼斯", aliases: []string{"tunisia"}},
	{code: "DZ", zh: "阿尔及利亚", aliases: []string{"algeria"}},
	{code: "GH", zh: "加纳", aliases: []string{"ghana"}},
	{code: "ET", zh: "埃塞俄比亚", aliases: []string{"ethiopia"}},
	{code: "TZ", zh: "坦桑尼亚", aliases: []string{"tanzania"}},
	{code: "CO", zh: "哥伦比亚", aliases: []string{"colombia"}},
	{code: "PE", zh: "秘鲁", aliases: []string{"peru"}},
	{code: "VE", zh: "委内瑞拉", aliases: []string{"venezuela"}},
	{code: "EC", zh: "厄瓜多尔", aliases: []string{"ecuador"}},
	{code: "BO", zh: "玻利维亚", aliases: []string{"bolivia"}},
	{code: "PY", zh: "巴拉圭", aliases: []string{"paraguay"}},
	{code: "UY", zh: "乌拉圭", aliases: []string{"uruguay"}},
	{code: "PA", zh: "巴拿马", aliases: []string{"panama"}},
	{code: "CR", zh: "哥斯达黎加", aliases: []string{"costa rica"}},
	{code: "GT", zh: "危地马拉", aliases: []string{"guatemala"}},
	{code: "CU", zh: "古巴", aliases: []string{"cuba"}},
	{code: "DO", zh: "多米尼加", aliases: []string{"dominican republic"}},
	{code: "PR", zh: "波多黎各", aliases: []string{"puerto rico"}},
	{code: "JM", zh: "牙买加", aliases: []string{"jamaica"}},
}

// regionAlias 保存按长度排序后的地区别名及所属地区索引。
type regionAlias struct {
	text  string
	lower string
	ascii bool
	index int
}

var regionAliases = buildRegionAliases()

var nameTemplatePlaceholder = regexp.MustCompile(`\{(?:name|region|flag|index|rate)\}`)

var ratePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:rate|multiplier|倍率)\s*[:=]?\s*(\d+(?:\.\d+)?)\s*(?:x|×|倍)?`),
	regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(\d+(?:\.\d+)?)\s*(?:x|×|倍)(?:[^a-z]|$)`),
	regexp.MustCompile(`(?i)(?:^|[^a-z0-9])[x×]\s*(\d+(?:\.\d+)?)(?:[^0-9.]|$)`),
}

// buildRegionAliases 汇总地区中文名、代码和英文别名并按长度降序排列。
func buildRegionAliases() []regionAlias {
	out := []regionAlias{}
	for index, region := range regionTable {
		values := append([]string{region.zh, region.code}, region.aliases...)
		for _, value := range values {
			ascii := isASCII(value)
			out = append(out, regionAlias{text: value, lower: strings.ToLower(value), ascii: ascii, index: index})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return utf8.RuneCountInString(out[i].text) > utf8.RuneCountInString(out[j].text)
	})
	return out
}

// isASCII 判断文本是否仅包含 ASCII 字符。
func isASCII(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
			return false
		}
	}
	return true
}

// isASCIILetter 判断字符是否为 ASCII 字母。
func isASCIILetter(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}

// containsAlias 在忽略大小写的文本中按字母边界查找英文地区别名。
func containsAlias(name, alias string) bool {
	offset := 0
	for {
		pos := strings.Index(name[offset:], alias)
		if pos < 0 {
			return false
		}
		start := offset + pos
		end := start + len(alias)
		leftOK := start == 0 || !isASCIILetter(rune(name[start-1]))
		rightOK := end == len(name) || !isASCIILetter(rune(name[end]))
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
		if offset >= len(name) {
			return false
		}
	}
}

// findRegionByCode 按国家代码查找地区信息。
func findRegionByCode(code string) (regionInfo, bool) {
	for _, region := range regionTable {
		if region.code == code {
			return region, true
		}
	}
	return regionInfo{}, false
}

// regionFromFlag 从名称中的国旗表情识别地区。
func regionFromFlag(name string) (regionInfo, bool) {
	runes := []rune(name)
	for i := 0; i+1 < len(runes); i++ {
		if !isRegionalIndicator(runes[i]) || !isRegionalIndicator(runes[i+1]) {
			continue
		}
		code := string([]rune{runes[i] - 0x1F1E6 + 'A', runes[i+1] - 0x1F1E6 + 'A'})
		if region, ok := findRegionByCode(code); ok {
			return region, true
		}
		i++
	}
	return regionInfo{}, false
}

// isRegionalIndicator 判断字符是否属于国旗区域指示符。
func isRegionalIndicator(r rune) bool {
	return r >= 0x1F1E6 && r <= 0x1F1FF
}

// detectRegion 从节点名称中识别国旗或中英文地区信息。
func detectRegion(name string) (regionInfo, bool) {
	if region, ok := regionFromFlag(name); ok {
		return region, true
	}
	lower := strings.ToLower(name)
	for _, alias := range regionAliases {
		matched := containsAlias(lower, alias.lower)
		if !alias.ascii {
			matched = strings.Contains(name, alias.text)
		}
		if matched {
			return regionTable[alias.index], true
		}
	}
	return regionInfo{}, false
}

// flagForCode 将两字母国家代码转换为国旗表情。
func flagForCode(code string) string {
	if len(code) != 2 {
		return ""
	}
	runes := []rune(strings.ToUpper(code))
	if !isASCIILetter(runes[0]) || !isASCIILetter(runes[1]) {
		return ""
	}
	return string([]rune{0x1F1E6 + runes[0] - 'A', 0x1F1E6 + runes[1] - 'A'})
}

// detectRate 从节点名称中识别常见中英文倍率写法并统一为数字加 x。
func detectRate(name string) string {
	for _, pattern := range ratePatterns {
		match := pattern.FindStringSubmatch(name)
		if len(match) < 2 {
			continue
		}
		value, err := strconv.ParseFloat(match[1], 64)
		if err != nil {
			return match[1] + "x"
		}
		return strconv.FormatFloat(value, 'f', -1, 64) + "x"
	}
	return ""
}

// validateNameTemplate 校验命名模板长度、控制字符与占位符合法性。
func validateNameTemplate(template string) error {
	if template == "" {
		return nil
	}
	if len(template) > maxNameTemplateBytes {
		return errors.New("name template too long")
	}
	if strings.IndexFunc(template, unicode.IsControl) >= 0 {
		return errors.New("name template contains control characters")
	}
	rest := nameTemplatePlaceholder.ReplaceAllString(template, "")
	if strings.ContainsAny(rest, "{}") {
		return errors.New("invalid name template placeholder")
	}
	return nil
}

// renderNameTemplate 按占位符渲染单个节点名称，未知地区时返回原名兜底。
func renderNameTemplate(template, original string, index int) string {
	region, hasRegion := detectRegion(original)
	needsRegion := strings.Contains(template, "{region}") || strings.Contains(template, "{flag}")
	if needsRegion && !hasRegion {
		return original
	}
	replacer := strings.NewReplacer(
		"{name}", original,
		"{region}", region.zh,
		"{flag}", flagForCode(region.code),
		"{index}", fmt.Sprintf("%02d", index),
		"{rate}", detectRate(original),
	)
	rendered := replacer.Replace(template)
	rendered = strings.Join(strings.Fields(rendered), " ")
	if rendered == "" {
		return original
	}
	return rendered
}

// truncateNameBytes 按 UTF-8 字符边界截断名称到指定字节上限。
func truncateNameBytes(name string, limit int) string {
	if len(name) <= limit {
		return name
	}
	if limit <= 0 {
		return ""
	}
	bytes := []byte(name)[:limit]
	for len(bytes) > 0 && !utf8.Valid(bytes) {
		bytes = bytes[:len(bytes)-1]
	}
	return string(bytes)
}

// makeUniqueName 为渲染后的名称追加稳定序号，确保输出名称唯一。
func makeUniqueName(name string, used map[string]bool) string {
	base := truncateNameBytes(name, maxNameTemplateBytes)
	if !used[base] {
		return base
	}
	for seq := 2; ; seq++ {
		suffix := " " + strconv.Itoa(seq)
		candidate := truncateNameBytes(base, maxNameTemplateBytes-len(suffix)) + suffix
		if !used[candidate] {
			return candidate
		}
	}
}

// applyNameTemplate 按模板批量改写节点展示名，空模板保持原名不变。
func applyNameTemplate(nodes []Node, template string) []Node {
	if template == "" {
		return nodes
	}
	used := map[string]bool{}
	for i := range nodes {
		original := text(nodes[i]["name"])
		name := renderNameTemplate(template, original, i+1)
		name = makeUniqueName(name, used)
		nodes[i]["name"] = name
		used[name] = true
	}
	return nodes
}
