package library

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lime/internal/nfo"
	"lime/internal/store"
	"lime/internal/strm"
)

// 没有 TMDB ID 的电影按目录归并：同一目录里的多个 .strm 是同一部片的不同文件，
// 不能因为文件名不同就各成一个条目。
func TestMovieIdentityKeyMergesSameDir(t *testing.T) {
	same1 := movieIdentityKey(strm.Metadata{}, filepath.Join("艺术", "演员", "YUJ-057", "YUJ-057-C.strm"), "yuj-057-c", true)
	same2 := movieIdentityKey(strm.Metadata{}, filepath.Join("艺术", "演员", "YUJ-057", "YUJ-057.strm"), "yuj-057", true)
	if same1 != same2 {
		t.Fatalf("同目录应归并: %q != %q", same1, same2)
	}
	other := movieIdentityKey(strm.Metadata{}, filepath.Join("艺术", "演员", "YUJ-058", "YUJ-058.strm"), "yuj-058", true)
	if same1 == other {
		t.Fatalf("不同目录不应归并: %q", same1)
	}
	// 有 TMDB ID 时仍以它为准，多版本目录照样合并。
	withTmdb := movieIdentityKey(strm.Metadata{TmdbID: "123"}, filepath.Join("电影", "A (2020) {tmdb-123}", "1080p", "a.strm"), "a", true)
	if withTmdb != "tmdb:123" {
		t.Fatalf("tmdb key = %q", withTmdb)
	}
	// 库根目录下的孤立文件没有目录可用，退回标题#年份。
	if got := movieIdentityKey(strm.Metadata{Year: 2020}, "x.strm", "x", false); got != "x#2020" {
		t.Fatalf("root fallback = %q", got)
	}
}

// 扁平目录（一个目录几百部）不能按目录归并，否则整个目录塌缩成一个条目。
func TestMovieIdentityKeyFlatDirSplits(t *testing.T) {
	dir := filepath.Join("动漫", "2024")
	a := movieIdentityKey(strm.Metadata{Year: 2024}, filepath.Join(dir, "A.strm"), "a", false)
	b := movieIdentityKey(strm.Metadata{Year: 2024}, filepath.Join(dir, "B.strm"), "b", false)
	if a == b {
		t.Fatalf("扁平目录里的不同片不应归并: %q", a)
	}
	// 同一部的多版本（标题相同）仍然合并成一个条目。
	same := movieIdentityKey(strm.Metadata{Year: 2024}, filepath.Join(dir, "A 1080p.strm"), "a", false)
	if a != same {
		t.Fatalf("同标题多版本应归并: %q != %q", a, same)
	}
}

// 小目录（只有 3 个文件）但目录名不是标题时，同样不能按目录归并。
func TestMovieIdentityKeySmallFlatDirSplits(t *testing.T) {
	dir := filepath.Join("动漫", "1969-1989")
	a := movieIdentityKey(strm.Metadata{}, filepath.Join(dir, "第1部.strm"), "第1部", false)
	b := movieIdentityKey(strm.Metadata{}, filepath.Join(dir, "第2部.strm"), "第2部", false)
	if a == b {
		t.Fatalf("小扁平目录里的不同片不应归并: %q", a)
	}
}

// 裸年份目录只提供展示年份，同一部剧跨年份目录的集数仍归成一个剧。
func TestIdentityKeyIgnoresBareDirYear(t *testing.T) {
	a := identityKey(strm.Metadata{Year: 2001, YearFromDir: true}, "某剧")
	b := identityKey(strm.Metadata{Year: 2002, YearFromDir: true}, "某剧")
	if a != b {
		t.Fatalf("裸年份不应拆分剧集: %q != %q", a, b)
	}
	if got := identityKey(strm.Metadata{Year: 2020}, "某剧"); got != "某剧#2020" {
		t.Fatalf("标题目录年份仍应参与归并: %q", got)
	}
}

// 同一番号被整理到不同演员目录时也要归并成一个条目、多个片源。
func TestMovieIdentityKeyMergesSameCodeAcrossDirs(t *testing.T) {
	a := movieIdentityKey(strm.Metadata{}, filepath.Join("艺术", "河北彩伽", "SONE-266", "SONE-266.strm"), "sone-266", true)
	b := movieIdentityKey(strm.Metadata{}, filepath.Join("艺术", "河北彩花", "SONE-266", "SONE-266.strm"), "sone-266", true)
	if a != b || a != "code:SONE-266" {
		t.Fatalf("same code should merge: %q vs %q", a, b)
	}
}

func TestVersionRankPrefersBest(t *testing.T) {
	order := []strm.Metadata{
		{Height: 2160, VideoRange: "DoVi"},
		{Height: 2160, VideoRange: "HDR10+"},
		{Height: 2160, VideoRange: "HDR10"},
		{Height: 2160, VideoRange: "HDR"},
		{Height: 2160, VideoRange: "SDR"},
		{Height: 1080, VideoRange: "HDR"},
		{Height: 1080, VideoRange: "SDR"},
		{Height: 720, VideoRange: "SDR"},
	}
	for i := 1; i < len(order); i++ {
		if versionRank(order[i-1]) >= versionRank(order[i]) {
			t.Fatalf("rank order broken at %d: %d >= %d",
				i, versionRank(order[i-1]), versionRank(order[i]))
		}
	}
}

func TestScanSmallLibrary(t *testing.T) {
	root := t.TempDir()

	writeStrm(t, filepath.Join(root, "电影", "逐爱天堂 Angel (2007) {tmdb-11801}",
		"逐爱天堂 Angel (2007) {tmdb-11801} - 1080p",
		"逐爱天堂.Angel.2007.1080p.25fps.SDR.H.265.8bit.AAC2.0.strm"),
		"http://192.168.50.155:16868/strm/123/drive?drive_id=6&file_id=111&size=1000&file_name=a.mp4")

	writeStrm(t, filepath.Join(root, "电影", "逐爱天堂 Angel (2007) {tmdb-11801}",
		"逐爱天堂 Angel (2007) {tmdb-11801} - 2160p",
		"逐爱天堂.Angel.2007.2160p.25fps.SDR.H.265.8bit.AAC2.0.strm"),
		"http://192.168.50.155:16868/strm/123/drive?drive_id=6&file_id=222&size=2000&file_name=b.mp4")

	writeStrm(t, filepath.Join(root, "剧集", "二炮手 (2014) {tmdb-95750}", "Season 1",
		"二炮手.2014.S01E03.1080p.25fps.SDR.H.264.8bit.AAC2.0.strm"),
		"http://192.168.50.155:16868/strm/123/drive?drive_id=6&file_id=333&size=3000&file_name=c.mp4")

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "auto"); err != nil {
		t.Fatal(err)
	}

	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))

	count, err := sc.ScanAll()
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if count != 3 {
		t.Fatalf("scanned %d, want 3", count)
	}

	libs, _ := db.ListLibraries()
	items, total, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	// 期望：1 部电影（两个版本合并）+ 1 部剧 + 1 季 + 1 集 = 4
	if total != 4 {
		for _, it := range items {
			t.Logf("item: type=%s name=%s", it.Type, it.Name)
		}
		t.Fatalf("total = %d, want 4", total)
	}

	for _, it := range items {
		if it.Type == store.TypeMovie {
			sources, err := db.MediaSourcesByItem(it.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(sources) != 2 {
				t.Fatalf("movie sources = %d, want 2", len(sources))
			}
			if sources[0].Container != "mp4" {
				t.Fatalf("container = %q, want mp4", sources[0].Container)
			}
			if !strings.Contains(sources[0].VersionName, "2160p") ||
				!strings.Contains(sources[1].VersionName, "1080p") {
				t.Fatalf("version names = %q / %q", sources[0].VersionName, sources[1].VersionName)
			}
			if sources[0].SortRank >= sources[1].SortRank {
				t.Fatalf("2160p rank %d should be before 1080p rank %d",
					sources[0].SortRank, sources[1].SortRank)
			}
		}
	}
}

