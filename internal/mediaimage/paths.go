// Package mediaimage 定义图片存储路径的统一约定。
//
// items.image_path / backdrop_path / logo_path 支持四种来源：
//
//	local:<绝对路径>   媒体目录里自带的本地图片，原地读取，重扫/刮削都不覆盖
//	media:<绝对路径>   刮削写入媒体目录、与 Emby 共用的图片，原地读取，可被回填替换
//	tmdb:<size>/<path> 仅用于单集剧照的 TMDB 链接，不落盘，客户端请求时按需下载到缓存
//	images/<hash>.<ext> 历史遗留的数据目录缓存图，兼容读取
package mediaimage

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// 资源站整季目录：Show.S02.2021.Complete.1080p... 或 [Group] Show S01 [1080p]。
// 只认被分隔符包住的独立 Sxx，不能匹配 S02E01 里的 S02。
var (
	reSeasonTokenDir = regexp.MustCompile(`(?i)(?:^|[.\s_\-\[\]])S\d{1,2}(?:[.\s_\-\[\]]|$)`)
	// 标题目录（如「某剧 S01 (2020) {tmdb-1}」）不是季目录。
	reTitleYearDir = regexp.MustCompile(`\s*\(\d{4}\)\s*(?:\{tmdb(?:id)?-\d+\})?\s*$`)
)

const (
	LocalPrefix = "local:"
	MediaPrefix = "media:"
	TMDBPrefix  = "tmdb:"
)

// IsLocal 判断是否是媒体目录自带的本地图。
func IsLocal(rel string) bool { return strings.HasPrefix(rel, LocalPrefix) }

// IsMedia 判断是否是刮削写入媒体目录的共用图。
func IsMedia(rel string) bool { return strings.HasPrefix(rel, MediaPrefix) }

// IsTMDBLink 判断是否是按需下载的 TMDB 剧照链接。
func IsTMDBLink(rel string) bool { return strings.HasPrefix(rel, TMDBPrefix) }

// IsScraped 判断是否是刮削产生、可由回填任务替换的图片路径。
// 用户自带的 local: 图与面板上传的封面不算。
func IsScraped(rel string) bool {
	return IsMedia(rel) || IsTMDBLink(rel) || IsLegacyCache(rel)
}

// IsLegacyCache 判断是否是历史 data/images 缓存图（排除面板上传的命名）。
func IsLegacyCache(rel string) bool {
	if !strings.HasPrefix(rel, "images/") || strings.Contains(rel, "..") {
		return false
	}
	base := path.Base(rel)
	ext := path.Ext(base)
	if ext != ".jpg" && ext != ".png" {
		return false
	}
	name := strings.TrimSuffix(base, ext)
	if len(name) != 24 {
		return false
	}
	for _, c := range name {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// TMDBLink 把 TMDB 图片路径编码成不落盘的链接，如 tmdb:w780/abc123.jpg。
func TMDBLink(size, imagePath string) string {
	if imagePath == "" {
		return ""
	}
	return TMDBPrefix + size + "/" + strings.TrimPrefix(imagePath, "/")
}

// ParseTMDBLink 解析 tmdb:<size>/<path>，返回给 TMDB 图片服务用的 size 和 path。
func ParseTMDBLink(rel string) (size, imagePath string, ok bool) {
	if !IsTMDBLink(rel) {
		return "", "", false
	}
	rest := strings.TrimPrefix(rel, TMDBPrefix)
	i := strings.IndexByte(rest, '/')
	if i <= 0 || i == len(rest)-1 || strings.Contains(rest, "..") {
		return "", "", false
	}
	size, imagePath = rest[:i], "/"+rest[i+1:]
	if strings.ContainsAny(size, "/\\?&#") || strings.ContainsAny(imagePath, "?&#") {
		return "", "", false
	}
	return size, imagePath, true
}

// Encode 把媒体目录里的绝对路径编码成 media: 前缀的库内路径。
func Encode(full string) string {
	return MediaPrefix + filepath.ToSlash(full)
}

// FullPath 把 local:/media: 路径还原为绝对路径；其余返回空串。
func FullPath(rel string) string {
	if IsLocal(rel) {
		return filepath.Clean(filepath.FromSlash(strings.TrimPrefix(rel, LocalPrefix)))
	}
	if IsMedia(rel) {
		return filepath.Clean(filepath.FromSlash(strings.TrimPrefix(rel, MediaPrefix)))
	}
	return ""
}

// FileName 返回与 Emby 共用的媒体目录图片文件名。
func FileName(kind, ext, season string) string {
	if ext == "" {
		ext = ".jpg"
	}
	switch kind {
	case "poster":
		return "poster" + ext
	case "backdrop":
		return "fanart" + ext
	case "logo":
		return "clearlogo" + ext
	case "season":
		if season == "0" {
			return "season-specials-poster" + ext
		}
		return fmt.Sprintf("season%02d-poster%s", seasonNumber(season), ext)
	}
	return ""
}

func seasonNumber(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
		if n > 99 {
			return 0
		}
	}
	return n
}

// IsSeasonDirName 判断目录名是否是常见季目录。
// 扫描器、媒体目录推导、刮削图片落盘共用这一套规则，避免同一目录一处认季目录、
// 另一处认剧目录，把海报写错位置。
func IsSeasonDirName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	if lower == "specials" || lower == "special" || lower == "sp" ||
		strings.Contains(lower, "特别篇") || strings.Contains(lower, "特别节目") {
		return true
	}
	if strings.HasPrefix(lower, "season") {
		rest := strings.TrimSpace(strings.TrimPrefix(lower, "season"))
		if rest == "" || allDigits(rest) {
			return true
		}
	}
	// S01 / S1 这种写法：S 后面全是数字。
	if len(lower) > 1 && lower[0] == 's' && allDigits(lower[1:]) {
		return true
	}
	// 资源站整季目录名里带独立 Sxx（含 [Group] Show S01 [1080p] 这类方括号分隔）。
	// 标题目录（结尾带 (YYYY)）即使片名里含 Sxx 也不当季目录。
	if reSeasonTokenDir.MatchString(lower) && !reTitleYearDir.MatchString(lower) {
		return true
	}
	return strings.Contains(lower, "第") && strings.Contains(lower, "季")
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// SeriesRootDir 把季目录收敛到剧集根目录。
func SeriesRootDir(dir string) string {
	if IsSeasonDirName(filepath.Base(dir)) {
		return filepath.Dir(dir)
	}
	return dir
}
