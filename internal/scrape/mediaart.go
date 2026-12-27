package scrape

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"lime/internal/mediaimage"
	"lime/internal/store"
)

// downloadMediaImage 把 TMDB 图片写入媒体目录，返回 media: 前缀的库内路径。
// 文件名与 Emby 共用：poster.jpg / fanart.jpg / seasonNN-poster.jpg / clearlogo.png。
// 媒体目录不存在或不可写时返回空串，不再回退到 data/images 缓存。
func (s *Scraper) downloadMediaImage(ctx context.Context, it *store.Item, kind, tmdbPath, size, season string) string {
	if tmdbPath == "" || it == nil {
		return ""
	}
	dir, ok := s.db.MediaDirForItem(it)
	if !ok || !s.mediaDirAllowed(dir) {
		s.log.Warn("media dir unavailable for artwork", "item", it.ID, "type", it.Type, "dir", dir)
		return ""
	}
	name := mediaimage.FileName(kind, imageExtForTMDB(tmdbPath), season)
	if name == "" {
		return ""
	}
	full := filepath.Join(dir, name)
	if err := s.tmdb().DownloadImageTo(ctx, tmdbPath, size, full); err != nil {
		s.log.Warn("download media artwork failed", "item", it.ID, "path", full, "err", err)
		return ""
	}
	// 替换扩展名后清掉同基础名的其他格式，避免 Emby 读到旧图或目录里残留两份。
	base := strings.TrimSuffix(name, filepath.Ext(name))
	for _, ext := range []string{".jpg", ".png", ".svg", ".webp"} {
		if ext == filepath.Ext(name) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, base+ext))
	}
	return mediaimage.Encode(full)
}

func imageExtForTMDB(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".png", ".svg":
		return ext
	}
	return ".jpg"
}

// mediaDirAllowed 只允许写入媒体库根目录下的文件，防止推导出的路径越界。
func (s *Scraper) mediaDirAllowed(dir string) bool {
	full := filepath.Clean(dir)
	if !filepath.IsAbs(full) {
		return false
	}
	roots := s.cfg.LibraryRoots
	if len(roots) == 0 {
		libs, err := s.db.ListLibraries()
		if err != nil {
			return false
		}
		for _, l := range libs {
			if len(l.Paths) > 0 {
				roots = append(roots, l.Paths...)
			} else {
				roots = append(roots, l.Path)
			}
		}
	}
	for _, root := range roots {
		r := filepath.Clean(root)
		if r == "" || r == "." {
			continue
		}
		if full == r || strings.HasPrefix(full, r+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

// removeOldMediaImage 删除已不被引用、且由刮削写入媒体目录的旧图。
// 用户自带的 local: 图永远不会删；旧路径与新路径相同（覆盖同名文件）时也无需删。
func (s *Scraper) removeOldMediaImage(oldPath, current string, countRefs func(string) (int, error)) {
	if !mediaimage.IsMedia(oldPath) || oldPath == current {
		return
	}
	n, err := countRefs(oldPath)
	if err != nil || n > 0 {
		return
	}
	full := mediaimage.FullPath(oldPath)
	if full == "" || !s.mediaDirAllowed(filepath.Dir(full)) {
		return
	}
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		s.log.Warn("remove old media artwork failed", "path", full, "err", err)
	}
}
