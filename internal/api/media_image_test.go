package api

import (
	"context"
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
