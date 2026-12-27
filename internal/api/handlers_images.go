package api

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/image/draw"

	"lime/internal/mediaimage"
)

// stillCacheFetch 供测试替换，避免单测访问 TMDB。
var stillCacheFetch = func(h *Handler, ctx context.Context, rel string) (string, error) {
	if h.scraper == nil {
		return "", errors.New("scraper unavailable")
	}
	return h.scraper.DownloadStillToCache(ctx, rel)
}

// itemImage 提供海报/背景/Logo/单集剧照。
// 海报/背景/Logo 位于媒体目录（与 Emby 共用）或本地目录；单集剧照只存 TMDB 链接，
// 客户端请求时才按需下载到缓存目录。
func (h *Handler) itemImage(w http.ResponseWriter, r *http.Request) {
	it, err := h.db.GetItemImageInfo(r.PathValue("itemId"))
	if err != nil {
		// 合集（BoxSet）单独存在 boxsets 表，图片沿用第一个有图的成员。
		if bs, berr := h.db.GetBoxSet(r.PathValue("itemId")); berr == nil {
			if tok := parseAuth(r).Token; tok != "" {
				u, uerr := h.db.UserByToken(tok)
				if uerr != nil || !h.canAccessLibrary(u, bs.LibraryID) {
					writeError(w, http.StatusNotFound, "item not found")
					return
				}
			}
			var rel string
			switch strings.ToLower(r.PathValue("imageType")) {
			case "primary":
				rel = bs.ImagePath
			case "backdrop":
				rel = bs.BackdropPath
			}
			if rel == "" {
				writeError(w, http.StatusNotFound, "image not found")
				return
			}
			full, ok := h.resolveItemImage(r.Context(), rel)
			if !ok {
				writeError(w, http.StatusNotFound, "image not found")
				return
			}
			h.serveItemImageFile(w, r, full)
			return
		}
		// 库本身也有 ID，客户端会请求 /Items/{libraryId}/Images/Primary。
		if lib, lerr := h.db.GetLibrary(r.PathValue("itemId")); lerr == nil {
			h.serveLibraryImage(w, r, lib)
			return
		}
		// 演员不是 media item，用独立的 person_images 表兜底。
		if strings.EqualFold(r.PathValue("imageType"), "primary") {
			if p, perr := h.db.PersonImageByID(r.PathValue("itemId")); perr == nil {
				h.servePersonImageFile(w, r, p)
				return
			}
		}
		writeError(w, http.StatusNotFound, "item not found")
		return
	}

	// token 只查一次：同时校验库权限和家长分级，避免图片接口每个海报
	// 请求重复查 UserByToken / LibraryAccess。
	if tok := parseAuth(r).Token; tok != "" {
		u, uerr := h.db.UserByToken(tok)
		if uerr != nil || !h.canAccessLibrary(u, it.LibraryID) || !ratingAllowed(u, it) {
			writeError(w, http.StatusNotFound, "item not found")
			return
		}
	}

	imageType := strings.ToLower(r.PathValue("imageType"))
	var rel string
	switch imageType {
	case "primary":
		rel = it.ImagePath
	case "backdrop":
		rel = it.BackdropPath
	case "logo":
		rel = it.LogoPath
	default:
		writeError(w, http.StatusNotFound, "image not found")
		return
	}
	// 单集/季没自己的图时回退到剧集图：DTO 对缺少图片的单集也暴露剧集
	// ImageTags/BackdropImageTags，客户端请求单集图片地址必须能拿到图。
	if rel == "" && (it.Type == "Episode" || it.Type == "Season") &&
		(imageType == "primary" || imageType == "backdrop") {
		parentID := it.SeriesID
		if parentID == "" && it.Type == "Episode" && it.ParentID != "" {
			if season, serr := h.db.GetItemImageInfo(it.ParentID); serr == nil {
				parentID = season.SeriesID
				if parentID == "" {
					parentID = season.ParentID
				}
			}
		}
		if parentID == "" && it.Type == "Season" {
			parentID = it.ParentID
		}
		if parentID != "" {
			if parent, perr := h.db.GetItemImageInfo(parentID); perr == nil {
				if imageType == "primary" {
					rel = parent.ImagePath
				} else {
					rel = parent.BackdropPath
				}
			}
		}
	}
	if rel == "" {
		writeError(w, http.StatusNotFound, "image not found")
		return
	}

	full, ok := h.resolveItemImage(r.Context(), rel)
	if !ok {
		writeError(w, http.StatusNotFound, "image not found")
		return
	}
	h.serveItemImageFile(w, r, full)
}

