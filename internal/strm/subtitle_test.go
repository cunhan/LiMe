package strm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindSubtitles(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("movie.strm")
	write("movie.ass")
	write("movie.chs.srt")
	write("movie.en.vtt")
	write("other.ass")

	subs := FindSubtitles(filepath.Join(dir, "movie.strm"))
	if len(subs) != 3 {
		t.Fatalf("subtitles = %+v", subs)
	}
	if subs[0].Format != "ass" || subs[1].Format != "srt" || subs[2].Format != "vtt" {
		t.Fatalf("order = %+v", subs)
	}
	if subs[0].Language != "" || subs[1].Language != "chi" || subs[2].Language != "eng" {
		t.Fatalf("languages = %+v", subs)
	}
	if subs[1].Title != "简体中文" || subs[2].Title != "英语" {
		t.Fatalf("titles = %+v", subs)
	}
}

// 片名里带“中文字幕”时，不能把法语/德语等有语言后缀的外挂字幕也猜成中文；
// 标准代码应识别成具体语言，而不是把裸代码当标题。
func TestFindSubtitlesSuffixDoesNotFallbackToTitle(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("电影 中文字幕.strm")
	write("电影 中文字幕.chs.srt")
	write("电影 中文字幕.004.fre.srt")

	subs := FindSubtitles(filepath.Join(dir, "电影 中文字幕.strm"))
	got := map[string]string{}
	for _, s := range subs {
		got[s.Title] = s.Language
	}
	if got["简体中文"] != "chi" {
		t.Fatalf("chs language = %+v, want chi", got)
	}
	if got["004.法语"] != "fre" {
		t.Fatalf("fre subtitle = %+v, want 004.法语 / fre", got)
	}
}

func TestSubtitleStandardLanguageCodes(t *testing.T) {
	cases := []struct {
		suffix string
		lang   string
		title  string
	}{
		{"jpn", "jpn", "日语"},
		{"ja", "jpn", "日语"},
		{"chs", "chi", "简体中文"},
		{"zh-CN", "chi", "简体中文"},
		{"cht", "chi", "繁体中文"},
		{"zh-TW", "chi", "繁体中文"},
		{"en", "eng", "英语"},
		{"fre", "fre", "法语"},
		{"fra", "fre", "法语"},
		{"ger", "ger", "德语"},
		{"spa", "spa", "西班牙语"},
		{"pt-BR", "por", "葡萄牙语（巴西）"},
		{"rus", "rus", "俄语"},
		{"ara", "ara", "阿拉伯语"},
		{"ind", "ind", "印度尼西亚语"},
		{"tha", "tha", "泰语"},
		{"vie", "vie", "越南语"},
		{"pol", "pol", "波兰语"},
		{"may", "may", "马来语"},
		{"kor", "kor", "韩语"},
		{"CR_English", "eng", "CR.英语"},
		{"eng.SDH", "eng", "英语.SDH"},
		{"简体", "chi", "简体中文"},
		{"日语", "jpn", "日语"},
	}
	for _, c := range cases {
		lang, title := subtitleMeta(c.suffix, "movie")
		if lang != c.lang || title != c.title {
			t.Errorf("subtitleMeta(%q) = (%q, %q), want (%q, %q)",
				c.suffix, lang, title, c.lang, c.title)
		}
	}
}

// 未知后缀不应因为包含 "en" 等子串被误判为英语。
func TestSubtitleUnknownCodeNotMisclassified(t *testing.T) {
	for _, suffix := range []string{"ben", "fil", "xxx", "004"} {
		lang, title := subtitleMeta(suffix, "movie")
		if lang != "" || title != suffix {
			t.Errorf("subtitleMeta(%q) = (%q, %q), want empty lang and original title",
				suffix, lang, title)
		}
	}
}
