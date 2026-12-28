package scrape

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"lime/internal/mediaimage"
	"lime/internal/store"
)

// MigrateLegacyImages 启动时一次性把历史图片迁移到最终存储位置：
// 先前落在季目录里的剧集海报/背景/季海报搬到剧集根目录（与 Emby 及扫描器一致）；
// data/images 缓存图复制为与 Emby 共用的文件名并改库路径为 media:；
// 单集剧照查 TMDB 转为 tmdb: 按需链接，不再占用磁盘。
// 迁移幂等，失败条目保留旧引用，不删除任何源文件；全部成功后才清理无引用旧缓存。
func (s *Scraper) MigrateLegacyImages(ctx context.Context) error {
	if err := s.relocateSeriesMediaImages(ctx); err != nil {
		return err
	}
	refs, err := s.db.LegacyImageRefs()
	if err != nil || len(refs) == 0 {
		return err
	}
	s.log.Info("migrate legacy images start", "refs", len(refs))

	items := make(map[string]*store.Item, 64)
	dirs := make(map[string]string, 64)
	for _, ref := range refs {
		if _, ok := items[ref.ItemID]; ok {
			continue
		}
		it, err := s.db.GetItem(ref.ItemID)
		if err != nil {
			continue
		}
		items[ref.ItemID] = it
		if dir, ok := s.db.MediaDirForItem(it); ok && s.mediaDirAllowed(dir) {
			dirs[ref.ItemID] = dir
		}
	}

	// 单集历史剧照反查 TMDB StillPath，转成按需链接。
	var episodes []*store.Item
	for _, ref := range refs {
		if ref.Column != "image_path" {
			continue
		}
		if it := items[ref.ItemID]; it != nil && it.Type == store.TypeEpisode {
			episodes = append(episodes, it)
		}
	}
	stillLinks := s.resolveStillLinks(ctx, episodes)

	migrated, linked, failed := 0, 0, 0
	for _, ref := range refs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		it := items[ref.ItemID]
		if it == nil {
			failed++
			continue
		}
		if ref.Column == "image_path" && it.Type == store.TypeEpisode {
			// 拿不到剧照链接时清空，由单集回退到剧集海报，不再引用旧缓存。
			link := stillLinks[it.ID]
			if err := s.db.SetItemImageColumn(it.ID, ref.Column, link); err != nil {
				failed++
				continue
			}
			linked++
			continue
		}
		dir := dirs[it.ID]
		if dir == "" {
			failed++
			continue
		}
		kind, season := kindForColumn(it, ref.Column)
		src := filepath.Join(s.cfg.DataDir, filepath.FromSlash(ref.Path))
		name := mediaimage.FileName(kind, extOf(src), season)
		if name == "" {
			failed++
			continue
		}
		dest := filepath.Join(dir, name)
		if err := copyFileAtomic(src, dest); err != nil {
			s.log.Warn("copy legacy image failed", "item", it.ID, "src", src, "dest", dest, "err", err)
			failed++
			continue
		}
		if err := s.db.SetItemImageColumn(it.ID, ref.Column, mediaimage.Encode(dest)); err != nil {
			failed++
			continue
		}
		migrated++
	}
	s.log.Info("migrate legacy images done", "migrated", migrated, "stills_linked", linked, "failed", failed)

	if failed == 0 && ctx.Err() == nil {
		if res, err := s.CleanupStorage(); err != nil {
			s.log.Warn("cleanup legacy image cache failed", "err", err)
		} else {
			s.log.Info("legacy image cache cleaned", "removed", res.RemovedFiles, "bytes", res.RemovedBytes)
		}
	}
	return nil
}

