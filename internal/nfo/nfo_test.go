package nfo

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleNFO = `<?xml version="1.0" encoding="UTF-8" ?>
<movie>
  <title><![CDATA[SONE-846 绝顶高潮 最强女优]]></title>
  <originaltitle><![CDATA[SONE-846 絶頂の向こう側へ]]></originaltitle>
  <plot><![CDATA[剧情简介]]></plot>
  <year>2025</year>
  <runtime>172</runtime>
  <mpaa>JP-18+</mpaa>
  <rating>9.3</rating>
  <genre>巨根</genre>
  <genre>痴女</genre>
  <genre>片商: S1 NO.1 STYLE</genre>
  <genre>发行: S1 NO.1 STYLE</genre>
  <genre>巨根</genre>
  <studio>S1 NO.1 STYLE</studio>
  <director>苺原</director>
  <actor>
    <name>瀬戸環奈</name>
    <type>Actor</type>
  </actor>
  <poster>poster.jpg</poster>
  <thumb>thumb.jpg</thumb>
  <fanart>fanart.jpg</fanart>
  <premiered>2025-09-08</premiered>
  <uniqueid type="tmdb">123456</uniqueid>
</movie>`

func TestParse(t *testing.T) {
	m, err := Parse([]byte(sampleNFO))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if m.Title != "SONE-846 绝顶高潮 最强女优" {
		t.Fatalf("title = %q", m.Title)
	}
	if m.OriginalTitle != "SONE-846 絶頂の向こう側へ" {
		t.Fatalf("original title = %q", m.OriginalTitle)
	}
	if m.Year != 2025 || m.PremiereDate() != "2025-09-08" {
		t.Fatalf("year/date = %d %q", m.Year, m.PremiereDate())
	}
	if got := m.RuntimeTicks(); got != 172*60*ticksPerSecond {
		t.Fatalf("runtime ticks = %d", got)
	}
	if m.OfficialRating() != "JP-18+" {
		t.Fatalf("rating class = %q", m.OfficialRating())
	}
	if m.Rating != 9.3 {
		t.Fatalf("rating = %v", m.Rating)
	}
	if len(m.Genres) != 2 || m.Genres[0] != "巨根" || m.Genres[1] != "痴女" {
		t.Fatalf("genres = %v", m.Genres)
	}
	if len(m.Actors) != 1 || m.Actors[0].Name != "瀬戸環奈" || m.Actors[0].Type != "Actor" {
		t.Fatalf("actors = %+v", m.Actors)
	}
	if m.TmdbID != "123456" {
		t.Fatalf("tmdb = %q", m.TmdbID)
	}
	if m.Poster != "poster.jpg" || m.Thumb != "thumb.jpg" || m.Fanart != "fanart.jpg" {
		t.Fatalf("images = %q %q %q", m.Poster, m.Thumb, m.Fanart)
	}
	if !strings.Contains(m.GenresJSON(), "巨根") {
		t.Fatalf("genres json = %q", m.GenresJSON())
	}
	if !strings.Contains(m.PeopleJSON(), `"Name":"瀬戸環奈"`) || !strings.Contains(m.PeopleJSON(), `"Type":"Director"`) {
		t.Fatalf("people json = %q", m.PeopleJSON())
	}
}

func TestLoadAndLocalImages(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ABC-001.nfo"), []byte(sampleNFO), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"poster.jpg", "fanart.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	m, err := Load(dir, "ABC-001")
	if err != nil {
		t.Fatal(err)
	}
	if m == nil {
		t.Fatal("nfo not loaded")
	}
	if got := m.PosterFile(dir, "ABC-001"); got != filepath.Join(dir, "poster.jpg") {
		t.Fatalf("poster = %q", got)
	}
	if got := m.BackdropFile(dir, "ABC-001"); got != filepath.Join(dir, "fanart.jpg") {
		t.Fatalf("backdrop = %q", got)
	}
}

func TestPosterFallbackWithoutNFO(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "folder.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var m *Metadata
	if got := m.PosterFile(dir, "X"); got != filepath.Join(dir, "folder.jpg") {
		t.Fatalf("poster = %q", got)
	}
}

