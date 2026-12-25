package strm

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Subtitle 是 STRM 同目录下的外挂字幕。
type Subtitle struct {
	Path     string
	Format   string // srt / ass / ssa / vtt
	Title    string // 具体语言名，如「日语」「简体中文」「法语」
	Language string // ISO 639-2：chi / eng / jpn / fre / ger / kor ...
}

var subtitleExts = map[string]bool{
	".srt": true,
	".ass": true,
	".ssa": true,
	".vtt": true,
}

// FindSubtitles 查找与 STRM 同名的外挂字幕。
// 支持：
//
//	movie.strm + movie.ass
//	movie.strm + movie.chs.srt
//	movie.strm + movie.zh-CN.vtt
//	movie.strm + movie.jpn.ass
func FindSubtitles(strmPath string) []Subtitle {
	if strmPath == "" {
		return nil
	}
	dir := filepath.Dir(strmPath)
	base := filepath.Base(strmPath)
	stem := strings.TrimSuffix(base, filepath.Ext(base))

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	out := make([]Subtitle, 0, 2)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if !subtitleExts[ext] {
			continue
		}
		nameStem := strings.TrimSuffix(name, filepath.Ext(name))
		if nameStem != stem && !strings.HasPrefix(nameStem, stem+".") {
			continue
		}
		suffix := strings.TrimPrefix(strings.TrimPrefix(nameStem, stem), ".")
		lang, title := subtitleMeta(suffix, stem)
		out = append(out, Subtitle{
			Path:     filepath.Join(dir, name),
			Format:   strings.TrimPrefix(ext, "."),
			Title:    title,
			Language: lang,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

type subtitleLang struct {
	Code string // 规范 ISO 639-2/B 代码，客户端 srclang / Language 使用
	Name string // 具体语言显示名
}

// subtitleLangTable 覆盖 ISO 639-1/639-2 标准代码、BCP-47 地区码、
// 以及发布组常用的简写。key 统一小写。
var subtitleLangTable = map[string]subtitleLang{
	// 中文及其简繁/地区写法
	"chi": {"chi", "中文"}, "zho": {"chi", "中文"}, "zh": {"chi", "中文"},
	"chs": {"chi", "简体中文"}, "zh-cn": {"chi", "简体中文"}, "zh-hans": {"chi", "简体中文"},
	"zh_cn": {"chi", "简体中文"}, "sc": {"chi", "简体中文"}, "cn": {"chi", "简体中文"},
	"cht": {"chi", "繁体中文"}, "zh-tw": {"chi", "繁体中文"}, "zh-hant": {"chi", "繁体中文"},
	"zh_tw": {"chi", "繁体中文"}, "tc": {"chi", "繁体中文"}, "tw": {"chi", "繁体中文"},
	"zh-hk": {"chi", "繁体中文"}, "hk": {"chi", "繁体中文"},
	"yue": {"yue", "粤语"},

	// 常见外语
	"eng": {"eng", "英语"}, "en": {"eng", "英语"}, "english": {"eng", "英语"},
	"jpn": {"jpn", "日语"}, "ja": {"jpn", "日语"}, "japanese": {"jpn", "日语"},
	"kor": {"kor", "韩语"}, "ko": {"kor", "韩语"}, "korean": {"kor", "韩语"},
	"fre": {"fre", "法语"}, "fra": {"fre", "法语"}, "fr": {"fre", "法语"}, "french": {"fre", "法语"},
	"ger": {"ger", "德语"}, "deu": {"ger", "德语"}, "de": {"ger", "德语"}, "german": {"ger", "德语"},
	"spa": {"spa", "西班牙语"}, "es": {"spa", "西班牙语"}, "spanish": {"spa", "西班牙语"},
	"ita": {"ita", "意大利语"}, "it": {"ita", "意大利语"}, "italian": {"ita", "意大利语"},
	"por": {"por", "葡萄牙语"}, "pt": {"por", "葡萄牙语"}, "portuguese": {"por", "葡萄牙语"},
	"pt-br": {"por", "葡萄牙语（巴西）"}, "por-br": {"por", "葡萄牙语（巴西）"},
	"es-mx": {"spa", "西班牙语（拉丁美洲）"}, "es-la": {"spa", "西班牙语（拉丁美洲）"},
	"rus": {"rus", "俄语"}, "ru": {"rus", "俄语"}, "russian": {"rus", "俄语"},
	"ara": {"ara", "阿拉伯语"}, "ar": {"ara", "阿拉伯语"}, "arabic": {"ara", "阿拉伯语"},
	"tha": {"tha", "泰语"}, "th": {"tha", "泰语"}, "thai": {"tha", "泰语"},
	"ind": {"ind", "印度尼西亚语"}, "id": {"ind", "印度尼西亚语"}, "indonesian": {"ind", "印度尼西亚语"},
	"vie": {"vie", "越南语"}, "vi": {"vie", "越南语"}, "vietnamese": {"vie", "越南语"},
	"pol": {"pol", "波兰语"}, "pl": {"pol", "波兰语"}, "polish": {"pol", "波兰语"},
	"may": {"may", "马来语"}, "ms": {"may", "马来语"}, "malay": {"may", "马来语"},
	"hin": {"hin", "印地语"}, "hi": {"hin", "印地语"}, "hindi": {"hin", "印地语"},
	"tur": {"tur", "土耳其语"}, "tr": {"tur", "土耳其语"}, "turkish": {"tur", "土耳其语"},
	"dut": {"dut", "荷兰语"}, "nld": {"dut", "荷兰语"}, "nl": {"dut", "荷兰语"}, "dutch": {"dut", "荷兰语"},
	"swe": {"swe", "瑞典语"}, "sv": {"swe", "瑞典语"}, "swedish": {"swe", "瑞典语"},
	"dan": {"dan", "丹麦语"}, "da": {"dan", "丹麦语"}, "danish": {"dan", "丹麦语"},
	"fin": {"fin", "芬兰语"}, "fi": {"fin", "芬兰语"}, "finnish": {"fin", "芬兰语"},
	"nor": {"nor", "挪威语"}, "no": {"nor", "挪威语"}, "norwegian": {"nor", "挪威语"},
	"cze": {"cze", "捷克语"}, "ces": {"cze", "捷克语"}, "cs": {"cze", "捷克语"},
	"hun": {"hun", "匈牙利语"}, "hu": {"hun", "匈牙利语"},
	"gre": {"gre", "希腊语"}, "ell": {"gre", "希腊语"}, "el": {"gre", "希腊语"},
	"heb": {"heb", "希伯来语"}, "he": {"heb", "希伯来语"},
	"rum": {"rum", "罗马尼亚语"}, "ron": {"rum", "罗马尼亚语"}, "ro": {"rum", "罗马尼亚语"},
	"ukr": {"ukr", "乌克兰语"}, "uk": {"ukr", "乌克兰语"},
	"cat": {"cat", "加泰罗尼亚语"}, "ca": {"cat", "加泰罗尼亚语"},
	"bul": {"bul", "保加利亚语"}, "bg": {"bul", "保加利亚语"},
	"hrv": {"hrv", "克罗地亚语"}, "hr": {"hrv", "克罗地亚语"},
	"slo": {"slo", "斯洛伐克语"}, "slk": {"slo", "斯洛伐克语"}, "sk": {"slo", "斯洛伐克语"},
	"slv": {"slv", "斯洛文尼亚语"}, "sl": {"slv", "斯洛文尼亚语"},
	"srp": {"srp", "塞尔维亚语"}, "sr": {"srp", "塞尔维亚语"},
	"fas": {"fas", "波斯语"}, "per": {"fas", "波斯语"}, "fa": {"fas", "波斯语"},
}

// 中文语言关键词：文件名里可能直接写中文，不一定有单独的代码后缀。
var subtitleChineseLabels = []struct {
	word string
	lang subtitleLang
}{
	{"简体", subtitleLang{"chi", "简体中文"}},
	{"简中", subtitleLang{"chi", "简体中文"}},
	{"繁体", subtitleLang{"chi", "繁体中文"}},
	{"繁中", subtitleLang{"chi", "繁体中文"}},
	{"中文字幕", subtitleLang{"chi", "中文"}},
	{"中文", subtitleLang{"chi", "中文"}},
	{"日语", subtitleLang{"jpn", "日语"}},
	{"日文", subtitleLang{"jpn", "日语"}},
	{"韩语", subtitleLang{"kor", "韩语"}},
	{"韩文", subtitleLang{"kor", "韩语"}},
	{"英语", subtitleLang{"eng", "英语"}},
	{"英文", subtitleLang{"eng", "英语"}},
}

func subtitleMeta(suffix, stem string) (lang, title string) {
	lowSuffix := strings.ToLower(suffix)
	if found := chineseLabelIn(lowSuffix); found.Code != "" {
		lang, title = found.Code, found.Name
	} else if found := parseSubtitleTokens(suffix); found.Code != "" {
		lang, title = found.Code, found.Name
	}

	// 没有语言后缀时，从完整文件名猜一下。
	// 有后缀（如 004.fre）但识别不出语言时，不能拿整部片名兜底：
	// 片名里常带“中文字幕”，会把法语/德语轨道全误标成中文。
	if lang == "" && suffix == "" {
		if found := chineseLabelIn(strings.ToLower(stem)); found.Code != "" {
			lang, title = found.Code, found.Name
		}
	}

	if title == "" {
		if suffix == "" {
			switch lang {
			case "chi":
				title = "中文字幕"
			case "eng":
				title = "英语"
			case "jpn":
				title = "日语"
			case "kor":
				title = "韩语"
			default:
				title = "字幕"
			}
		} else {
			title = suffix
		}
	}
	return lang, title
}

func chineseLabelIn(low string) subtitleLang {
	for _, item := range subtitleChineseLabels {
		if strings.Contains(low, item.word) {
			return item.lang
		}
	}
	return subtitleLang{}
}

// parseSubtitleTokens 按分隔符拆出语言代码，把标准代码替换成具体语言名，
// 其余标记（如 Forced、SDH、发布组前缀）原样保留。
// 用 token 精确匹配而不是子串包含，避免 "en" 误伤 "ben"、"sc" 误伤 "asc" 等。
func parseSubtitleTokens(suffix string) subtitleLang {
	parts := strings.FieldsFunc(suffix, func(r rune) bool {
		return r == '.' || r == '_' || r == '-' || r == ' ' || r == '[' || r == ']' || r == '(' || r == ')'
	})
	var result subtitleLang
	out := make([]string, 0, len(parts))
	for i := 0; i < len(parts); i++ {
		// 优先尝试两段组合，如 zh-CN / pt-BR / es-MX。
		if i+1 < len(parts) {
			if l, ok := subtitleLangTable[strings.ToLower(parts[i]+"-"+parts[i+1])]; ok {
				result = l
				out = append(out, l.Name)
				i++
				continue
			}
		}
		key := strings.ToLower(parts[i])
		if l, ok := subtitleLangTable[key]; ok {
			result = l
			out = append(out, l.Name)
			continue
		}
		out = append(out, parts[i])
	}
	if result.Code == "" {
		return subtitleLang{}
	}
	result.Name = strings.Join(out, ".")
	return result
}