// relocateSeriesMediaImages 把历史上写进季目录的剧集/季图片搬回剧集根目录。
// 包含剧集海报/背景/Logo 与季海报：与 Emby 存放规则一致，也让扫描器能从
// 剧目录读到同名本地图。按旧文件批量重定位所有引用（含套用季目录 fanart.jpg
// 的单集背景），避免出现悬空引用。幂等：目标目录相同跳过；目标文件已存在不覆盖。
func (s *Scraper) relocateSeriesMediaImages(ctx context.Context) error {
	refs, err := s.db.SeriesMediaImageRefs()
	if err != nil || len(refs) == 0 {
		return err
	}
	type relocation struct{ src, dest string }
	seen := make(map[string]bool, len(refs))
	items := make(map[string]*store.Item, 128)
	dirs := make(map[string]string, 128)
	var plan []relocation
	for _, ref := range refs {
		full := mediaimage.FullPath(ref.Path)
		if full == "" {
			continue
		}
		it, ok := items[ref.ItemID]
		if !ok {
			var err error
			it, err = s.db.GetItem(ref.ItemID)
			if err != nil {
				items[ref.ItemID] = nil
				continue
			}
			items[ref.ItemID] = it
		}
		if it == nil {
			continue
		}
		seriesID := it.ID
		if it.Type == store.TypeSeason {
			seriesID = it.ParentID
			if seriesID == "" {
				seriesID = it.SeriesID
			}
		}
		dir, cached := dirs[seriesID]
		if !cached {
			var ok bool
			dir, ok = s.db.SeriesMediaDir(seriesID)
			if !ok || !s.mediaDirAllowed(dir) {
				dir = ""
			}
			dirs[seriesID] = dir
		}
		if dir == "" {
			continue
		}
		if filepath.Clean(filepath.Dir(full)) == filepath.Clean(dir) {
			continue
		}
		dest := filepath.Join(dir, filepath.Base(full))
		key := full + "\x00" + dest
		if seen[key] {
			continue
		}
		seen[key] = true
		plan = append(plan, relocation{full, dest})
	}
	moved, failed := 0, 0
	for _, p := range plan {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, serr := os.Stat(p.dest); serr != nil {
			if err := copyFileAtomic(p.src, p.dest); err != nil {
				s.log.Warn("relocate series image failed", "src", p.src, "dest", p.dest, "err", err)
				failed++
				continue
			}
		}
		allRefs, err := s.db.MediaImageRefsByPath(mediaimage.Encode(p.src))
		if err != nil {
			failed++
			continue
		}
		updateOK := true
		for _, ref := range allRefs {
			if err := s.db.SetItemImageColumn(ref.ItemID, ref.Column, mediaimage.Encode(p.dest)); err != nil {
				failed++
				updateOK = false
				break
			}
		}
		if updateOK {
			if remain, err := s.db.MediaImageRefsByPath(mediaimage.Encode(p.src)); err == nil && len(remain) == 0 {
				_ = os.Remove(p.src)
			}
		}
		moved++
	}
	if moved > 0 || failed > 0 {
		s.log.Info("relocate series media images done", "moved", moved, "failed", failed)
	}
	return nil
}

// resolveStillLinks 按 (tmdbID, season) 缓存季详情，把单集历史剧照映射到 TMDB 链接。
func (s *Scraper) resolveStillLinks(ctx context.Context, episodes []*store.Item) map[string]string {
	out := make(map[string]string, len(episodes))
	client := s.tmdb()
	if client == nil || !client.Enabled() || len(episodes) == 0 {
		return out
	}
	type seasonKey struct {
		tmdbID string
		season int
	}
	cache := make(map[seasonKey]map[int]string)
	for _, ep := range episodes {
		if ctx.Err() != nil {
			break
		}
		series, err := s.db.GetItem(ep.SeriesID)
		if err != nil || series.TmdbID == "" {
			continue
		}
		season := ep.ParentIndexNumber
		if season < 0 {
			season = 0
		}
		key := seasonKey{series.TmdbID, season}
		stills, ok := cache[key]
		if !ok {
			stills = make(map[int]string)
			sd, err := client.SeasonDetail(ctx, series.TmdbID, season)
			if err != nil {
				s.log.Warn("migrate stills: season detail failed", "tmdb", series.TmdbID, "season", season, "err", err)
			} else {
				for _, e := range sd.Episodes {
					if e.StillPath != "" {
						stills[e.EpisodeNumber] = e.StillPath
					}
				}
			}
			cache[key] = stills
			s.pace()
		}
		if p := stills[ep.IndexNumber]; p != "" {
			out[ep.ID] = mediaimage.TMDBLink(s.StillSize(), p)
		}
	}
	return out
}

func kindForColumn(it *store.Item, column string) (kind, season string) {
	switch column {
	case "backdrop_path":
		return "backdrop", ""
	case "logo_path":
		return "logo", ""
	default:
		if it.Type == store.TypeSeason {
			return "season", strconv.Itoa(it.IndexNumber)
		}
		return "poster", ""
	}
}

func extOf(src string) string {
	ext := strings.ToLower(filepath.Ext(src))
	switch ext {
	case ".png", ".svg", ".webp":
		return ext
	}
	return ".jpg"
}

func copyFileAtomic(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".art-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, io.LimitReader(in, 20<<20)); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Remove(dest); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(tmpName, dest)
}
