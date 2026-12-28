package store

import (
	"errors"
	"os"
	"path/filepath"

	"lime/internal/mediaimage"
)

// ImageRef 是一条图片路径的数据库引用，用于存量图片迁移。
type ImageRef struct {
	ItemID string
	Column string // image_path / backdrop_path / logo_path
	Path   string
}

// ItemSourceDir 返回条目自身片源文件所在目录。
func (d *DB) ItemSourceDir(itemID string) (string, bool) {
	var sp string
	err := d.QueryRow(`SELECT strm_path FROM media_sources
		WHERE item_id = ? AND strm_path <> '' ORDER BY strm_path LIMIT 1`, itemID).Scan(&sp)
	if err != nil || sp == "" {
		return "", false
	}
	return filepath.Dir(filepath.FromSlash(sp)), true
}

// SeriesMediaDir 推导剧集根目录：优先从单集路径向上找 tvshow.nfo，
// 找不到再按标准季目录名收敛；兼容没有 nfo 的中文/混排目录。
func (d *DB) SeriesMediaDir(seriesID string) (string, bool) {
	var sp string
	err := d.QueryRow(`SELECT ms.strm_path FROM items e
		JOIN media_sources ms ON ms.item_id = e.id
		WHERE e.series_id = ? AND ms.strm_path <> ''
		ORDER BY ms.strm_path LIMIT 1`, seriesID).Scan(&sp)
	if err == nil && sp != "" {
		dir := filepath.Dir(filepath.FromSlash(sp))
		if root := findTVShowRoot(dir); root != "" {
			return root, true
		}
		root := mediaimage.SeriesRootDir(dir)
		if root != "" {
			return root, true
		}
		return dir, true
	}
	// 没有片源路径时，用剧集已有的本地图片所在目录兜底。
	var imagePath string
	if err := d.QueryRow(`SELECT image_path FROM items WHERE id = ?`, seriesID).Scan(&imagePath); err == nil {
		if full := mediaimage.FullPath(imagePath); full != "" {
			return filepath.Dir(full), true
		}
	}
	return "", false
}

func findTVShowRoot(dir string) string {
	cur := filepath.Clean(dir)
	for i := 0; i < 6 && cur != "" && cur != "." && cur != string(os.PathSeparator); i++ {
		if st, err := os.Stat(filepath.Join(cur, "tvshow.nfo")); err == nil && st.Mode().IsRegular() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return ""
}

// MediaDirForItem 返回条目应在哪个媒体目录写入共用图片。
// 单集不使用媒体目录图（剧照只保留 TMDB 链接），返回所属剧集根目录。
func (d *DB) MediaDirForItem(it *Item) (string, bool) {
	switch it.Type {
	case TypeMovie:
		return d.ItemSourceDir(it.ID)
	case TypeEpisode:
		if it.SeriesID != "" {
			return d.SeriesMediaDir(it.SeriesID)
		}
		if it.ParentID != "" {
			return d.SeriesMediaDir(it.ParentID)
		}
		return "", false
	case TypeSeason:
		// 季海报（seasonNN-poster.jpg）与剧集海报同放剧目录，与 Emby 一致；
		// 扫描器的本地季海报也只从剧集根目录读取，放季目录会读不到。
		if it.ParentID != "" {
			return d.SeriesMediaDir(it.ParentID)
		}
		if it.SeriesID != "" {
			return d.SeriesMediaDir(it.SeriesID)
		}
		return "", false
	case TypeSeries:
		return d.SeriesMediaDir(it.ID)
	}
	return "", false
}

// SeriesMediaImageRefs 返回剧集/季条目上指向媒体目录的图片引用，
// 供启动时把历史落在季目录里的剧集海报/背景/季海报搬到剧集根目录。
func (d *DB) SeriesMediaImageRefs() ([]ImageRef, error) {
	rows, err := d.Query(`SELECT id, 'image_path', image_path FROM items
		WHERE type IN ('Series', 'Season') AND image_path LIKE 'media:%'
		UNION ALL
		SELECT id, 'backdrop_path', backdrop_path FROM items
		WHERE type IN ('Series', 'Season') AND backdrop_path LIKE 'media:%'
		UNION ALL
		SELECT id, 'logo_path', logo_path FROM items
		WHERE type IN ('Series', 'Season') AND logo_path LIKE 'media:%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImageRef
	for rows.Next() {
		var ref ImageRef
		if err := rows.Scan(&ref.ItemID, &ref.Column, &ref.Path); err != nil {
			return nil, err
		}
		if mediaimage.IsMedia(ref.Path) {
			out = append(out, ref)
		}
	}
	return out, rows.Err()
}

// MediaImageRefsByPath 返回三个图片字段中仍引用 rel 的所有条目字段，
// 供搬迁季目录图片时同步更新单集等连带引用，并安全清理旧文件。
func (d *DB) MediaImageRefsByPath(rel string) ([]ImageRef, error) {
	rows, err := d.Query(`SELECT id, 'image_path', image_path FROM items WHERE image_path = ?
		UNION ALL SELECT id, 'backdrop_path', backdrop_path FROM items WHERE backdrop_path = ?
		UNION ALL SELECT id, 'logo_path', logo_path FROM items WHERE logo_path = ?`, rel, rel, rel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImageRef
	for rows.Next() {
		var ref ImageRef
		if err := rows.Scan(&ref.ItemID, &ref.Column, &ref.Path); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// LegacyImageRefs 返回所有仍指向 data/images 的条目字段，供启动时一次性迁移。
func (d *DB) LegacyImageRefs() ([]ImageRef, error) {
	rows, err := d.Query(`SELECT id, 'image_path', image_path FROM items WHERE image_path LIKE 'images/%'
		UNION ALL SELECT id, 'backdrop_path', backdrop_path FROM items WHERE backdrop_path LIKE 'images/%'
		UNION ALL SELECT id, 'logo_path', logo_path FROM items WHERE logo_path LIKE 'images/%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImageRef
	for rows.Next() {
		var ref ImageRef
		if err := rows.Scan(&ref.ItemID, &ref.Column, &ref.Path); err != nil {
			return nil, err
		}
		if !mediaimage.IsLegacyCache(ref.Path) {
			continue
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// SetItemImageColumn 按白名单字段名更新单条图片路径，供存量图片迁移使用。
func (d *DB) SetItemImageColumn(id, column, rel string) error {
	switch column {
	case "image_path", "backdrop_path", "logo_path":
	default:
		return errors.New("invalid image column")
	}
	_, err := d.Exec(`UPDATE items SET `+column+` = ? WHERE id = ?`, rel, id)
	return err
}