// 扁平年份目录：同一部剧跨年份的集数归成一个剧，同目录的不同电影各自独立。
func TestScanFlatYearDirs(t *testing.T) {
	root := t.TempDir()
	for i, f := range []string{
		filepath.Join("2001", "某剧 第1话.strm"),
		filepath.Join("2001", "某剧 第2话.strm"),
		filepath.Join("2002", "某剧 第3话.strm"),
		filepath.Join("2002", "某剧 第4话.strm"),
	} {
		writeStrm(t, filepath.Join(root, f),
			fmt.Sprintf("http://192.168.50.155:16868/strm/123/drive?drive_id=6&file_id=%d&size=10&file_name=x.mp4", i+1))
	}
	writeStrm(t, filepath.Join(root, "1990", "甲作品.strm"),
		"http://192.168.50.155:16868/strm/123/drive?drive_id=6&file_id=5&size=10&file_name=a.mp4")
	writeStrm(t, filepath.Join(root, "1990", "乙作品.strm"),
		"http://192.168.50.155:16868/strm/123/drive?drive_id=6&file_id=6&size=10&file_name=b.mp4")

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "mixed"); err != nil {
		t.Fatal(err)
	}

	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	libs, _ := db.ListLibraries()
	items, total, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	series, episodes, movies := 0, 0, 0
	for _, it := range items {
		switch it.Type {
		case store.TypeSeries:
			series++
		case store.TypeEpisode:
			episodes++
		case store.TypeMovie:
			movies++
		}
	}
	if series != 1 || episodes != 4 || movies != 2 {
		t.Logf("items total=%d", total)
		for _, it := range items {
			t.Logf("item: type=%s name=%s", it.Type, it.Name)
		}
		t.Fatalf("series=%d episodes=%d movies=%d, want 1/4/2", series, episodes, movies)
	}
}

// 只靠本地 tvshow.nfo 的演员也要挂到 Series 上，否则按演员筛选不到剧。
func TestScanSeriesUsesTVShowNFOPeople(t *testing.T) {
	root := t.TempDir()
	showDir := filepath.Join(root, "剧集", "本地剧 (2023) {tmdb-99}")
	writeStrm(t, filepath.Join(showDir, "Season 1", "本地剧.S01E01.strm"),
		"http://192.168.50.155:16868/strm/123/drive?drive_id=6&file_id=1&size=10&file_name=a.mp4")

	nfoXML := `<?xml version="1.0" encoding="utf-8"?>
<tvshow>
  <title>本地剧</title>
  <plot>本地简介</plot>
  <actor><name>本地演员</name><role>主角</role></actor>
</tvshow>`
	if err := os.WriteFile(filepath.Join(showDir, "tvshow.nfo"), []byte(nfoXML), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "tvshows"); err != nil {
		t.Fatal(err)
	}

	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	var series *store.Item
	for _, it := range items {
		if it.Type == store.TypeSeries {
			series = it
		}
	}
	if series == nil {
		t.Fatal("series item not found")
	}
	if !strings.Contains(series.People, "本地演员") {
		t.Fatalf("series people = %q", series.People)
	}

	matches, total, err := db.QueryItems(store.ItemQuery{
		Persons: []string{"本地演员"}, Types: []string{store.TypeSeries},
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(matches) != 1 || matches[0].ID != series.ID {
		t.Fatalf("person filter total=%d items=%v", total, matches)
	}
}

// 入库时间要用 STRM 文件的真实修改时间，不能用扫描时刻，
// 否则整库扫描的条目会挤在同一秒，首页「最近添加」等于随机顺序。
func TestScanUsesSTRMMtimeForCreatedAt(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "电影", "片名 (2020) {tmdb-1}", "片名.2020.strm")
	writeStrm(t, path,
		"http://192.168.50.155:16868/strm/123/drive?drive_id=6&file_id=1&size=10&file_name=a.mp4")

	mtime := time.Date(2024, 3, 1, 12, 0, 0, 0, time.Local)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "auto"); err != nil {
		t.Fatal(err)
	}

	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, it := range items {
		if it.Type != store.TypeMovie {
			continue
		}
		found = true
		if got := it.CreatedAt.Unix(); got != mtime.Unix() {
			t.Fatalf("created_at = %d, want %d (strm mtime)", got, mtime.Unix())
		}
	}
	if !found {
		t.Fatal("movie item not found")
	}
}

// 同目录 .nfo 应覆盖文件名解析：标题、简介、时长、类型、演员和本地海报都从 NFO 取。
func TestScanUsesLocalNFO(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "艺术", "瀬戸環奈", "SONE-846")
	writeStrm(t, filepath.Join(dir, "SONE-846.strm"),
		"http://192.168.50.155:16868/strm/115/drive?drive_id=1&file_id=9&size=1000&file_name=x.mp4")

	nfoBody := `<?xml version="1.0" encoding="UTF-8" ?>
<movie>
  <title>SONE-846 本地标题</title>
  <originaltitle>SONE-846 Original</originaltitle>
  <plot>本地简介</plot>
  <year>2025</year>
  <runtime>172</runtime>
  <mpaa>JP-18+</mpaa>
  <genre>剧情</genre>
  <actor><name>瀬戸環奈</name><type>Actor</type></actor>
  <poster>poster.jpg</poster>
  <fanart>fanart.jpg</fanart>
  <premiered>2025-09-08</premiered>
</movie>`
	if err := os.WriteFile(filepath.Join(dir, "SONE-846.nfo"), []byte(nfoBody), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"poster.jpg", "fanart.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("img"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "movies"); err != nil {
		t.Fatal(err)
	}

	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	var movie *store.Item
	for _, it := range items {
		if it.Type == store.TypeMovie {
			movie = it
		}
	}
	if movie == nil {
		t.Fatal("movie item not found")
	}
	if movie.Name != "SONE-846 本地标题" {
		t.Fatalf("name = %q", movie.Name)
	}
	if movie.OriginalTitle != "SONE-846 Original" {
		t.Fatalf("original title = %q", movie.OriginalTitle)
	}
	if movie.Overview != "本地简介" || movie.ProductionYear != 2025 {
		t.Fatalf("overview/year = %q %d", movie.Overview, movie.ProductionYear)
	}
	if movie.RunTimeTicks != 172*60*10_000_000 {
		t.Fatalf("runtime ticks = %d", movie.RunTimeTicks)
	}
	if movie.OfficialRating != "JP-18+" {
		t.Fatalf("official rating = %q", movie.OfficialRating)
	}
	if !strings.Contains(movie.Genres, "剧情") || !strings.Contains(movie.People, "瀬戸環奈") {
		t.Fatalf("genres/people = %q / %q", movie.Genres, movie.People)
	}
	if !strings.HasPrefix(movie.ImagePath, "local:") || !strings.HasSuffix(movie.ImagePath, "poster.jpg") {
		t.Fatalf("image path = %q", movie.ImagePath)
	}
	if !strings.HasPrefix(movie.BackdropPath, "local:") || !strings.HasSuffix(movie.BackdropPath, "fanart.jpg") {
		t.Fatalf("backdrop path = %q", movie.BackdropPath)
	}
	if movie.ScrapedAt == 0 {
		t.Fatal("scraped_at should be set for local metadata")
	}
}

