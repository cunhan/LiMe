package scrape

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"lime/internal/mediaimage"
	"lime/internal/tmdb"
)

// DownloadStillToCache 按需把 tmdb: 剧照链接下载到 image-cache/stills，
// 返回本地文件路径。已缓存时直接复用；同一链接并发只下载一次。
// 缓存文件属于可再生缓存，会被面板「清理无引用图片和缓存」自动回收。
func (s *Scraper) DownloadStillToCache(ctx context.Context, rel string) (string, error) {
	size, imagePath, ok := mediaimage.ParseTMDBLink(rel)
	if !ok {
		return "", errors.New("invalid tmdb still link")
	}
	name := tmdb.ImageName(size+imagePath, tmdb.ImageExt(imagePath))
	full := filepath.Join(s.cfg.DataDir, "image-cache", "stills", name)
	if st, err := os.Stat(full); err == nil && st.Size() > 0 {
		return full, nil
	}

	for attempt := 0; attempt < 2; attempt++ {
		if st, err := os.Stat(full); err == nil && st.Size() > 0 {
			return full, nil
		}
		call := &stillCall{done: make(chan struct{})}
		if prev, loaded := stillDownloads.LoadOrStore(full, call); loaded {
			select {
			case <-prev.(*stillCall).done:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			continue
		}
		call.err = s.tmdb().DownloadImageTo(ctx, imagePath, size, full)
		stillDownloads.Delete(full)
		close(call.done)
		if call.err != nil {
			return "", call.err
		}
		return full, nil
	}
	if st, err := os.Stat(full); err == nil && st.Size() > 0 {
		return full, nil
	}
	return "", errors.New("still download failed")
}

type stillCall struct {
	done chan struct{}
	err  error
}

var stillDownloads sync.Map // full path -> *stillCall