// resolveItemImage 把 items 里的图片字段解析成真实文件路径，支持四种来源：
//
//	local:/abs/path      媒体目录里自带的本地海报，原地读取不复制
//	media:/abs/path      刮削写入媒体目录、与 Emby 共用的图片
//	tmdb:<size>/<path>   单集剧照链接，按需下载到 image-cache/stills
//	images/<hash>.jpg    历史遗留的 data/images 缓存图（相对 DataDir）
func (h *Handler) resolveItemImage(ctx context.Context, rel string) (string, bool) {
	if mediaimage.IsTMDBLink(rel) {
		full, err := stillCacheFetch(h, ctx, rel)
		if err != nil {
			h.log.Warn("fetch tmdb still failed", "rel", rel, "err", err)
			return "", false
		}
		if st, err := os.Stat(full); err == nil && st.Mode().IsRegular() {
			return full, true
		}
		return "", false
	}
	return h.resolveItemImagePath(rel)
}

// resolveItemImagePath 解析本地或数据目录中的图片，不触发按需下载。
func (h *Handler) resolveItemImagePath(rel string) (string, bool) {
	if mediaimage.IsLocal(rel) || mediaimage.IsMedia(rel) {
		full := mediaimage.FullPath(rel)
		if !h.localMediaImageAllowed(full) {
			return "", false
		}
		st, err := os.Stat(full)
		if err != nil || !st.Mode().IsRegular() {
			return "", false
		}
		return full, true
	}

	absData, err := filepath.Abs(h.cfg.DataDir)
	if err != nil {
		return "", false
	}
	full := filepath.Join(absData, filepath.FromSlash(rel))
	// 防目录穿越：拼出来的路径必须还在 data 目录下
	if !strings.HasPrefix(full, absData+string(os.PathSeparator)) {
		return "", false
	}
	return full, true
}

