package scrape

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"lime/internal/store"
)

// setupMediaLibrary 给测试库配置可写的媒体根目录与片源路径，
// 让刮削结果能写到媒体目录（与 Emby 共用）。
func setupMediaLibrary(t *testing.T, db *store.DB, dataDir, itemID string) string {
	t.Helper()
	root := filepath.Join(dataDir, "strm")
	dir := filepath.Join(root, "电影")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE libraries SET path = ? WHERE id = 'lib'`, root); err != nil {
		t.Fatal(err)
	}
	strm := filepath.ToSlash(filepath.Join(dir, "movie.strm"))
	if _, err := db.Exec(`INSERT INTO media_sources (id, item_id, strm_path, url, updated_at)
		VALUES (?, ?, ?, 'http://example.invalid', ?)`, itemID+"-src", itemID, strm, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	return dir
}
