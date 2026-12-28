package store

import "testing"

// ClearImageRefs 只清掉指定缺失引用对应的字段并重置检查状态，不改正常图片和 local: 路径。
func TestClearImageRefs(t *testing.T) {
	db := newTestDB(t)
	lib, err := db.UpsertLibrary("电影", "/strm/电影", "movies")
	if err != nil {
		t.Fatal(err)
	}
	seed := func(id, image, backdrop, logo string) {
		t.Helper()
		if err := db.UpsertItem(&Item{
			ID: id, LibraryID: lib.ID, ParentID: lib.ID,
			Type: TypeMovie, Name: id, SortName: id, TmdbID: "1",
			ImagePath: image, BackdropPath: backdrop, LogoPath: logo,
		}); err != nil {
			t.Fatal(err)
		}
	}
	seed("m1", "images/keep.jpg", "images/missing-b.jpg", "images/missing-l.png")
	seed("m2", "images/missing-p.jpg", "images/keep2.jpg", "")
	seed("m3", "local:/strm/x/poster.jpg", "", "")
	for _, id := range []string{"m1", "m2"} {
		if _, err := db.Exec(`UPDATE items SET art_checked_at = 1700000000, art_missing = 1, logo_checked = 1 WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
	}

	cleared, err := db.ClearImageRefs([]string{
		"images/missing-b.jpg", "images/missing-l.png", "images/missing-p.jpg", "images/nope.jpg",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cleared != 3 {
		t.Fatalf("cleared = %d, want 3", cleared)
	}

	m1, err := db.GetItem("m1")
	if err != nil {
		t.Fatal(err)
	}
	if m1.ImagePath != "images/keep.jpg" || m1.BackdropPath != "" || m1.LogoPath != "" {
		t.Fatalf("m1 = image:%q backdrop:%q logo:%q", m1.ImagePath, m1.BackdropPath, m1.LogoPath)
	}
	m2, err := db.GetItem("m2")
	if err != nil {
		t.Fatal(err)
	}
	if m2.ImagePath != "" || m2.BackdropPath != "images/keep2.jpg" {
		t.Fatalf("m2 = image:%q backdrop:%q", m2.ImagePath, m2.BackdropPath)
	}
	m3, err := db.GetItem("m3")
	if err != nil {
		t.Fatal(err)
	}
	if m3.ImagePath != "local:/strm/x/poster.jpg" {
		t.Fatalf("local poster changed: %q", m3.ImagePath)
	}
	var checked, missing, logoChecked int
	if err := db.QueryRow(`SELECT art_checked_at, art_missing, logo_checked FROM items WHERE id = 'm1'`).
		Scan(&checked, &missing, &logoChecked); err != nil {
		t.Fatal(err)
	}
	if checked != 0 || missing != 0 || logoChecked != 0 {
		t.Fatalf("m1 flags = %d,%d,%d, want 0,0,0", checked, missing, logoChecked)
	}

	// 重复清同一批路径不应再影响任何行。
	cleared, err = db.ClearImageRefs([]string{"images/missing-b.jpg", "images/missing-l.png", "images/missing-p.jpg"})
	if err != nil {
		t.Fatal(err)
	}
	if cleared != 0 {
		t.Fatalf("second cleared = %d, want 0", cleared)
	}
}

// 本地 clearlogo 优先：重扫不能把刮削/上传的 logo 清空，也不能被 TMDB 覆盖；
// local: 图被删后指向本次扫描目录的旧路径要清掉。
func TestUpsertPreservesLocalLogo(t *testing.T) {
	db := newTestDB(t)
	lib, err := db.UpsertLibrary("电影", "/strm", "movies")
	if err != nil {
		t.Fatal(err)
	}
	const dir = "/strm/作品"
	base := &Item{
		ID: "m-logo", LibraryID: lib.ID, ParentID: lib.ID,
		Type: TypeMovie, Name: "作品", SortName: "作品",
		ScanDir: dir,
	}
	withLogo := func(logo string) *Item {
		it := *base
		it.LogoPath = logo
		return &it
	}
	if err := db.UpsertItem(withLogo("local:" + dir + "/clearlogo.png")); err != nil {
		t.Fatal(err)
	}
	got, _ := db.GetItem("m-logo")
	if got.LogoPath != "local:"+dir+"/clearlogo.png" {
		t.Fatalf("local logo = %q", got.LogoPath)
	}
	// TMDB 刮削不能覆盖本地图。
	if err := db.UpdateItemLogo("m-logo", "images/tmdb.png"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateItemMetadata("m-logo", MetadataUpdate{LogoPath: "images/tmdb.png"}); err != nil {
		t.Fatal(err)
	}
	got, _ = db.GetItem("m-logo")
	if got.LogoPath != "local:"+dir+"/clearlogo.png" {
		t.Fatalf("tmdb overwrote local logo: %q", got.LogoPath)
	}
	// 本地图仍在（重扫又读到了）时写入同一个 local: 路径。
	if err := db.UpsertItem(withLogo("local:" + dir + "/clearlogo.png")); err != nil {
		t.Fatal(err)
	}
	got, _ = db.GetItem("m-logo")
	if got.LogoPath != "local:"+dir+"/clearlogo.png" {
		t.Fatalf("local logo lost on rescan: %q", got.LogoPath)
	}
	// 刮削/手动上传的 logo 在空图重扫时不能被清空。
	if err := db.SetItemImage("m-logo", "Logo", "images/tmdb.png"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertItem(withLogo("")); err != nil {
		t.Fatal(err)
	}
	got, _ = db.GetItem("m-logo")
	if got.LogoPath != "images/tmdb.png" {
		t.Fatalf("tmdb logo lost on rescan: %q", got.LogoPath)
	}
	// 本地图被删：ScanDir 命中且重扫未读到新图时清空旧的 local: 路径。
	if err := db.SetItemImage("m-logo", "Logo", "local:"+dir+"/clearlogo.png"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertItem(withLogo("")); err != nil {
		t.Fatal(err)
	}
	got, _ = db.GetItem("m-logo")
	if got.LogoPath != "" {
		t.Fatalf("deleted local logo not cleared: %q", got.LogoPath)
	}
}

// 本地海报/单集剧照（local:）是权威来源，TMDB 刮削和剧照回填都不能覆盖；
// 手动上传/迁移使用的 SetItemImage 仍可直接改。
func TestLocalImageNotOverwrittenByScrape(t *testing.T) {
	db := newTestDB(t)
	lib, err := db.UpsertLibrary("剧集", "/strm", "tvshows")
	if err != nil {
		t.Fatal(err)
	}
	localPoster := "local:/strm/show/ep-thumb.jpg"
	if err := db.UpsertItem(&Item{
		ID: "e1", LibraryID: lib.ID, ParentID: lib.ID, Type: TypeEpisode,
		Name: "E1", ImagePath: localPoster,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertItem(&Item{
		ID: "e2", LibraryID: lib.ID, ParentID: lib.ID, Type: TypeEpisode,
		Name: "E2",
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.UpdateItemMetadata("e1", MetadataUpdate{ImagePath: "media:/strm/show/poster.jpg"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateEpisodeMetadataMany([]EpisodeMetadataUpdate{
		{ID: "e1", ImagePath: "tmdb:w185/still.jpg"},
		{ID: "e2", ImagePath: "tmdb:w185/still.jpg"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateItemImage("e1", "tmdb:w185/still.jpg"); err != nil {
		t.Fatal(err)
	}
	got, _ := db.GetItem("e1")
	if got.ImagePath != localPoster {
		t.Fatalf("local episode still overwritten: %q", got.ImagePath)
	}
	got2, _ := db.GetItem("e2")
	if got2.ImagePath != "tmdb:w185/still.jpg" {
		t.Fatalf("empty episode still not updated: %q", got2.ImagePath)
	}
	if err := db.SetItemImage("e1", "Primary", "images/uploaded.jpg"); err != nil {
		t.Fatal(err)
	}
	got, _ = db.GetItem("e1")
	if got.ImagePath != "images/uploaded.jpg" {
		t.Fatalf("manual upload blocked: %q", got.ImagePath)
	}
}
