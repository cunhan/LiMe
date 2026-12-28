package scrape

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lime/internal/config"
	"lime/internal/mediaimage"
	"lime/internal/store"
)

func newMediaArtTestScraper(t *testing.T, handler http.Handler) (*Scraper, *store.DB, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "strm")
	mediaDir := filepath.Join(root, "电影")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO libraries (id,name,path,kind,created_at) VALUES ('lib','测试',?,'movies',?)`,
		root, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertItem(&store.Item{
		ID: "m1", LibraryID: "lib", ParentID: "lib",
		Type: store.TypeMovie, Name: "电影", TmdbID: "999",
	}); err != nil {
		t.Fatal(err)
	}
	strm := filepath.ToSlash(filepath.Join(mediaDir, "movie.strm"))
	if _, err := db.Exec(`INSERT INTO media_sources (id,item_id,strm_path,url,updated_at)
		VALUES ('src1','m1',?,'http://example.invalid',?)`, strm, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	s := New(config.Config{
		DataDir:       dir,
		TMDBAPIKeys:   []string{"test-key"},
		TMDBLanguage:  "zh-CN",
		TMDBBaseURL:   srv.URL,
		TMDBImageBase: srv.URL,
	}, db, slog.Default())
	s.paceInterval = 0
	return s, db, mediaDir
}

func TestDownloadMediaImageEmbyNamesAndPreserveOnRescan(t *testing.T) {
	s, db, mediaDir := newMediaArtTestScraper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/w780/p.jpg":
			_, _ = w.Write([]byte("POSTER"))
		case "/original/b.png":
			_, _ = w.Write([]byte("BACKDROP"))
		case "/w500/l.png":
			_, _ = w.Write([]byte("LOGO"))
		default:
			http.NotFound(w, r)
		}
	}))
	it, err := db.GetItem("m1")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		kind, path, size, season, want string
		body                           string
	}{
		{"poster", "/p.jpg", "w780", "", "poster.jpg", "POSTER"},
		{"backdrop", "/b.png", "original", "", "fanart.png", "BACKDROP"},
		{"logo", "/l.png", "w500", "", "clearlogo.png", "LOGO"},
		{"season", "/p.jpg", "w780", "1", "season01-poster.jpg", "POSTER"},
	}
	for _, c := range cases {
		rel := s.downloadMediaImage(context.Background(), it, c.kind, c.path, c.size, c.season)
		if !mediaimage.IsMedia(rel) {
			t.Fatalf("%s rel = %q, want media:", c.kind, rel)
		}
		full := mediaimage.FullPath(rel)
		if filepath.Dir(full) != mediaDir || filepath.Base(full) != c.want {
			t.Fatalf("%s full = %q, want %s", c.kind, full, c.want)
		}
		data, err := os.ReadFile(full)
		if err != nil || string(data) != c.body {
			t.Fatalf("%s content = %q, err=%v", c.kind, data, err)
		}
	}

	// 刮削写入后重扫读到同名本地图，不能把 media: 降级为 local:。
	if err := s.db.SetPoster("m1", s.downloadMediaImage(context.Background(), it, "poster", "/p.jpg", "w780", "")); err != nil {
		t.Fatal(err)
	}
	it.ScanDir = filepath.ToSlash(mediaDir)
	it.ImagePath = "local:" + filepath.ToSlash(filepath.Join(mediaDir, "poster.jpg"))
	if err := db.UpsertItem(it); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetItem("m1")
	if err != nil {
		t.Fatal(err)
	}
	if !mediaimage.IsMedia(got.ImagePath) {
		t.Fatalf("rescan downgraded media: to %q", got.ImagePath)
	}

	// 媒体目录不应残留同基础名的其他扩展名。
	if _, err := os.Stat(filepath.Join(mediaDir, "poster.png")); !os.IsNotExist(err) {
		t.Fatalf("stale poster.png should be removed: %v", err)
	}
}

func TestDownloadStillToCacheOnDemand(t *testing.T) {
	calls := 0
	s, _, _ := newMediaArtTestScraper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/w185/still.jpg" {
			calls++
			_, _ = w.Write([]byte("STILL"))
			return
		}
		http.NotFound(w, r)
	}))
	link := mediaimage.TMDBLink("w185", "/still.jpg")

	full, err := s.DownloadStillToCache(context.Background(), link)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filepath.ToSlash(full), "/image-cache/stills/") {
		t.Fatalf("still cache path = %q", full)
	}
	if data, err := os.ReadFile(full); err != nil || string(data) != "STILL" {
		t.Fatalf("still content = %q, err=%v", data, err)
	}
	// 第二次命中缓存，不发网络请求。
	if _, err := s.DownloadStillToCache(context.Background(), link); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("tmdb image requests = %d, want 1", calls)
	}
	if _, err := s.DownloadStillToCache(context.Background(), "images/abc.jpg"); err == nil {
		t.Fatal("non-tmdb link should fail")
	}
}

func TestMigrateLegacyImagesToMediaDirAndLinks(t *testing.T) {
	s, db, _ := newMediaArtTestScraper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tv/999/season/1" {
			_, _ = w.Write([]byte(`{"episodes":[{"episode_number":1,"still_path":"/still.jpg"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	imagesDir := filepath.Join(s.cfg.DataDir, "images")
	if err := os.MkdirAll(imagesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	posterHash := "0123456789abcdef01234567"
	backdropHash := "111111111111111111111111"
	logoHash := "222222222222222222222222"
	stillHash := "333333333333333333333333"
	for _, name := range []string{posterHash, backdropHash, stillHash} {
		if err := os.WriteFile(filepath.Join(imagesDir, name+".jpg"), []byte("IMG-"+name[:4]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(imagesDir, logoHash+".png"), []byte("IMG-LOGO"), 0o644); err != nil {
		t.Fatal(err)
	}
	seriesDir := filepath.Join(s.cfg.DataDir, "strm", "剧集")
	seasonDir := filepath.Join(seriesDir, "Season 01")
	if err := os.MkdirAll(seasonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seriesDir, "tvshow.nfo"), []byte("<tvshow/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertItem(&store.Item{
		ID: "s1", LibraryID: "lib", ParentID: "lib", Type: store.TypeSeries,
		Name: "剧集", TmdbID: "999",
		ImagePath:    "images/" + posterHash + ".jpg",
		BackdropPath: "images/" + backdropHash + ".jpg",
		LogoPath:     "images/" + logoHash + ".png",
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertItem(&store.Item{
		ID: "e1", LibraryID: "lib", ParentID: "s1", Type: store.TypeEpisode,
		Name: "第 1 集", SeriesID: "s1", ParentIndexNumber: 1, IndexNumber: 1,
		ImagePath: "images/" + stillHash + ".jpg",
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertItem(&store.Item{
		ID: "e2", LibraryID: "lib", ParentID: "s1", Type: store.TypeEpisode,
		Name: "第 2 集", SeriesID: "s1", ParentIndexNumber: 1, IndexNumber: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO media_sources (id,item_id,strm_path,url,updated_at)
		VALUES ('src2','e2',?,'http://example.invalid',?)`,
		filepath.ToSlash(filepath.Join(seasonDir, "e2.strm")), time.Now().Unix()); err != nil {
		t.Fatal(err)
	}

	if err := s.MigrateLegacyImages(context.Background()); err != nil {
		t.Fatal(err)
	}
	series, err := db.GetItem("s1")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ rel, name string }{
		{series.ImagePath, "poster.jpg"},
		{series.BackdropPath, "fanart.jpg"},
		{series.LogoPath, "clearlogo.png"},
	} {
		if !mediaimage.IsMedia(c.rel) || filepath.Base(mediaimage.FullPath(c.rel)) != c.name {
			t.Fatalf("migrated rel = %q, want media:%s", c.rel, c.name)
		}
		if _, err := os.Stat(mediaimage.FullPath(c.rel)); err != nil {
			t.Fatal(err)
		}
	}
	ep, err := db.GetItem("e1")
	if err != nil {
		t.Fatal(err)
	}
	if ep.ImagePath != "tmdb:w185/still.jpg" {
		t.Fatalf("episode still = %q, want tmdb link", ep.ImagePath)
	}
	// 迁移成功后无引用的旧缓存文件应被清理。
	if entries, err := os.ReadDir(imagesDir); err != nil || len(entries) != 0 {
		t.Fatalf("legacy image cache should be empty: %v %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(seriesDir, "poster.jpg")); err != nil {
		t.Fatal(err)
	}
}

// setupSeasonLibrary 建一个剧集根目录 + 标准季目录 + 季/单集条目，供季海报目录测试使用。
func setupSeasonLibrary(t *testing.T, s *Scraper, db *store.DB) (seriesDir, seasonDir string, season *store.Item) {
	t.Helper()
	root := filepath.Join(s.cfg.DataDir, "strm")
	seriesDir = filepath.Join(root, "剧集")
	seasonDir = filepath.Join(seriesDir, "Season 01")
	if err := os.MkdirAll(seasonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seriesDir, "tvshow.nfo"), []byte("<tvshow/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertItem(&store.Item{
		ID: "s1", LibraryID: "lib", ParentID: "lib", Type: store.TypeSeries,
		Name: "剧集", TmdbID: "999",
	}); err != nil {
		t.Fatal(err)
	}
	season = &store.Item{
		ID: "se1", LibraryID: "lib", ParentID: "s1", SeriesID: "s1",
		Type: store.TypeSeason, Name: "第 1 季", IndexNumber: 1,
	}
	if err := db.UpsertItem(season); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertItem(&store.Item{
		ID: "e1", LibraryID: "lib", ParentID: "se1", SeriesID: "s1", SeasonID: "se1",
		Type: store.TypeEpisode, Name: "第 1 集", ParentIndexNumber: 1, IndexNumber: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO media_sources (id,item_id,strm_path,url,updated_at)
		VALUES ('src-season','e1',?,'http://example.invalid',?)`,
		filepath.ToSlash(filepath.Join(seasonDir, "e1.strm")), time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	return seriesDir, seasonDir, season
}

func TestSeasonPosterWrittenToSeriesDir(t *testing.T) {
	s, db, _ := newMediaArtTestScraper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/w780/p.jpg" {
			_, _ = w.Write([]byte("SEASON-POSTER"))
			return
		}
		http.NotFound(w, r)
	}))
	seriesDir, _, season := setupSeasonLibrary(t, s, db)
	rel := s.downloadMediaImage(context.Background(), season, "season", "/p.jpg", "w780", "1")
	full := mediaimage.FullPath(rel)
	if !mediaimage.IsMedia(rel) || filepath.Dir(full) != seriesDir || filepath.Base(full) != "season01-poster.jpg" {
		t.Fatalf("season poster = %q, want %s", rel, filepath.Join(seriesDir, "season01-poster.jpg"))
	}
	if data, err := os.ReadFile(full); err != nil || string(data) != "SEASON-POSTER" {
		t.Fatalf("season poster content = %q, err=%v", data, err)
	}
}

func TestRelocateSeasonPostersToSeriesDir(t *testing.T) {
	s, db, _ := newMediaArtTestScraper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	seriesDir, seasonDir, season := setupSeasonLibrary(t, s, db)
	old := filepath.Join(seasonDir, "season01-poster.jpg")
	if err := os.WriteFile(old, []byte("OLD-SEASON"), 0o644); err != nil {
		t.Fatal(err)
	}
	season.ImagePath = mediaimage.Encode(old)
	if err := db.UpsertItem(season); err != nil {
		t.Fatal(err)
	}
	if err := s.MigrateLegacyImages(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetItem("se1")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(seriesDir, "season01-poster.jpg")
	if got.ImagePath != mediaimage.Encode(want) {
		t.Fatalf("season image_path = %q, want %q", got.ImagePath, mediaimage.Encode(want))
	}
	if data, err := os.ReadFile(want); err != nil || string(data) != "OLD-SEASON" {
		t.Fatalf("relocated poster = %q, err=%v", data, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old season poster should be removed: %v", err)
	}
}

// 非标准季目录（无 tvshow.nfo、目录名带独立 Sxx）+ 剧集海报/背景也落在季目录，
// 对应《女友的朋友》这类的存量修复：一致识别剧目录根并搬迁所有剧集/季图片。
func TestRelocateSeriesImagesFromNonStandardSeasonDir(t *testing.T) {
	s, db, _ := newMediaArtTestScraper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	root := filepath.Join(s.cfg.DataDir, "strm")
	seriesDir := filepath.Join(root, "女友的朋友 (2026) {tmdbid-336654}")
	seasonDir := filepath.Join(seriesDir,
		"[Tsukigakirei] Kanojo no Tomodachi S01 [WebRip 1080P HEVC-10bit AAC][CHS_JPN&CHT_JPN][Uncencored]")
	if err := os.MkdirAll(seasonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertItem(&store.Item{
		ID: "s1", LibraryID: "lib", ParentID: "lib", Type: store.TypeSeries,
		Name: "女友的朋友", TmdbID: "336654",
	}); err != nil {
		t.Fatal(err)
	}
	season := &store.Item{
		ID: "se1", LibraryID: "lib", ParentID: "s1", SeriesID: "s1",
		Type: store.TypeSeason, IndexNumber: 1,
	}
	if err := db.UpsertItem(season); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertItem(&store.Item{
		ID: "e1", LibraryID: "lib", ParentID: "se1", SeriesID: "s1", SeasonID: "se1",
		Type: store.TypeEpisode, ParentIndexNumber: 1, IndexNumber: 1,
		BackdropPath: mediaimage.Encode(filepath.Join(seasonDir, "fanart.jpg")),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO media_sources (id,item_id,strm_path,url,updated_at)
		VALUES ('src-gf','e1',?,'http://example.invalid',?)`,
		filepath.ToSlash(filepath.Join(seasonDir, "e1.strm")), time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	oldPoster := filepath.Join(seasonDir, "poster.jpg")
	oldFanart := filepath.Join(seasonDir, "fanart.jpg")
	oldSeason := filepath.Join(seasonDir, "season01-poster.jpg")
	for _, f := range []struct{ name, body string }{
		{oldPoster, "SERIES-POSTER"}, {oldFanart, "FANART"}, {oldSeason, "SEASON-POSTER"},
	} {
		if err := os.WriteFile(f.name, []byte(f.body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	series, err := db.GetItem("s1")
	if err != nil {
		t.Fatal(err)
	}
	series.ImagePath = mediaimage.Encode(oldPoster)
	series.BackdropPath = mediaimage.Encode(oldFanart)
	if err := db.UpsertItem(series); err != nil {
		t.Fatal(err)
	}
	season.ImagePath = mediaimage.Encode(oldSeason)
	season.BackdropPath = mediaimage.Encode(oldFanart)
	if err := db.UpsertItem(season); err != nil {
		t.Fatal(err)
	}
	if dir, ok := db.SeriesMediaDir("s1"); !ok || dir != seriesDir {
		t.Fatalf("SeriesMediaDir = %q, %v, want %q", dir, ok, seriesDir)
	}
	if err := s.MigrateLegacyImages(context.Background()); err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		id, column, name, body string
	}{
		{"s1", "image_path", "poster.jpg", "SERIES-POSTER"},
		{"s1", "backdrop_path", "fanart.jpg", "FANART"},
		{"se1", "image_path", "season01-poster.jpg", "SEASON-POSTER"},
		{"se1", "backdrop_path", "fanart.jpg", "FANART"},
		{"e1", "backdrop_path", "fanart.jpg", "FANART"},
	}
	for _, c := range checks {
		it, err := db.GetItem(c.id)
		if err != nil {
			t.Fatal(err)
		}
		got := it.ImagePath
		if c.column == "backdrop_path" {
			got = it.BackdropPath
		}
		want := mediaimage.Encode(filepath.Join(seriesDir, c.name))
		if got != want {
			t.Errorf("%s.%s = %q, want %q", c.id, c.column, got, want)
		}
		if data, err := os.ReadFile(mediaimage.FullPath(want)); err != nil || string(data) != c.body {
			t.Errorf("%s content = %q, err=%v", c.name, data, err)
		}
	}
	for _, old := range []string{oldPoster, oldFanart, oldSeason} {
		if _, err := os.Stat(old); !os.IsNotExist(err) {
			t.Errorf("old season image should be removed: %s (%v)", old, err)
		}
	}
}

func TestReconcileMediaRefsClearsDeletedFiles(t *testing.T) {
	s, db, mediaDir := newMediaArtTestScraper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	poster := filepath.Join(mediaDir, "poster.jpg")
	if err := os.WriteFile(poster, []byte("X"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := db.SetPoster("m1", mediaimage.Encode(poster)); err != nil {
		t.Fatal(err)
	}
	if cleared, err := s.ReconcileImageRefs(); err != nil || cleared != 0 {
		t.Fatalf("existing media ref cleared = %d, err = %v", cleared, err)
	}
	if err := os.Remove(poster); err != nil {
		t.Fatal(err)
	}
	if cleared, err := s.ReconcileImageRefs(); err != nil || cleared != 1 {
		t.Fatalf("deleted media ref cleared = %d, err = %v", cleared, err)
	}
	got, err := db.GetItem("m1")
	if err != nil || got.ImagePath != "" {
		t.Fatalf("image_path after reconcile = %q, err = %v", got.ImagePath, err)
	}
}
