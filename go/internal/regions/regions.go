// Package regions 节点名 → 地区识别。优先用国旗 emoji，其次用中英文关键词。
package regions

import (
	"regexp"
	"strconv"
	"strings"
)

// Names ISO → 中文名。
var Names = map[string]string{
	"US": "美国", "JP": "日本", "HK": "香港", "TW": "台湾", "SG": "新加坡", "KR": "韩国",
	"GB": "英国", "DE": "德国", "FR": "法国", "NL": "荷兰", "CA": "加拿大", "AU": "澳大利亚",
	"IN": "印度", "RU": "俄罗斯", "TR": "土耳其", "VN": "越南", "TH": "泰国", "MY": "马来西亚",
	"PH": "菲律宾", "ID": "印尼", "AE": "阿联酋", "BR": "巴西", "AR": "阿根廷", "CH": "瑞士",
	"SE": "瑞典", "NO": "挪威", "FI": "芬兰", "IE": "爱尔兰", "IT": "意大利", "ES": "西班牙",
	"PL": "波兰", "UA": "乌克兰", "MO": "澳门", "NZ": "新西兰", "ZA": "南非", "EG": "埃及",
	"MX": "墨西哥", "CL": "智利", "BD": "孟加拉", "PK": "巴基斯坦", "KZ": "哈萨克斯坦",
	"LU": "卢森堡", "AT": "奥地利", "BE": "比利时", "DK": "丹麦", "CZ": "捷克", "RO": "罗马尼亚",
	"PT": "葡萄牙", "GR": "希腊", "HU": "匈牙利", "BG": "保加利亚", "IL": "以色列", "SA": "沙特",
}

type flagEntry struct {
	iso  string
	flag string
}

var flagEntries = []flagEntry{
	{"US", "🇺🇸"}, {"JP", "🇯🇵"}, {"HK", "🇭🇰"}, {"TW", "🇹🇼"}, {"SG", "🇸🇬"}, {"KR", "🇰🇷"}, {"GB", "🇬🇧"},
	{"DE", "🇩🇪"}, {"FR", "🇫🇷"}, {"NL", "🇳🇱"}, {"CA", "🇨🇦"}, {"AU", "🇦🇺"}, {"IN", "🇮🇳"}, {"RU", "🇷🇺"},
	{"TR", "🇹🇷"}, {"VN", "🇻🇳"}, {"TH", "🇹🇭"}, {"MY", "🇲🇾"}, {"PH", "🇵🇭"}, {"ID", "🇮🇩"}, {"AE", "🇦🇪"},
	{"BR", "🇧🇷"}, {"AR", "🇦🇷"}, {"CH", "🇨🇭"}, {"SE", "🇸🇪"}, {"NO", "🇳🇴"}, {"FI", "🇫🇮"}, {"IE", "🇮🇪"},
	{"IT", "🇮🇹"}, {"ES", "🇪🇸"}, {"PL", "🇵🇱"}, {"UA", "🇺🇦"}, {"MO", "🇲🇴"}, {"NZ", "🇳🇿"}, {"ZA", "🇿🇦"},
	{"EG", "🇪🇬"}, {"MX", "🇲🇽"}, {"CL", "🇨🇱"}, {"BD", "🇧🇩"}, {"PK", "🇵🇰"}, {"KZ", "🇰🇿"}, {"LU", "🇱🇺"},
	{"AT", "🇦🇹"}, {"BE", "🇧🇪"}, {"DK", "🇩🇰"}, {"CZ", "🇨🇿"}, {"RO", "🇷🇴"}, {"PT", "🇵🇹"}, {"GR", "🇬🇷"},
	{"HU", "🇭🇺"}, {"BG", "🇧🇬"}, {"IL", "🇮🇱"}, {"SA", "🇸🇦"},
}

type kwEntry struct {
	iso string
	re  *regexp.Regexp
}