// 本地元数据库常见布局：标题 (年份) {tmdbid-xxx} + 资源站整季目录 +
// tvshow.nfo/每集 episodedetails。各季单集 NFO 的 <year> 是播出年份，
// 不能让同一部剧拆成多个 Series。
func TestScanLocalMetaSeriesSeasonsMerge(t *testing.T) {
	root := t.TempDir()
	showDir := filepath.Join(root, "有家室的男人 (2019) {tmdbid-93352}")
	showNFO := `<?xml version="1.0" encoding="utf-8"?>
<tvshow>
  <title>有家室的男人</title>
  <originaltitle>द फ़ैमिली मैन</originaltitle>
  <year>2019</year>
  <tmdbid>93352</tmdbid>
  <uniqueid type="tmdb">93352</uniqueid>
  <actor><name>本地演员</name><role>主角</role></actor>
</tvshow>`
	if err := os.MkdirAll(showDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(showDir, "tvshow.nfo"), []byte(showNFO), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"poster.jpg", "fanart.jpg"} {
		if err := os.WriteFile(filepath.Join(showDir, name), []byte("img"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	seasons := []struct {
		n    int
		year int
	}{{1, 2019}, {2, 2021}, {3, 2025}}
	seq := 1
	for _, s := range seasons {
		seasonDir := filepath.Join(showDir, fmt.Sprintf(
			"有家室的男人.The.Family.Man.S%02d.%d.Complete.1080p.Amazon.WEB-DL.AVC.DDP.5.1-DBTV", s.n, s.year))
		for ep := 1; ep <= 2; ep++ {
			stem := fmt.Sprintf("The.Family.Man.S%02dE%02d.%d.1080p.Amazon.WEB-DL.AVC.DDP.5.1-DBTV", s.n, ep, s.year)
			writeStrm(t, filepath.Join(seasonDir, stem+".strm"),
				fmt.Sprintf("http://host/strm/1/drive?drive_id=1&file_id=%d&size=100&file_name=x.mp4", seq))
			seq++
			epNFO := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<episodedetails>
  <title>第%d集</title>
  <year>%d</year>
  <season>%d</season>
  <episode>%d</episode>
</episodedetails>`, ep, s.year, s.n, ep)
			if err := os.WriteFile(filepath.Join(seasonDir, stem+".nfo"), []byte(epNFO), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "tvshows"); err != nil {
		t.Fatal(err)
	}

	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	seriesCount, seasonCount, episodeCount := 0, 0, 0
	var series *store.Item
	for _, it := range items {
		switch it.Type {
		case store.TypeSeries:
			seriesCount++
			series = it
		case store.TypeSeason:
			seasonCount++
		case store.TypeEpisode:
			episodeCount++
		}
	}
	if seriesCount != 1 || seasonCount != 3 || episodeCount != 6 {
		t.Fatalf("series=%d seasons=%d episodes=%d, want 1/3/6", seriesCount, seasonCount, episodeCount)
	}
	if series == nil {
		t.Fatal("series item not found")
	}
	if series.Name != "有家室的男人" || series.ProductionYear != 2019 || series.TmdbID != "93352" {
		t.Fatalf("series name/year/tmdb = %q/%d/%q", series.Name, series.ProductionYear, series.TmdbID)
	}
	if !strings.HasSuffix(series.ImagePath, "poster.jpg") {
		t.Fatalf("series image = %q, want root poster.jpg", series.ImagePath)
	}
}

// 没有 TMDB ID 时，单集 NFO 的年份也不能把不同季拆开；剧名和年份取 tvshow.nfo。
func TestScanLocalMetaEpisodeYearDoesNotSplitSeries(t *testing.T) {
	root := t.TempDir()
	showDir := filepath.Join(root, "某本地剧")
	writeStrm(t, filepath.Join(showDir, "Season 1", "某本地剧.S01E01.strm"),
		"http://host/strm/1/drive?drive_id=1&file_id=1&size=100&file_name=a.mp4")
	writeStrm(t, filepath.Join(showDir, "Season 2", "某本地剧.S02E01.strm"),
		"http://host/strm/1/drive?drive_id=1&file_id=2&size=100&file_name=b.mp4")
	showNFO := `<?xml version="1.0" encoding="utf-8"?>
<tvshow><title>某本地剧</title><year>2019</year></tvshow>`
	if err := os.WriteFile(filepath.Join(showDir, "tvshow.nfo"), []byte(showNFO), 0o644); err != nil {
		t.Fatal(err)
	}
	for i, year := range []int{2019, 2021} {
		dir := filepath.Join(showDir, fmt.Sprintf("Season %d", i+1))
		epNFO := fmt.Sprintf(`<episodedetails><title>第1集</title><year>%d</year><season>%d</season><episode>1</episode></episodedetails>`, year, i+1)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("某本地剧.S%02dE01.nfo", i+1)), []byte(epNFO), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "tvshows"); err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}
	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	seriesCount, seasonCount := 0, 0
	var series *store.Item
	for _, it := range items {
		switch it.Type {
		case store.TypeSeries:
			seriesCount++
			series = it
		case store.TypeSeason:
			seasonCount++
		}
	}
	if seriesCount != 1 || seasonCount != 2 {
		t.Fatalf("series=%d seasons=%d, want 1/2", seriesCount, seasonCount)
	}
	if series.Name != "某本地剧" || series.ProductionYear != 2019 {
		t.Fatalf("series name/year = %q/%d", series.Name, series.ProductionYear)
	}
}

// 没有 NFO 也要识别目录里的 poster.jpg/fanart.jpg。
func TestScanLocalImagesWithoutNFO(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "作品", "MIDA-213")
	writeStrm(t, filepath.Join(dir, "MIDA-213.strm"),
		"http://192.168.50.155:16868/strm/115/drive?drive_id=1&file_id=7&size=100&file_name=x.mp4")
	for _, name := range []string{"poster.jpg", "fanart.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("img"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "movies"); err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Type != store.TypeMovie {
			continue
		}
		if !strings.HasSuffix(it.ImagePath, "poster.jpg") || !strings.HasSuffix(it.BackdropPath, "fanart.jpg") {
			t.Fatalf("image/backdrop = %q / %q", it.ImagePath, it.BackdropPath)
		}
		return
	}
	t.Fatal("movie item not found")
}

// 同一目录里文件名不同（-C 后缀 / cd1、cd2）的两个 .strm 应归并成一个条目、两个片源。
// 修复前它们会各成一个条目，但共用同目录的 poster.jpg，UI 上就是两张一模一样的卡片。
func TestScanMergesSameFolderSTRMs(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "艺术", "演员", "YUJ-057")
	writeStrm(t, filepath.Join(dir, "YUJ-057-C.strm"),
		"http://192.168.50.155:16868/strm/115/drive?drive_id=1&file_id=11&size=1000&file_name=a.mp4")
	writeStrm(t, filepath.Join(dir, "YUJ-057.strm"),
		"http://192.168.50.155:16868/strm/115/drive?drive_id=1&file_id=12&size=1000&file_name=a.mp4")
	if err := os.WriteFile(filepath.Join(dir, "poster.jpg"), []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "movies"); err != nil {
		t.Fatal(err)
	}

	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	var movies []*store.Item
	for _, it := range items {
		if it.Type == store.TypeMovie {
			movies = append(movies, it)
		}
	}
	if len(movies) != 1 {
		t.Fatalf("movies = %d, want 1", len(movies))
	}
	n, err := db.CountSourcesForItem(movies[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("sources = %d, want 2", n)
	}
}

func writeStrm(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 本地视频（mp4 等）也要入库，片源标记 Cloud=local，URL 存绝对路径。
func TestScanLocalVideo(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "演员", "ABC-123")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	video := filepath.Join(dir, "ABC-123.mp4")
	if err := os.WriteFile(video, []byte("not-a-real-video"), 0o644); err != nil {
		t.Fatal(err)
	}
	nfoXML := `<?xml version="1.0" encoding="utf-8"?>
<movie><title>测试本地片</title><actor><name>本地演员A</name></actor></movie>`
	if err := os.WriteFile(filepath.Join(dir, "ABC-123.nfo"), []byte(nfoXML), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("本地", root, "movies"); err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	libs, _ := db.ListLibraries()
	items, total, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 || items[0].Type != store.TypeMovie {
		t.Fatalf("items = %d %+v", total, items)
	}
	if items[0].Name != "测试本地片" {
		t.Fatalf("name = %q", items[0].Name)
	}
	srcs, err := db.MediaSourcesByItem(items[0].ID)
	if err != nil || len(srcs) != 1 {
		t.Fatalf("sources = %v, %v", srcs, err)
	}
	if srcs[0].Cloud != "local" || srcs[0].URL != filepath.ToSlash(video) {
		t.Fatalf("source = %+v", srcs[0])
	}
}

// AV 库常用软链接整理；WalkDir 默认不跟目录软链接，导致大量文件扫不到。
func TestScanFollowsSymlinkedDirs(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real", "ABC-123")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "ABC-123.mp4"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	scan := func(root string) int {
		db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
		if _, err := db.UpsertLibrary("链接库", root, "movies"); err != nil {
			t.Fatal(err)
		}
		sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
		if _, err := sc.ScanAll(); err != nil {
			t.Fatal(err)
		}
		libs, _ := db.ListLibraries()
		_, total, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
		if err != nil {
			t.Fatal(err)
		}
		return total
	}

	// 库里的子目录是软链接
	root := filepath.Join(base, "lib")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "real"), filepath.Join(root, "linked")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if got := scan(root); got != 1 {
		t.Fatalf("symlinked subdir items = %d, want 1", got)
	}

	// 库根本身是软链接
	rootLink := filepath.Join(base, "lib-link")
	if err := os.Symlink(root, rootLink); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if got := scan(rootLink); got != 1 {
		t.Fatalf("symlinked root items = %d, want 1", got)
	}
}

// 预告片/花絮目录里的视频不能当正片入库，否则所有 trailer.mp4 会归成一个条目。
func TestScanSkipsExtrasDirs(t *testing.T) {
	root := t.TempDir()
	code := filepath.Join(root, "演员", "ABC-123")
	for _, f := range []string{
		filepath.Join(code, "ABC-123.mp4"),
		filepath.Join(code, "trailers", "trailer.mp4"),
		filepath.Join(code, "extras", "making.mp4"),
	} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	lib, err := db.UpsertLibrary("extras", root, "movies")
	if err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}
	_, total, err := db.QueryItems(store.ItemQuery{LibraryID: lib.ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("items = %d, want 1 (trailers/extras should be skipped)", total)
	}
}

// 同一个云盘文件被两个目录的 STRM 引用时，只能出现一个条目和一条片源。
// 以前两份路径算出的条目 ID 不同，片源去重会删掉其中一条，留下只有海报、
// 没有视频链接的空壳卡片。
func TestScanMergesSameCloudFileAcrossDirs(t *testing.T) {
	root := t.TempDir()
	url := "http://192.168.50.155:16868/strm/123/drive?drive_id=5&file_id=999&size=1000&file_name=x.mp4"
	for _, dir := range []string{"演员A", "演员B"} {
		writeStrm(t, filepath.Join(root, dir, "259LUXU-1672", "259LUXU-1672-C.strm"), url)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	lib, err := db.UpsertLibrary("test", root, "movies")
	if err != nil {
		t.Fatal(err)
	}

	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	items, total, err := db.QueryItems(store.ItemQuery{LibraryID: lib.ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("items = %d, want 1 (same cloud file should merge)", total)
	}
	if items[0].Type != store.TypeMovie {
		t.Fatalf("type = %s, want Movie", items[0].Type)
	}
	sources, err := db.MediaSourcesByItem(items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 {
		t.Fatalf("sources = %d, want 1", len(sources))
	}
}

// 扫描结束后要清掉历史上留下的「电影条目没有片源」空壳。
func TestScanPurgesExistingOrphanMovie(t *testing.T) {
	root := t.TempDir()
	writeStrm(t, filepath.Join(root, "电影", "ABC-123.strm"),
		"http://192.168.50.155:16868/strm/123/drive?drive_id=5&file_id=1&size=10&file_name=x.mp4")

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	lib, err := db.UpsertLibrary("test", root, "movies")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertItem(&store.Item{
		ID: "orphan", LibraryID: lib.ID, ParentID: lib.ID, Type: store.TypeMovie,
		Name: "旧空壳", SortName: "旧空壳", CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetItem("orphan"); err == nil {
		t.Fatal("orphan movie should be purged after scan")
	}
}

// 文件名和目录名都没有 SxxExx，但同名 episodedetails NFO 带完整季集号时，
// 应以 NFO 为准识别为剧集，而不是落到电影条目。
func TestScanEpisodeNFOOverridesFilename(t *testing.T) {
	root := t.TempDir()
	showDir := filepath.Join(root, "日漫", "冰剑的魔术师将要统一世界 (2023) {tmdbid-200777}")
	verDir := filepath.Join(showDir, "Hyouken.no.Majutsushi.ga.Sekai.o.Suberu.II.S01.1080p.CR.WEB-DL.AVC.AAC-EraiRaws")
	if err := os.MkdirAll(verDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stem := "[Erai-raws] Hyouken no Majutsushi ga Sekai o Suberu II - 03 [1080p CR WEB-DL AVC AAC][MultiSub]"
	writeStrm(t, filepath.Join(verDir, stem+".strm"),
		"http://192.168.50.155:16868/strm/1/drive?drive_id=1&file_id=3&size=10&file_name=x.mkv")
	if err := os.WriteFile(filepath.Join(verDir, stem+".nfo"), []byte(
		`<episodedetails><title>第 3 集标题</title><season>2</season><episode>3</episode></episodedetails>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(showDir, "tvshow.nfo"), []byte(
		`<tvshow><title>冰剑的魔术师将要统一世界</title><year>2023</year><season>-1</season><episode>-1</episode></tvshow>`), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "tvshows"); err != nil {
		t.Fatal(err)
	}

	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}
	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	var series, season, episode *store.Item
	for _, it := range items {
		switch it.Type {
		case store.TypeMovie:
			t.Fatalf("unexpected movie item: %+v", it)
		case store.TypeSeries:
			series = it
		case store.TypeSeason:
			season = it
		case store.TypeEpisode:
			episode = it
		}
	}
	if series == nil || season == nil || episode == nil {
		t.Fatalf("missing series/season/episode: %v %v %v", series, season, episode)
	}
	if season.IndexNumber != 2 || episode.ParentIndexNumber != 2 || episode.IndexNumber != 3 {
		t.Fatalf("season/episode numbers = S%d / S%dE%d", season.IndexNumber,
			episode.ParentIndexNumber, episode.IndexNumber)
	}
	if episode.Name != "第 3 集标题" {
		t.Fatalf("episode name = %q", episode.Name)
	}
}

// 同目录只有部分集生成了 NFO 时，缺 NFO 的集沿用同目录 NFO 的季号与文件名集号。
func TestScanMissingNFOUsesDirSeason(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "日漫", "某剧 (2023) {tmdbid-200777}", "Show.II.S01.1080p-EraiRaws")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stem3 := "[Erai-raws] Show II - 03 [1080p CR WEB-DL AVC AAC][MultiSub]"
	stem4 := "[Erai-raws] Show II - 04 [1080p CR WEB-DL AVC AAC][MultiSub]"
	writeStrm(t, filepath.Join(dir, stem3+".strm"),
		"http://192.168.50.155:16868/strm/1/drive?drive_id=1&file_id=3&size=10&file_name=x.mkv")
	writeStrm(t, filepath.Join(dir, stem4+".strm"),
		"http://192.168.50.155:16868/strm/1/drive?drive_id=1&file_id=4&size=10&file_name=y.mkv")
	if err := os.WriteFile(filepath.Join(dir, stem3+".nfo"), []byte(
		`<episodedetails><title>第 3 集</title><season>2</season><episode>3</episode></episodedetails>`), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "tvshows"); err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}
	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, it := range items {
		if it.Type == store.TypeMovie {
			t.Fatalf("unexpected movie item: %+v", it)
		}
		if it.Type == store.TypeEpisode {
			got[fmt.Sprintf("S%dE%d", it.ParentIndexNumber, it.IndexNumber)] = true
		}
	}
	if len(got) != 2 || !got["S2E3"] || !got["S2E4"] {
		t.Fatalf("episodes = %+v, want S2E3 and S2E4", got)
	}
}

// 剧集库中即使某条 STRM 完全没有 NFO、文件名也没有季集标记，
// 仍应归入同目录的剧集，而不是降级成电影。
func TestScanTVShowsLibraryNeverFallsBackToMovie(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "日漫", "某剧 (2023) {tmdbid-200777}", "Show.II.S01.1080p-EraiRaws")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stem := "[Erai-raws] Show II - 03 [1080p CR WEB-DL AVC AAC][MultiSub]"
	writeStrm(t, filepath.Join(dir, stem+".strm"),
		"http://192.168.50.155:16868/strm/1/drive?drive_id=1&file_id=3&size=10&file_name=x.mkv")
	writeStrm(t, filepath.Join(dir, "totally_unrecognized_file.strm"),
		"http://192.168.50.155:16868/strm/1/drive?drive_id=1&file_id=4&size=10&file_name=y.mkv")
	if err := os.WriteFile(filepath.Join(dir, stem+".nfo"), []byte(
		`<episodedetails><title>第 3 集</title><season>2</season><episode>3</episode></episodedetails>`), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "tvshows"); err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}
	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	var seriesID string
	for _, it := range items {
		if it.Type == store.TypeMovie {
			t.Fatalf("tvshows library should never produce movie: %+v", it)
		}
		if it.Type == store.TypeSeries {
			seriesID = it.ID
		}
	}
	episodes := map[string]bool{}
	for _, it := range items {
		if it.Type == store.TypeEpisode {
			if it.SeriesID != seriesID || seriesID == "" {
				t.Fatalf("episode not in same series: %+v (series=%q)", it, seriesID)
			}
			episodes[fmt.Sprintf("S%dE%d", it.ParentIndexNumber, it.IndexNumber)] = true
		}
	}
	if seriesID == "" || len(episodes) != 2 || !episodes["S2E3"] {
		t.Fatalf("expected two episodes in same series/season 2, got %+v", episodes)
	}
}

