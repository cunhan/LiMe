package store

import (
	"testing"
	"time"
)

func TestPurgeOrphanItems(t *testing.T) {
	db := newTestDB(t)
	seedLibrary(t, db)
	now := time.Now()
	items := []*Item{
		{ID: "m1", LibraryID: "lib", ParentID: "lib", Type: TypeMovie, Name: "有片源", SortName: "a", CreatedAt: now},
		{ID: "m2", LibraryID: "lib", ParentID: "lib", Type: TypeMovie, Name: "没片源", SortName: "b", CreatedAt: now},
	}
	for _, it := range items {
		if err := db.UpsertItem(it); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.UpsertMediaSource(&MediaSource{
		ID: "s1", ItemID: "m1", StrmPath: "/strm/m1.strm", URL: "http://x/1",
	}); err != nil {
		t.Fatal(err)
	}

	n, err := db.PurgeOrphanItems()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("purged = %d, want 1", n)
	}
	if _, err := db.GetItem("m1"); err != nil {
		t.Fatal("item with source should stay")
	}
	if _, err := db.GetItem("m2"); err == nil {
		t.Fatal("orphan item should be removed")
	}
}

func TestPurgeOrphanItemsInLibraryOnlyTouchesThatLibrary(t *testing.T) {
	db := newTestDB(t)
	seedLibrary(t, db)
	if _, err := db.Exec(
		`INSERT INTO libraries (id, name, path, kind, created_at) VALUES ('lib2','另一个','/other','movies',?)`,
		time.Now().Unix(),
	); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, it := range []*Item{
		{ID: "m1", LibraryID: "lib", ParentID: "lib", Type: TypeMovie, Name: "有片源", SortName: "a", CreatedAt: now},
		{ID: "m2", LibraryID: "lib", ParentID: "lib", Type: TypeMovie, Name: "没片源", SortName: "b", CreatedAt: now},
		{ID: "m3", LibraryID: "lib2", ParentID: "lib2", Type: TypeMovie, Name: "别的库", SortName: "c", CreatedAt: now},
	} {
		if err := db.UpsertItem(it); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.UpsertMediaSource(&MediaSource{
		ID: "s1", ItemID: "m1", StrmPath: "/strm/m1.strm", URL: "http://x/1",
	}); err != nil {
		t.Fatal(err)
	}

	n, err := db.PurgeOrphanItemsInLibrary("lib")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("purged = %d, want 1", n)
	}
	if _, err := db.GetItem("m1"); err != nil {
		t.Fatal("item with source should stay")
	}
	if _, err := db.GetItem("m2"); err == nil {
		t.Fatal("orphan item in target library should be removed")
	}
	if _, err := db.GetItem("m3"); err != nil {
		t.Fatal("other library should be untouched")
	}
}