var kwEntries = []kwEntry{
	{"US", regexp.MustCompile(`(?i)美国|美西|美东|洛杉|圣何塞|硅谷|西雅图|芝加哥|达拉斯|纽约|\bUS\b|\bUSA\b|United States|America`)},
	{"JP", regexp.MustCompile(`(?i)日本|东京|大阪|\bJP\b|Japan|Tokyo|Osaka`)},
	{"HK", regexp.MustCompile(`(?i)香港|港|\bHK\b|Hong ?Kong`)},
	{"TW", regexp.MustCompile(`(?i)台湾|台灣|台北|\bTW\b|Taiwan`)},
	{"SG", regexp.MustCompile(`(?i)新加坡|狮城|\bSG\b|Singapore`)},
	{"KR", regexp.MustCompile(`(?i)韩国|首爾|首尔|\bKR\b|Korea`)},
	{"GB", regexp.MustCompile(`(?i)英国|伦敦|\bUK\b|\bGB\b|United Kingdom|London`)},
	{"DE", regexp.MustCompile(`(?i)德国|法兰克福|\bDE\b|Germany|Frankfurt`)},
	{"FR", regexp.MustCompile(`(?i)法国|巴黎|\bFR\b|France|Paris`)},
	{"NL", regexp.MustCompile(`(?i)荷兰|阿姆斯特丹|\bNL\b|Netherlands|Amsterdam`)},
	{"CA", regexp.MustCompile(`(?i)加拿大|多伦多|温哥华|\bCA\b|Canada|Toronto|Vancouver`)},
	{"AU", regexp.MustCompile(`(?i)澳大利亚|澳洲|悉尼|\bAU\b|Australia|Sydney`)},
	{"IN", regexp.MustCompile(`(?i)印度|孟买|\bIN\b|India|Mumbai`)},
	{"RU", regexp.MustCompile(`(?i)俄罗斯|莫斯科|\bRU\b|Russia|Moscow`)},
	{"TR", regexp.MustCompile(`(?i)土耳其|伊斯坦布尔|\bTR\b|Turkey|Istanbul`)},
	{"VN", regexp.MustCompile(`(?i)越南|河内|胡志明|\bVN\b|Vietnam`)},
	{"TH", regexp.MustCompile(`(?i)泰国|曼谷|\bTH\b|Thailand|Bangkok`)},
	{"MY", regexp.MustCompile(`(?i)马来西亚|吉隆坡|\bMY\b|Malaysia`)},
	{"PH", regexp.MustCompile(`(?i)菲律宾|马尼拉|\bPH\b|Philippines`)},
	{"ID", regexp.MustCompile(`(?i)印尼|印度尼西亚|雅加达|\bID\b|Indonesia|Jakarta`)},
	{"AE", regexp.MustCompile(`(?i)阿联酋|迪拜|\bAE\b|UAE|Dubai`)},
	{"BR", regexp.MustCompile(`(?i)巴西|圣保罗|\bBR\b|Brazil`)},
	{"AR", regexp.MustCompile(`(?i)阿根廷|\bAR\b|Argentina`)},
	{"CH", regexp.MustCompile(`(?i)瑞士|苏黎世|\bCH\b|Switzerland|Zurich`)},
	{"SE", regexp.MustCompile(`(?i)瑞典|斯德哥尔摩|\bSE\b|Sweden`)},
	{"NO", regexp.MustCompile(`(?i)挪威|\bNO\b|Norway`)},
	{"FI", regexp.MustCompile(`(?i)芬兰|赫尔辛基|\bFI\b|Finland`)},
	{"IE", regexp.MustCompile(`(?i)爱尔兰|都柏林|\bIE\b|Ireland|Dublin`)},
	{"IT", regexp.MustCompile(`(?i)意大利|米兰|\bIT\b|Italy|Milan`)},
	{"ES", regexp.MustCompile(`(?i)西班牙|马德里|\bES\b|Spain|Madrid`)},
	{"PL", regexp.MustCompile(`(?i)波兰|华沙|\bPL\b|Poland`)},
	{"UA", regexp.MustCompile(`(?i)乌克兰|\bUA\b|Ukraine`)},
	{"MO", regexp.MustCompile(`(?i)澳门|澳門|\bMO\b|Macao|Macau`)},
	{"NZ", regexp.MustCompile(`(?i)新西兰|\bNZ\b|New Zealand`)},
	{"ZA", regexp.MustCompile(`(?i)南非|约翰内斯堡|\bZA\b|South Africa`)},
	{"EG", regexp.MustCompile(`(?i)埃及|开罗|\bEG\b|Egypt|Cairo`)},
	{"MX", regexp.MustCompile(`(?i)墨西哥|\bMX\b|Mexico`)},
	{"CL", regexp.MustCompile(`(?i)智利|\bCL\b|Chile`)},
	{"BD", regexp.MustCompile(`(?i)孟加拉|\bBD\b|Bangladesh`)},
	{"PK", regexp.MustCompile(`(?i)巴基斯坦|\bPK\b|Pakistan`)},
	{"KZ", regexp.MustCompile(`(?i)哈萨克斯坦|\bKZ\b|Kazakhstan`)},
	{"LU", regexp.MustCompile(`(?i)卢森堡|\bLU\b|Luxembourg`)},
	{"AT", regexp.MustCompile(`(?i)奥地利|维也纳|\bAT\b|Austria|Vienna`)},
	{"BE", regexp.MustCompile(`(?i)比利时|\bBE\b|Belgium`)},
	{"DK", regexp.MustCompile(`(?i)丹麦|\bDK\b|Denmark`)},
	{"CZ", regexp.MustCompile(`(?i)捷克|\bCZ\b|Czech`)},
	{"RO", regexp.MustCompile(`(?i)罗马尼亚|\bRO\b|Romania`)},
	{"PT", regexp.MustCompile(`(?i)葡萄牙|里斯本|\bPT\b|Portugal|Lisbon`)},
	{"GR", regexp.MustCompile(`(?i)希腊|雅典|\bGR\b|Greece|Athens`)},
	{"HU", regexp.MustCompile(`(?i)匈牙利|\bHU\b|Hungary`)},
	{"BG", regexp.MustCompile(`(?i)保加利亚|\bBG\b|Bulgaria`)},
	{"IL", regexp.MustCompile(`(?i)以色列|\bIL\b|Israel`)},
	{"SA", regexp.MustCompile(`(?i)沙特|\bSA\b|Saudi`)},
}