// 剧集库里连一份 NFO 都没有时，同目录的 STRM 也应归入同一个剧集条目。
func TestScanTVShowsLibraryWithoutAnyNFO(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "日漫", "某剧 (2023) {tmdbid-200777}", "Show.1080p-EraiRaws")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeStrm(t, filepath.Join(dir, "a.strm"),
		"http://192.168.50.155:16868/strm/1/drive?drive_id=1&file_id=1&size=10&file_name=a.mkv")
	writeStrm(t, filepath.Join(dir, "b.strm"),
		"http://192.168.50.155:16868/strm/1/drive?drive_id=1&file_id=2&size=10&file_name=b.mkv")
	writeStrm(t, filepath.Join(dir, "c.strm"),
		"http://192.168.50.155:16868/strm/1/drive?drive_id=1&file_id=3&size=10&file_name=c.mkv")

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "tvshows"); err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}
	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	var seriesID string
	for _, it := range items {
		if it.Type == store.TypeMovie {
			t.Fatalf("tvshows library should never produce movie: %+v", it)
		}
		if it.Type == store.TypeSeries {
			seriesID = it.ID
		}
	}
	eps := map[int]bool{}
	for _, it := range items {
		if it.Type == store.TypeEpisode {
			if it.SeriesID != seriesID || it.ParentIndexNumber != 1 {
				t.Fatalf("episode not in same series/season 1: %+v (series=%q)", it, seriesID)
			}
			eps[it.IndexNumber] = true
		}
	}
	if seriesID == "" || len(eps) != 3 || !eps[1] || !eps[2] || !eps[3] {
		t.Fatalf("expected 3 episodes S1E1-E3 under one series, got %+v", eps)
	}
}