func TestItemIDByCloudFile(t *testing.T) {
	db := newTestDB(t)
	seedLibrary(t, db)
	now := time.Now()
	if err := db.UpsertItem(&Item{
		ID: "m1", LibraryID: "lib", ParentID: "lib", Type: TypeMovie,
		Name: "a", SortName: "a", CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertMediaSource(&MediaSource{
		ID: "s1", ItemID: "m1", StrmPath: "/strm/a.strm", URL: "http://x/a",
		DriveID: "5", CloudFileID: "100",
	}); err != nil {
		t.Fatal(err)
	}

	got, err := db.ItemIDByCloudFile("lib", "5", "100", TypeMovie)
	if err != nil {
		t.Fatal(err)
	}
	if got != "m1" {
		t.Fatalf("item = %q, want m1", got)
	}
	if got, _ := db.ItemIDByCloudFile("lib", "5", "404", TypeMovie); got != "" {
		t.Fatalf("missing file should return empty, got %q", got)
	}
	if got, _ := db.ItemIDByCloudFile("lib", "5", "", TypeMovie); got != "" {
		t.Fatalf("empty file id should return empty, got %q", got)
	}
	if got, _ := db.ItemIDByCloudFile("lib", "5", "100", TypeEpisode); got != "" {
		t.Fatalf("type mismatch should return empty, got %q", got)
	}
}

func TestPurgeOrphanItemsSkipsEmptySourceTable(t *testing.T) {
	db := newTestDB(t)
	seedLibrary(t, db)
	if err := db.UpsertItem(&Item{
		ID: "m1", LibraryID: "lib", ParentID: "lib", Type: TypeMovie,
		Name: "x", SortName: "x", CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	n, err := db.PurgeOrphanItems()
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("purged = %d, want 0 when source table empty", n)
	}
	if _, err := db.GetItem("m1"); err != nil {
		t.Fatal("item should be kept when source table is empty")
	}
}

func TestPurgeOrphanScrapeFailures(t *testing.T) {
	db := newTestDB(t)
	seedLibrary(t, db)
	if err := db.UpsertItem(&Item{
		ID: "m1", LibraryID: "lib", ParentID: "lib", Type: TypeMovie,
		Name: "有效条目", SortName: "有效条目", CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordScrapeFailure("m1", FailureNotFound, "404"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO scrape_failures (item_id, kind, detail, updated_at)
		VALUES ('gone', 'not_found', 'legacy', 0)`); err != nil {
		t.Fatal(err)
	}

	n, err := db.PurgeOrphanScrapeFailures()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("purged = %d, want 1", n)
	}
	if ok, err := db.HasScrapeFailure("m1"); err != nil || !ok {
		t.Fatalf("valid failure should stay: ok=%v err=%v", ok, err)
	}
	if ok, err := db.HasScrapeFailure("gone"); err != nil || ok {
		t.Fatalf("orphan failure should be removed: ok=%v err=%v", ok, err)
	}
}

// NFO 集号变动后旧单集会失去片源；增量扫描只清本轮之前没再更新的旧空壳，
// 全量扫描（before=0）清整库，并顺手清掉因此变空的季/剧。
func TestPurgeOrphanEpisodesInLibrary(t *testing.T) {
	db := newTestDB(t)
	seedLibrary(t, db)
	now := time.Now()
	for _, it := range []*Item{
		{ID: "s1", LibraryID: "lib", ParentID: "lib", Type: TypeSeries, Name: "剧", SortName: "剧", CreatedAt: now},
		{ID: "se1", LibraryID: "lib", ParentID: "s1", Type: TypeSeason, Name: "第 1 季", SeriesID: "s1", IndexNumber: 1, CreatedAt: now},
		{ID: "e1", LibraryID: "lib", ParentID: "se1", Type: TypeEpisode, Name: "第 1 集", SeriesID: "s1", SeasonID: "se1", IndexNumber: 1, CreatedAt: now},
		{ID: "e2026", LibraryID: "lib", ParentID: "se1", Type: TypeEpisode, Name: "第 2026 集", SeriesID: "s1", SeasonID: "se1", IndexNumber: 2026, CreatedAt: now},
		{ID: "fresh", LibraryID: "lib", ParentID: "se1", Type: TypeEpisode, Name: "新集", SeriesID: "s1", SeasonID: "se1", IndexNumber: 2, CreatedAt: now},
		{ID: "s2", LibraryID: "lib", ParentID: "lib", Type: TypeSeries, Name: "空剧", SortName: "空剧", CreatedAt: now},
		{ID: "se2", LibraryID: "lib", ParentID: "s2", Type: TypeSeason, Name: "第 1 季", SeriesID: "s2", IndexNumber: 1, CreatedAt: now},
		{ID: "e2", LibraryID: "lib", ParentID: "se2", Type: TypeEpisode, Name: "第 2026 集", SeriesID: "s2", SeasonID: "se2", IndexNumber: 2026, CreatedAt: now},
	} {
		if err := db.UpsertItem(it); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.UpsertMediaSource(&MediaSource{
		ID: "src1", ItemID: "e1", StrmPath: "/strm/e1.strm", URL: "http://x/1",
	}); err != nil {
		t.Fatal(err)
	}
	// 旧空壳的 updated_at 早于本轮扫描开始；fresh 是本轮刚建的。
	if _, err := db.Exec(`UPDATE items SET updated_at = 100 WHERE id IN ('e2026','se1','s1','e2','se2','s2')`); err != nil {
		t.Fatal(err)
	}

	before := time.Now().Unix()
	n, err := db.PurgeOrphanEpisodesInLibrary("lib", before, true)
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("purged = %d, want 4 (e2026, e2, se2, s2)", n)
	}
	if _, err := db.GetItem("e2026"); err == nil {
		t.Fatal("orphan e2026 should be removed")
	}
	if _, err := db.GetItem("se2"); err == nil {
		t.Fatal("empty season should be removed")
	}
	if _, err := db.GetItem("s2"); err == nil {
		t.Fatal("empty series should be removed")
	}
	if _, err := db.GetItem("fresh"); err != nil {
		t.Fatal("fresh episode should be kept")
	}
	// 全量扫描 before=0 时连本轮刚建但无片源的空壳也清掉，并清空变空的季/剧。
	n, err = db.PurgeOrphanEpisodesInLibrary("lib", 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("full purge = %d, want 1 (fresh)", n)
	}
	if _, err := db.GetItem("e1"); err != nil {
		t.Fatal("episode with source should stay")
	}
	if _, err := db.GetItem("se1"); err != nil {
		t.Fatal("season with sourced episode should stay")
	}
}
