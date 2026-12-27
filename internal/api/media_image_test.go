package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lime/internal/config"
	"lime/internal/mediaimage"
	"lime/internal/store"
)

func TestMediaDirAndOnDemandStillImages(t *testing.T) {
	root := t.TempDir()
	env := newTestEnvWithConfig(t, func(c *config.Config) {
		c.LibraryRoots = []string{root}
	})
	lib, err := env.db.UpsertLibrary("电影", root, "movies")
	if err != nil {
		t.Fatal(err)
	}
	poster := filepath.Join(root, "poster.jpg")
	if err := os.WriteFile(poster, []byte("POSTER"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := env.db.UpsertItem(&store.Item{
		ID: "m1", LibraryID: lib.ID, Type: store.TypeMovie, Name: "电影",
		ImagePath: mediaimage.Encode(poster),
	}); err != nil {
		t.Fatal(err)
	}

	rr := httptest.NewRecorder()
	env.handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/Items/m1/Images/Primary", nil))
	if rr.Code != http.StatusOK || rr.Body.String() != "POSTER" {
		t.Fatalf("media: primary = %d %q", rr.Code, rr.Body.String())
	}

	// 文件被 Emby/用户替换后 imageTag 应随之变化。
	tag1 := imageTag(mediaimage.Encode(poster))
	if err := os.WriteFile(poster, []byte("POSTER2"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(poster, future, future); err != nil {
		t.Fatal(err)
	}
	imageTagCache.Lock()
	imageTagCache.entries = nil
	imageTagCache.Unlock()
	if tag2 := imageTag(mediaimage.Encode(poster)); tag1 == tag2 || tag2 == "" {
		t.Fatalf("imageTag did not change after file replacement: %q -> %q", tag1, tag2)
	}

	// 剧照只存 tmdb: 链接，客户端请求时才由缓存提供。
	cacheFile := filepath.Join(env.cfg.DataDir, "image-cache", "stills", "cached.jpg")
	if err := os.MkdirAll(filepath.Dir(cacheFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cacheFile, []byte("STILL"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := stillCacheFetch
	stillCacheFetch = func(*Handler, context.Context, string) (string, error) { return cacheFile, nil }
	t.Cleanup(func() { stillCacheFetch = orig })

	link := mediaimage.TMDBLink("w185", "/still.jpg")
	if err := env.db.UpsertItem(&store.Item{
		ID: "e1", LibraryID: lib.ID, ParentID: "s1", Type: store.TypeEpisode,
		Name: "第 1 集", SeriesID: "s1", ImagePath: link,
	}); err != nil {
		t.Fatal(err)
	}
	rr = httptest.NewRecorder()
	env.handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/Items/e1/Images/Primary", nil))
	if rr.Code != http.StatusOK || rr.Body.String() != "STILL" {
		t.Fatalf("tmdb: still = %d %q", rr.Code, rr.Body.String())
	}
	if tag := imageTag(link); tag == "" {
		t.Fatal("tmdb link should still produce an image tag")
	}
}

// 客户端浏览集列表时拿到单集 ImageTags.Primary，随后按 tag 请求图片，
// 服务端此时才把 tmdb: 链接下载到剧照缓存目录。
func TestEpisodeListTriggersOnDemandStillDownload(t *testing.T) {
	root := t.TempDir()
	env := newTestEnvWithConfig(t, func(c *config.Config) {
		c.LibraryRoots = []string{root}
	})
	lib, err := env.db.UpsertLibrary("剧集", root, "tvshows")
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := store.HashPassword("pw")
	admin, err := env.db.CreateUser("admin", hash, true)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := env.db.CreateToken(admin.ID, "admin-dev")
	if err != nil {
		t.Fatal(err)
	}
	link := mediaimage.TMDBLink("w185", "/still.jpg")
	for _, it := range []*store.Item{
		{ID: "s1", LibraryID: lib.ID, ParentID: lib.ID, Type: store.TypeSeries, Name: "剧集"},
		{ID: "se1", LibraryID: lib.ID, ParentID: "s1", SeriesID: "s1", Type: store.TypeSeason, Name: "第 1 季", IndexNumber: 1},
		{ID: "e1", LibraryID: lib.ID, ParentID: "se1", SeriesID: "s1", SeasonID: "se1",
			Type: store.TypeEpisode, Name: "第 1 集", ParentIndexNumber: 1, IndexNumber: 1, ImagePath: link},
	} {
		if err := env.db.UpsertItem(it); err != nil {
			t.Fatal(err)
		}
	}

	cacheFile := filepath.Join(env.cfg.DataDir, "image-cache", "stills", "cached.jpg")
	if err := os.MkdirAll(filepath.Dir(cacheFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cacheFile, []byte("STILL"), 0o644); err != nil {
		t.Fatal(err)
	}
	calls := 0
	orig := stillCacheFetch
	stillCacheFetch = func(_ *Handler, _ context.Context, rel string) (string, error) {
		calls++
		if rel != link {
			t.Fatalf("still link = %q, want %q", rel, link)
		}
		return cacheFile, nil
	}
	t.Cleanup(func() { stillCacheFetch = orig })

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet,
		"/Items?ParentId=se1&IncludeItemTypes=Episode", nil)
	req.Header.Set("X-Emby-Token", tok)
	env.handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("episode list = %d %s", rr.Code, rr.Body.String())
	}
	var list struct {
		Items []struct {
			ID        string            `json:"Id"`
			ImageTags map[string]string `json:"ImageTags"`
		} `json:"Items"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].ID != "e1" {
		t.Fatalf("episode list = %+v", list.Items)
	}
	tag := list.Items[0].ImageTags["Primary"]
	if tag == "" {
		t.Fatal("episode list should expose Primary image tag for tmdb still link")
	}
	if calls != 0 {
		t.Fatalf("listing episodes should not download stills, calls = %d", calls)
	}

	rr = httptest.NewRecorder()
	env.handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet,
		"/Items/e1/Images/Primary?tag="+tag, nil))
	if rr.Code != http.StatusOK || rr.Body.String() != "STILL" {
		t.Fatalf("episode still = %d %q", rr.Code, rr.Body.String())
	}
	if calls != 1 {
		t.Fatalf("still download calls = %d, want 1", calls)
	}
}