// 电影库里的「第 N 话」「SxxEyy」只是片名的一部分，不能据此拆成剧集；
// 同目录 <movie> NFO 是权威元数据，标题/简介/年份/海报都应生效。
func TestScanMoviesLibraryIgnoresEpisodeMarkers(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "2025", "[King Bee] 1LDK＋J系 いきなり同居？第5話 [KNB-M013]")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stem := "[King Bee] 1LDK＋J系 いきなり同居？密着!？初エッチ!!？第5話 [KNB-M013] - DVDrip-1080p"
	writeStrm(t, filepath.Join(dir, stem+".strm"),
		"http://host/strm/1/drive?drive_id=1&file_id=1&size=100&file_name=a.mkv")
	if err := os.WriteFile(filepath.Join(dir, stem+".nfo"), []byte(
		`<movie><title>1LDK 第5话 NFO 标题</title><plot>本地简介</plot><year>2025</year><premiered>2025-06-20</premiered><rating>6.5</rating></movie>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "poster.png"), []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 同库另一部没有 NFO、文件名带 第6话 的片同样应按电影入库。
	dir2 := filepath.Join(root, "2025", "[nur edel] 社畜シンデレラ [ACNDP-1061]")
	if err := os.MkdirAll(dir2, 0o755); err != nil {
		t.Fatal(err)
	}
	writeStrm(t, filepath.Join(dir2, "社畜シンデレラ 第6話.strm"),
		"http://host/strm/1/drive?drive_id=1&file_id=2&size=100&file_name=b.mkv")

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "movies"); err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}
	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	movies := map[string]*store.Item{}
	for _, it := range items {
		if it.Type == store.TypeEpisode || it.Type == store.TypeSeries {
			t.Fatalf("movies library should not produce %s: %+v", it.Type, it)
		}
		if it.Type == store.TypeMovie {
			movies[it.Name] = it
		}
	}
	if len(movies) != 2 {
		t.Fatalf("movies = %d (%v), want 2", len(movies), movies)
	}
	m := movies["1LDK 第5话 NFO 标题"]
	if m == nil {
		t.Fatalf("NFO title not applied, got %v", movies)
	}
	if m.ProductionYear != 2025 || m.Overview != "本地简介" || m.PremiereDate == "" || m.CommunityRating != 6.5 {
		t.Fatalf("NFO metadata not applied: %+v", m)
	}
	if !strings.HasPrefix(m.ImagePath, "local:") {
		t.Fatalf("local poster not applied: %q", m.ImagePath)
	}
}

func TestVersionNameAndRankUltrawide(t *testing.T) {
	cases := []struct {
		width, height int
		wantRes       string
		wantRank      int
	}{
		// SDR 额外 +100，见 versionRank
		{3840, 1600, "2160p", 100},
		{3440, 1440, "1440p", 600},
		{2560, 1080, "1080p", 1100},
		{1920, 1080, "1080p", 1100},
	}
	for _, tc := range cases {
		meta := strm.Metadata{Width: tc.width, Height: tc.height, VideoRange: "SDR"}
		got := versionName(meta, 0)
		if got != tc.wantRes+" · SDR" {
			t.Errorf("%dx%d versionName = %q, want %q", tc.width, tc.height, got, tc.wantRes+" · SDR")
		}
		if rank := versionRank(meta); rank != tc.wantRank {
			t.Errorf("%dx%d versionRank = %d, want %d", tc.width, tc.height, rank, tc.wantRank)
		}
	}
}

// 季目录里的 season.nfo 决定季的显示名、排序名、简介与首播日期；
// 季海报取剧集根目录的 seasonNN-poster.jpg。没有 season.nfo 时才用「第 N 季」。
func TestScanSeasonNFOAndPoster(t *testing.T) {
	root := t.TempDir()
	showDir := filepath.Join(root, "本地动画 (2017) {tmdbid-67012}")
	if err := os.MkdirAll(showDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(showDir, "tvshow.nfo"), []byte(
		`<tvshow><title>本地动画</title><year>2017</year><tmdbid>67012</tmdbid></tvshow>`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"poster.jpg", "season01-poster.jpg", "season02-poster.jpg"} {
		if err := os.WriteFile(filepath.Join(showDir, name), []byte("img"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	season1 := filepath.Join(showDir, "S1 - Group")
	season2 := filepath.Join(showDir, "S2 - Group")
	writeStrm(t, filepath.Join(season1, "Show.S01E01.strm"),
		"http://host/strm/1/drive?drive_id=1&file_id=1&size=100&file_name=a.mkv")
	writeStrm(t, filepath.Join(season2, "Show.S02E01.strm"),
		"http://host/strm/1/drive?drive_id=1&file_id=2&size=100&file_name=b.mkv")
	if err := os.WriteFile(filepath.Join(season1, "Show.S01E01.nfo"), []byte(
		`<episodedetails><title>第一集</title><season>1</season><episode>1</episode></episodedetails>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(season2, "Show.S02E01.nfo"), []byte(
		`<episodedetails><title>第二季第一集</title><season>2</season><episode>1</episode></episodedetails>`), 0o644); err != nil {
		t.Fatal(err)
	}
	season1NFO := `<season>
  <seasonnumber>1</seasonnumber>
  <title>初识篇</title>
  <sorttitle>季 01</sorttitle>
  <plot>第一季简介</plot>
  <premiered>2017-07-11</premiered>
  <year/>
</season>`
	season2NFO := `<season>
  <seasonnumber>2</seasonnumber>
  <title>完结篇</title>
  <sorttitle>季 02</sorttitle>
  <year>2018</year>
</season>`
	if err := os.WriteFile(filepath.Join(season1, "season.nfo"), []byte(season1NFO), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(season2, "season.nfo"), []byte(season2NFO), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "tvshows"); err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	seasons := map[int]*store.Item{}
	for _, it := range items {
		if it.Type == store.TypeSeason {
			seasons[it.IndexNumber] = it
		}
	}
	if len(seasons) != 2 {
		t.Fatalf("seasons = %d, want 2", len(seasons))
	}
	s1, s2 := seasons[1], seasons[2]
	if s1.Name != "初识篇" || s1.SortName != "季 01" || s1.SortKey != "季 01" {
		t.Fatalf("season 1 name/sort = %q / %q / %q", s1.Name, s1.SortName, s1.SortKey)
	}
	if s1.Overview != "第一季简介" || s1.PremiereDate != "2017-07-11" || s1.ProductionYear != 2017 {
		t.Fatalf("season 1 meta = %q / %q / %d", s1.Overview, s1.PremiereDate, s1.ProductionYear)
	}
	if !strings.HasSuffix(filepath.ToSlash(s1.ImagePath), "/season01-poster.jpg") {
		t.Fatalf("season 1 image = %q", s1.ImagePath)
	}
	if s2.Name != "完结篇" || s2.ProductionYear != 2018 {
		t.Fatalf("season 2 name/year = %q / %d", s2.Name, s2.ProductionYear)
	}
	if !strings.HasSuffix(filepath.ToSlash(s2.ImagePath), "/season02-poster.jpg") {
		t.Fatalf("season 2 image = %q", s2.ImagePath)
	}
}