var (
	specialRe = regexp.MustCompile(`(?i)直连|家宽|原生| 解锁|流媒体|游戏|专线|_backup|剩余|流量|到期|官网|t.me|有效期|expire|traffic`)
	infoRe    = regexp.MustCompile(`(?i)剩余|流量|到期|过期|有效期|官网|客服|t\.me|telegram|expire|traffic|重置|套餐|邀请|返利|折扣|群`)
	multRe    = regexp.MustCompile(`(?:^|[\s|_\-\[\(（【])(\d+(?:\.\d+)?)\s*(?:[xX×](?:$|[\s|_\-\]\)）】])|倍)`)
)

// Name 返回 ISO 对应的中文名；未知时原样返回 ISO。
func Name(iso string) string {
	iso = strings.ToUpper(strings.TrimSpace(iso))
	if n, ok := Names[iso]; ok {
		return n
	}
	return iso
}

// Classify 返回 (iso, zhName)；无法识别返回 ("", "")。
func Classify(name string) (string, string) {
	for _, f := range flagEntries {
		if strings.Contains(name, f.flag) {
			return f.iso, Name(f.iso)
		}
	}
	if infoRe.MatchString(name) {
		return "", ""
	}
	for _, kw := range kwEntries {
		if kw.re.MatchString(name) {
			return kw.iso, Name(kw.iso)
		}
	}
	return "", ""
}

// Multiplier 解析节点名开头的倍率（如 "2x"、"0.5倍"），无倍率返回 (0, false)。
func Multiplier(name string) (float64, bool) {
	m := multRe.FindStringSubmatch(name)
	if len(m) < 2 {
		return 0, false
	}
	f, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false
	}
	return f, true
}

// IsMetaNode 判断是否为机场信息节点（剩余流量、到期时间等），不是真节点。
func IsMetaNode(name string) bool {
	if !specialRe.MatchString(name) {
		return false
	}
	iso, _ := Classify(name)
	return iso == ""
}