// Emby / tinyMediaManager 的单集剧照常见命名是 <strm stem>-thumb.jpg，
// 即使同目录有通用 poster.jpg（季海报），单集也应优先用自己专属的剧照。
func TestEpisodeThumbPosterFile(t *testing.T) {
	dir := t.TempDir()
	stem := "[LoliHouse] 22／7 - 01 [BDRip 1080p HEVC-10bit FLAC AAC]"
	thumb := filepath.Join(dir, stem+"-thumb.jpg")
	for _, name := range []string{"poster.jpg", stem + "-thumb.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var m *Metadata
	if got := m.PosterFile(dir, stem); got != thumb {
		t.Fatalf("episode poster = %q, want %q", got, thumb)
	}
	// 显式 -poster 比 -thumb 更优先。
	if err := os.WriteFile(filepath.Join(dir, stem+"-poster.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := m.PosterFile(dir, stem); got != filepath.Join(dir, stem+"-poster.jpg") {
		t.Fatalf("episode poster with -poster = %q", got)
	}
}

func TestEpisodePosterIgnoresDirectoryGenericArt(t *testing.T) {
	dir := t.TempDir()
	stem := "Kanojo no Tomodachi - 01"
	// 季目录里的通用图只能给剧/季用，不能套到每一集。
	for _, name := range []string{"poster.jpg", "fanart.jpg", "folder.jpg", "cover.jpg", "thumb.jpg", "backdrop.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var m *Metadata
	if got := m.EpisodePosterFile(dir, stem); got != "" {
		t.Fatalf("episode poster should ignore generic art, got %q", got)
	}
	if got := m.EpisodeBackdropFile(dir, stem); got != "" {
		t.Fatalf("episode backdrop should ignore generic art, got %q", got)
	}
	// 单集专属图仍正常识别。
	ep := filepath.Join(dir, stem+"-thumb.jpg")
	if err := os.WriteFile(ep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := m.EpisodePosterFile(dir, stem); got != ep {
		t.Fatalf("episode poster = %q, want %q", got, ep)
	}
	bd := filepath.Join(dir, stem+"-backdrop.jpg")
	if err := os.WriteFile(bd, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := m.EpisodeBackdropFile(dir, stem); got != bd {
		t.Fatalf("episode backdrop = %q, want %q", got, bd)
	}
}

func TestLoadMissing(t *testing.T) {
	if m, err := Load(t.TempDir(), "nope"); m != nil || err != nil {
		t.Fatalf("expected nil,nil, got %+v, %v", m, err)
	}
}

func TestLoadEncodingAndParseErrors(t *testing.T) {
	dir := t.TempDir()
	// GBK 编码的 NFO：字节不是合法 UTF-8，应返回 ErrEncoding。
	if err := os.WriteFile(filepath.Join(dir, "gbk.nfo"), []byte{0xC4, 0xE3, 0xBA, 0xC3}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir, "gbk"); !errors.Is(err, ErrEncoding) {
		t.Fatalf("expected ErrEncoding, got %v", err)
	}
	// 非法 XML：应返回解析错误。
	if err := os.WriteFile(filepath.Join(dir, "broken.nfo"), []byte("<movie><title>x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if m, err := Load(dir, "broken"); m != nil || err == nil {
		t.Fatalf("expected parse error, got %+v, %v", m, err)
	}
}

// 单集 NFO 的季集号是本地权威元数据；tvshow.nfo 的 -1 占位值不能算季集。
func TestParseEpisodeSeasonEpisode(t *testing.T) {
	ep, err := Parse([]byte(`<episodedetails><title>第 3 集</title><season>2</season><episode>3</episode></episodedetails>`))
	if err != nil {
		t.Fatal(err)
	}
	if !ep.IsEpisode || ep.Season != 2 || ep.Episode != 3 {
		t.Fatalf("episode metadata = %+v", ep)
	}

	show, err := Parse([]byte(`<tvshow><title>某剧</title><season>-1</season><episode>-1</episode></tvshow>`))
	if err != nil {
		t.Fatal(err)
	}
	if show.IsEpisode || show.Season != 0 || show.Episode != 0 {
		t.Fatalf("tvshow should not be treated as episode: %+v", show)
	}

	movie, err := Parse([]byte(`<movie><title>某片</title><season>1</season><episode>1</episode></movie>`))
	if err != nil {
		t.Fatal(err)
	}
	if movie.IsEpisode {
		t.Fatalf("movie should not be treated as episode: %+v", movie)
	}
}

// mdc 写出的 runtime 是 01:25:24，不能因为冒号格式整份 NFO 解析失败。
func TestParseRuntimeColon(t *testing.T) {
	for raw, want := range map[string]int{
		"172": 172, "85 min": 85, "01:25:24": 85, "00:45:00": 45, "": 0,
	} {
		if got := parseRuntimeMin(raw); got != want {
			t.Errorf("parseRuntimeMin(%q) = %d, want %d", raw, got, want)
		}
	}
}

// season.nfo 的 <title> 是季名（如「NEW GAME!!」），根节点 <season> 既不是单集也不是剧集。
func TestParseSeasonNFO(t *testing.T) {
	m, err := Parse([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<season>
  <seasonnumber>2</seasonnumber>
  <title>NEW GAME!!</title>
  <showtitle>NEW GAME!</showtitle>
  <sorttitle>季 02</sorttitle>
  <plot><![CDATA[第二季简介]]></plot>
  <premiered>2017-07-11</premiered>
  <year>2017</year>
  <uniqueid type="tmdb">67012</uniqueid>
</season>`))
	if err != nil {
		t.Fatal(err)
	}
	if !m.IsSeason || m.SeasonNumber != 2 {
		t.Fatalf("season = %v / %d", m.IsSeason, m.SeasonNumber)
	}
	if m.IsEpisode {
		t.Fatal("season.nfo must not be treated as episode")
	}
	if m.Title != "NEW GAME!!" || m.SortTitle != "季 02" {
		t.Fatalf("title/sorttitle = %q / %q", m.Title, m.SortTitle)
	}
	if m.Overview() != "第二季简介" || m.PremiereDate() != "2017-07-11" || m.Year != 2017 {
		t.Fatalf("plot/date/year = %q / %q / %d", m.Overview(), m.PremiereDate(), m.Year)
	}
	if m.TmdbID != "67012" {
		t.Fatalf("tmdb = %q", m.TmdbID)
	}
}

// 没写 seasonnumber（或写了占位负数）时视为未知季号，由扫描器按目录归属。
func TestParseSeasonNFOMissingNumber(t *testing.T) {
	for _, body := range []string{
		`<season><title>特别篇</title></season>`,
		`<season><seasonnumber>-1</seasonnumber><title>特别篇</title></season>`,
	} {
		m, err := Parse([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if !m.IsSeason || m.SeasonNumber != -1 {
			t.Fatalf("season = %v / %d for %s", m.IsSeason, m.SeasonNumber, body)
		}
	}
}

func TestLoadSeason(t *testing.T) {
	dir := t.TempDir()
	if m, err := LoadSeason(dir); err != nil || m != nil {
		t.Fatalf("missing season.nfo = %+v, %v", m, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "season.nfo"),
		[]byte(`<season><seasonnumber>1</seasonnumber><title>第一季</title></season>`), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := LoadSeason(dir)
	if err != nil || m == nil {
		t.Fatalf("LoadSeason = %+v, %v", m, err)
	}
	if !m.IsSeason || m.SeasonNumber != 1 || m.Title != "第一季" {
		t.Fatalf("season = %+v", m)
	}
}

// 电影 NFO 的 <set> 转成合集名；兼容 <set><name> 与纯文本写法。
func TestParseMovieCollectionSet(t *testing.T) {
	cases := []struct {
		body, wantName, wantOverview string
	}{
		{`<movie><title>A</title><set><name>社畜シンデレラ</name></set></movie>`, "社畜シンデレラ", ""},
		{`<movie><set><name> 1LDK </name><overview>系列简介</overview></set></movie>`, "1LDK", "系列简介"},
		{`<movie><set>纯文本合集</set></movie>`, "纯文本合集", ""},
		{`<movie><set></set></movie>`, "", ""},
		{`<movie><title>无合集</title></movie>`, "", ""},
	}
	for _, c := range cases {
		m, err := Parse([]byte(c.body))
		if err != nil {
			t.Fatalf("parse %q: %v", c.body, err)
		}
		if m.Collection != c.wantName || m.CollectionOverview != c.wantOverview {
			t.Errorf("Parse(%q) collection = %q / %q, want %q / %q",
				c.body, m.Collection, m.CollectionOverview, c.wantName, c.wantOverview)
		}
	}
}

// <thumb aspect="clearlogo"> 与 <clearlogo> 都要能解析；NFO 指向外链时
// 回退到本地 clearlogo.png，季海报 thumb 不能误当标题图。
func TestClearLogoFile(t *testing.T) {
	dir := t.TempDir()
	m, err := Parse([]byte(`<tvshow><title>T</title>
		<thumb aspect="poster">https://image.tmdb.org/t/p/original/p.jpg</thumb>
		<thumb aspect="clearlogo">https://assets.fanart.tv/fanart/x.png</thumb>
		<thumb aspect="poster" season="1">https://image.tmdb.org/t/p/original/s1.jpg</thumb>
	</tvshow>`))
	if err != nil {
		t.Fatal(err)
	}
	if m.ClearLogo != "https://assets.fanart.tv/fanart/x.png" {
		t.Fatalf("clearlogo = %q", m.ClearLogo)
	}
	logo := filepath.Join(dir, "clearlogo.png")
	if err := os.WriteFile(logo, []byte("PNG"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := m.ClearLogoFile(dir, "tvshow"); got != logo {
		t.Fatalf("ClearLogoFile = %q, want %q", got, logo)
	}

	custom := filepath.Join(dir, "my-logo.png")
	if err := os.WriteFile(custom, []byte("PNG"), 0o644); err != nil {
		t.Fatal(err)
	}
	m2, err := Parse([]byte(`<movie><clearlogo>my-logo.png</clearlogo></movie>`))
	if err != nil {
		t.Fatal(err)
	}
	if got := m2.ClearLogoFile(dir, "X"); got != custom {
		t.Fatalf("local nfo clearlogo = %q, want %q", got, custom)
	}

	m3, err := Parse([]byte(`<tvshow><thumb aspect="poster" season="1">s1.jpg</thumb></tvshow>`))
	if err != nil {
		t.Fatal(err)
	}
	if m3.ClearLogo != "" {
		t.Fatalf("season poster treated as clearlogo: %q", m3.ClearLogo)
	}
}