// season.nfo 的 <seasonnumber> 与单集季号对不上（混放目录）时不能套用，
// 季名退回「第 N 季」。
func TestScanSeasonNFOMismatchIgnored(t *testing.T) {
	root := t.TempDir()
	showDir := filepath.Join(root, "某剧")
	seasonDir := filepath.Join(showDir, "Season 2")
	writeStrm(t, filepath.Join(seasonDir, "某剧.S02E01.strm"),
		"http://host/strm/1/drive?drive_id=1&file_id=1&size=100&file_name=a.mkv")
	if err := os.WriteFile(filepath.Join(seasonDir, "某剧.S02E01.nfo"), []byte(
		`<episodedetails><title>第一集</title><season>2</season><episode>1</episode></episodedetails>`), 0o644); err != nil {
		t.Fatal(err)
	}
	// 放在第 2 季目录，却写着 seasonnumber=1：不能把「第 1 季」的名字套到第 2 季。
	if err := os.WriteFile(filepath.Join(seasonDir, "season.nfo"), []byte(
		`<season><seasonnumber>1</seasonnumber><title>第一季的名字</title></season>`), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "tvshows"); err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	var season *store.Item
	for _, it := range items {
		if it.Type == store.TypeSeason {
			season = it
		}
	}
	if season == nil || season.Name != "第 2 季" {
		t.Fatalf("season = %+v, want default 第 2 季", season)
	}
}