// localMediaImageAllowed 只允许读取媒体库根目录下的文件，防止 local:/media: 路径穿越。
func (h *Handler) localMediaImageAllowed(full string) bool {
	if !filepath.IsAbs(full) {
		return false
	}
	roots := h.cfg.LibraryRoots
	if len(roots) == 0 {
		libs, err := h.db.ListLibraries()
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

func (h *Handler) serveItemImageFile(w http.ResponseWriter, r *http.Request, full string) {
	w.Header().Set("Cache-Control", "public, max-age=604800")
	// logo 是带透明通道的 PNG/SVG，缩放缓存会转成 JPEG 丢 alpha，直接发原图。
	if strings.EqualFold(r.PathValue("imageType"), "logo") {
		http.ServeFile(w, r, full)
		return
	}
	// 动图缩放后只剩第一帧，直接发原文件。
	if strings.EqualFold(filepath.Ext(full), ".gif") {
		http.ServeFile(w, r, full)
		return
	}
	maxW := atoiDefault(r.URL.Query().Get("maxWidth"), 0)
	maxH := atoiDefault(r.URL.Query().Get("maxHeight"), 0)
	if maxW > 0 || maxH > 0 {
		h.serveScaledImage(w, r, full, maxW, maxH)
		return
	}
	http.ServeFile(w, r, full)
}

// 缩放结果的并发控制：同一缓存键只让一个请求解码（singleflight），
// 同时最多 4 个解码任务，避免冷缓存时整页海报并发解码占满 CPU。
var (
	scaleSlots = make(chan struct{}, scaleSlotLimit())
	scaleCalls sync.Map // cachePath -> *scaleCall
)

// scaleSlotLimit 解码并发槽位：CPU 核数 + 2（夹在 4–8），兼顾解码和
// 冷缓存读盘等待；以前固定 4，整页海报冷加载时后面的请求排队 5 秒以上。
func scaleSlotLimit() int {
	n := runtime.NumCPU() + 2
	if n < 4 {
		n = 4
	}
	if n > 8 {
		n = 8
	}
	return n
}

type scaleCall struct{ done chan struct{} }

func serveScaledCache(w http.ResponseWriter, r *http.Request, path string) bool {
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		w.Header().Set("Content-Type", "image/jpeg")
		http.ServeFile(w, r, path)
		return true
	}
	return false
}

// serveScaledImage 按客户端请求的 maxWidth/maxHeight 等比缩放并缓存。
// Jellyfin 客户端普遍会带这两个参数，原图动辄几 MB，手机上加载很慢。
func (h *Handler) serveScaledImage(w http.ResponseWriter, r *http.Request, full string, maxW, maxH int) {
	if maxW <= 0 {
		maxW = 4096
	}
	if maxH <= 0 {
		maxH = 4096
	}
	if maxW > 4096 {
		maxW = 4096
	}
	if maxH > 4096 {
		maxH = 4096
	}

	cacheDir := filepath.Join(h.cfg.DataDir, "image-cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		http.ServeFile(w, r, full)
		return
	}
	// 缓存键带上源文件 mtime/size：本地海报被替换后路径不变，
	// 只用路径做键会一直命中旧图。
	cacheKey := fmt.Sprintf("%s|%d|%d", full, maxW, maxH)
	if st, err := os.Stat(full); err == nil {
		cacheKey = fmt.Sprintf("%s|%d|%d|%d|%d", full, maxW, maxH, st.ModTime().UnixNano(), st.Size())
	}
	sum := sha1.Sum([]byte(cacheKey))
	cachePath := filepath.Join(cacheDir, hex.EncodeToString(sum[:])+".jpg")
	if serveScaledCache(w, r, cachePath) {
		return
	}

	// 列表首屏会并发请求同一张图（不同列表、返回重进）；同一缓存键只解码一次。
	// 再用信号量限制并发，避免冷缓存时几十张大图同时解码把 NAS CPU 打满。
	// follower 等前一个请求结束后要重新竞争 leader，不能绕过信号量直接解码。
	for attempt := 0; attempt < 3; attempt++ {
		if serveScaledCache(w, r, cachePath) {
			return
		}
		call := &scaleCall{done: make(chan struct{})}
		if prev, loaded := scaleCalls.LoadOrStore(cachePath, call); loaded {
			select {
			case <-prev.(*scaleCall).done:
			case <-r.Context().Done():
				return
			}
			continue
		}
		select {
		case scaleSlots <- struct{}{}:
		case <-r.Context().Done():
			scaleCalls.Delete(cachePath)
			close(call.done)
			return
		}
		if serveScaledCache(w, r, cachePath) {
			<-scaleSlots
			scaleCalls.Delete(cachePath)
			close(call.done)
			return
		}
		defer func() {
			scaleCalls.Delete(cachePath)
			close(call.done)
			<-scaleSlots
		}()

		f, err := os.Open(full)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		// 先只读图片头：原图没超过请求尺寸时直接发原文件，省掉整张解码+重编码。
		if cfg, _, cerr := image.DecodeConfig(f); cerr == nil &&
			cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= maxW && cfg.Height <= maxH {
			_ = f.Close()
			http.ServeFile(w, r, full)
			return
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			_ = f.Close()
			http.ServeFile(w, r, full)
			return
		}
		img, _, err := image.Decode(f)
		_ = f.Close()
		if err != nil {
			// 解码不了就退回原图，不影响客户端。
			http.ServeFile(w, r, full)
			return
		}

		b := img.Bounds()
		srcW, srcH := b.Dx(), b.Dy()
		if srcW <= 0 || srcH <= 0 {
			http.ServeFile(w, r, full)
			return
		}
		scale := math.Min(float64(maxW)/float64(srcW), float64(maxH)/float64(srcH))
		if scale >= 1 {
			http.ServeFile(w, r, full)
			return
		}
		dstW := int(float64(srcW) * scale)
		dstH := int(float64(srcH) * scale)
		if dstW < 1 {
			dstW = 1
		}
		if dstH < 1 {
			dstH = 1
		}
		dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)

		tmp, err := os.CreateTemp(cacheDir, "img-*.jpg")
		if err != nil {
			http.ServeFile(w, r, full)
			return
		}
		tmpName := tmp.Name()
		if err := jpeg.Encode(tmp, dst, &jpeg.Options{Quality: 85}); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			http.ServeFile(w, r, full)
			return
		}
		_ = tmp.Close()
		if err := os.Rename(tmpName, cachePath); err != nil {
			_ = os.Remove(tmpName)
			http.ServeFile(w, r, full)
			return
		}

		w.Header().Set("Content-Type", "image/jpeg")
		http.ServeFile(w, r, cachePath)
		return
	}
	http.ServeFile(w, r, full)
}