// 同一季常有多个版本目录，season.nfo 可能只放在其中一个目录。
// 无论哪个目录先被扫描，季名都要以带 season.nfo 的目录为准；
// 之后单独刷新缺 NFO 的版本目录，也不能把季名重置成「第 N 季」。
func TestScanSeasonNFOAcrossVersionDirs(t *testing.T) {
	root := t.TempDir()
	shows := []struct {
		dir      string
		title    string
		nfoVer   string // season.nfo 所在版本目录
		wantName string
	}{
		{filepath.Join(root, "剧A (2024) {tmdbid-101}"), "剧A", "Z-Version", "甲季名"},
		{filepath.Join(root, "剧B (2024) {tmdbid-102}"), "剧B", "A-Version", "乙季名"},
	}
	fileID := 1
	var plainStrm string
	for _, sh := range shows {
		if err := os.MkdirAll(sh.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		tvshow := fmt.Sprintf(`<tvshow><title>%s</title><year>2024</year></tvshow>`, sh.title)
		if err := os.WriteFile(filepath.Join(sh.dir, "tvshow.nfo"), []byte(tvshow), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, ver := range []string{"A-Version", "Z-Version"} {
			dir := filepath.Join(sh.dir, ver)
			stem := "Show.S01E01." + ver
			p := filepath.Join(dir, stem+".strm")
			writeStrm(t, p, fmt.Sprintf(
				"http://host/strm/1/drive?drive_id=1&file_id=%d&size=100&file_name=a.mkv", fileID))
			fileID++
			epNFO := `<episodedetails><title>第一集</title><season>1</season><episode>1</episode></episodedetails>`
			if err := os.WriteFile(filepath.Join(dir, stem+".nfo"), []byte(epNFO), 0o644); err != nil {
				t.Fatal(err)
			}
			if ver != sh.nfoVer && plainStrm == "" {
				plainStrm = p
			}
		}
		seasonNFO := fmt.Sprintf(
			`<season><seasonnumber>1</seasonnumber><title>%s</title><sorttitle>季 01</sorttitle></season>`,
			sh.wantName)
		if err := os.WriteFile(filepath.Join(sh.dir, sh.nfoVer, "season.nfo"), []byte(seasonNFO), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("test", root, "tvshows"); err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	libs, _ := db.ListLibraries()
	seasonNames := func() map[string]string {
		t.Helper()
		items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, it := range items {
			if it.Type != store.TypeSeason {
				continue
			}
			series, err := db.GetItem(it.SeriesID)
			if err != nil {
				t.Fatal(err)
			}
			out[series.Name] = it.Name
		}
		return out
	}
	got := seasonNames()
	if len(got) != 2 || got["剧A"] != "甲季名" || got["剧B"] != "乙季名" {
		t.Fatalf("season names = %v, want 甲季名 / 乙季名", got)
	}

	// 模拟实时监控里单个文件重解析（无扫描缓存），且该文件在缺 NFO 的版本目录。
	rel, err := filepath.Rel(root, plainStrm)
	if err != nil {
		t.Fatal(err)
	}
	sc.resetMetaCaches()
	e, err := sc.parseEntry(fileRef{Path: plainStrm, RelPath: filepath.ToSlash(rel)}, "tvshows")
	if err != nil {
		t.Fatal(err)
	}
	if e.SeasonMeta != nil {
		t.Fatalf("plain version dir should not load season nfo: %+v", e.SeasonMeta)
	}
	lib, err := db.GetLibrary(libs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sc.apply(db, lib, e, nil); err != nil {
		t.Fatal(err)
	}
	if got := seasonNames(); got["剧A"] != "甲季名" {
		t.Fatalf("single-file refresh reset season name: %v", got)
	}
}

// 电影库 NFO 的 <set> 入库为合集（BoxSet）：同名电影归入同一个合集，
// NFO 改名/去掉 <set> 后成员关系同步更新，空合集自动清理。
func TestScanMoviesLibraryBoxSetsFromNFO(t *testing.T) {
	root := t.TempDir()
	fileSeq := 0
	writeMovie := func(dirName, title, set string) string {
		dir := filepath.Join(root, dirName)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		fileSeq++
		stem := title + " - 1080p"
		writeStrm(t, filepath.Join(dir, stem+".strm"),
			fmt.Sprintf("http://host/strm/1/drive?drive_id=1&file_id=%d&size=100&file_name=x.mkv", fileSeq))
		nfoBody := `<movie><title>` + title + `</title>`
		if set != "" {
			nfoBody += `<set><name>` + set + `</name><overview>合集简介</overview></set>`
		}
		nfoBody += `</movie>`
		if err := os.WriteFile(filepath.Join(dir, stem+".nfo"), []byte(nfoBody), 0o644); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(dir, stem+".nfo")
	}
	nfoA := writeMovie("2025/片A", "片A", "合集甲")
	writeMovie("2025/片B", "片B", "合集甲")
	nfoC := writeMovie("2025/片C", "片C", "合集乙")
	writeMovie("2025/片D", "片D", "")

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertLibrary("movies", root, "movies"); err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}

	setsByName := func() map[string]*store.BoxSet {
		t.Helper()
		list, total, err := db.ListBoxSets(store.BoxSetQuery{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		if total != len(list) {
			t.Fatalf("list total = %d, len = %d", total, len(list))
		}
		out := map[string]*store.BoxSet{}
		for _, bs := range list {
			out[bs.Name] = bs
		}
		return out
	}
	sets := setsByName()
	if len(sets) != 2 || sets["合集甲"] == nil || sets["合集乙"] == nil {
		t.Fatalf("sets = %+v", sets)
	}
	if sets["合集甲"].ItemCount != 2 || sets["合集乙"].ItemCount != 1 {
		t.Fatalf("counts = %d / %d", sets["合集甲"].ItemCount, sets["合集乙"].ItemCount)
	}
	if sets["合集甲"].Overview != "合集简介" {
		t.Fatalf("overview = %q", sets["合集甲"].Overview)
	}
	members, _, err := db.BoxSetItems(sets["合集甲"].ID, 0, 0, "", false)
	if err != nil || len(members) != 2 {
		t.Fatalf("members = %d, err=%v", len(members), err)
	}

	// 找到每部电影条目 ID，供 RefreshItem 使用。
	libs, _ := db.ListLibraries()
	items, _, err := db.QueryItems(store.ItemQuery{LibraryID: libs[0].ID, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	movieID := map[string]string{}
	for _, it := range items {
		if it.Type == store.TypeMovie {
			movieID[it.Name] = it.ID
		}
	}
	if len(movieID) != 4 {
		t.Fatalf("movies = %v", movieID)
	}

	// 片C 去掉 <set>：合集乙变空被删除。
	if err := os.WriteFile(nfoC, []byte(`<movie><title>片C</title></movie>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.RefreshItem(movieID["片C"]); err != nil {
		t.Fatal(err)
	}
	sets = setsByName()
	if len(sets) != 1 || sets["合集甲"] == nil {
		t.Fatalf("after removing C set: %+v", sets)
	}

	// 片A 改到合集丙：合集甲只剩片B，合集丙 1 部。
	if err := os.WriteFile(nfoA, []byte(
		`<movie><title>片A</title><set><name>合集丙</name></set></movie>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.RefreshItem(movieID["片A"]); err != nil {
		t.Fatal(err)
	}
	sets = setsByName()
	if len(sets) != 2 || sets["合集甲"] == nil || sets["合集丙"] == nil ||
		sets["合集甲"].ItemCount != 1 || sets["合集丙"].ItemCount != 1 {
		t.Fatalf("after moving A set: %+v", sets)
	}
}

func TestApplyLocalClearLogo(t *testing.T) {
	dir := t.TempDir()
	logo := filepath.Join(dir, "clearlogo.png")
	if err := os.WriteFile(logo, []byte("PNG"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := "local:" + filepath.ToSlash(logo)

	movie := &store.Item{}
	applyLocalMeta(movie, entry{ClearLogo: logo})
	if movie.LogoPath != want {
		t.Fatalf("movie logo = %q, want %q", movie.LogoPath, want)
	}
	series := &store.Item{}
	applySeriesLocalMeta(series, nil, "", "", logo)
	if series.LogoPath != want {
		t.Fatalf("series logo = %q, want %q", series.LogoPath, want)
	}
	season := &store.Item{}
	applySeasonLocalMeta(season, nil, "", logo)
	if season.LogoPath != want {
		t.Fatalf("season logo = %q, want %q", season.LogoPath, want)
	}
	// 没有本地 clearlogo 时不能抹掉已有 logo。
	existing := &store.Item{LogoPath: "images/tmdb.png"}
	applyLocalMeta(existing, entry{})
	applySeriesLocalMeta(existing, nil, "", "", "")
	if existing.LogoPath != "images/tmdb.png" {
		t.Fatalf("existing logo cleared: %q", existing.LogoPath)
	}
}

func TestApplyLocalMetaEpisodeTitleFlag(t *testing.T) {
	withTitle := &store.Item{Type: store.TypeEpisode, Name: "第 1 集"}
	applyLocalMeta(withTitle, entry{Local: &nfo.Metadata{Title: "忍空 剧场版"}})
	if withTitle.Name != "忍空 剧场版" || !withTitle.NameFromNFO {
		t.Fatalf("NFO title not applied/flagged: %+v", withTitle)
	}

	withoutTitle := &store.Item{Type: store.TypeEpisode, Name: "第 1 集"}
	applyLocalMeta(withoutTitle, entry{Local: &nfo.Metadata{}})
	if withoutTitle.NameFromNFO {
		t.Fatal("empty NFO title must not set NameFromNFO")
	}
}

// 第三方工具把 "...e.2026.EP01" 误写成 <episode>2026</episode> 时，
// 扫描不能生成「第 2026 集」；删掉坏 NFO 重扫后也不应留下旧集空壳。
func TestYearLikeNFOEpisodeIgnoredAndRescanLeavesNoOrphan(t *testing.T) {
	root := t.TempDir()
	showDir := filepath.Join(root, "剧集", "花样少年少女 (2026) {tmdb-254492}")
	dir := filepath.Join(showDir, "Hanazakari.no.Kimitachi.e.2026.S01.1080p.HULU.WEB-DL")
	stem := "Hanazakari.no.Kimitachi.e.2026.EP01.1080p.HULU.WEB-DL"
	strmPath := filepath.Join(dir, stem+".strm")
	nfoPath := filepath.Join(dir, stem+".nfo")
	writeStrm(t, strmPath, "http://192.168.50.155:16868/strm/123/drive?drive_id=6&file_id=1&size=10&file_name=a.mp4")
	if err := os.WriteFile(nfoPath, []byte(`<episodedetails><title>错集</title><season>1</season><episode>2026</episode></episodedetails>`), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	lib, err := db.UpsertLibrary("test", root, "tvshows")
	if err != nil {
		t.Fatal(err)
	}
	sc := New(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))

	episodes := func() []*store.Item {
		items, _, err := db.QueryItems(store.ItemQuery{LibraryID: lib.ID, Recursive: true, Types: []string{store.TypeEpisode}})
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}
	got := episodes()
	if len(got) != 1 || got[0].IndexNumber != 1 {
		t.Fatalf("with bad NFO: episodes=%+v, want one S01E01", got)
	}

	if err := os.Remove(nfoPath); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.ScanAll(); err != nil {
		t.Fatal(err)
	}
	got = episodes()
	if len(got) != 1 || got[0].IndexNumber != 1 {
		t.Fatalf("after deleting NFO: episodes=%+v, want one S01E01", got)
	}
}
