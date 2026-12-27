package library

import (
	"fmt"
	"strconv"

	"lime/internal/nfo"
)

// 本地剧集元数据缓存。一次扫描里同一季的每一集都会查同一个 tvshow.nfo、
// season.nfo 和同一组剧集海报；逐集 os.Stat + ReadFile + XML 解析在本地元数据库上
// 会把扫描时间成倍放大。缓存只按「剧集根目录 / 季目录」存（几千条），每轮扫描 /
// 每次精准刷新开始时重置，保证能读到新写入的 NFO。
//
// 并发：12 个解析 worker 同时读。读命中直接返回；未命中时多个 worker
// 可能重复解析同一个文件，最后写入结果一致，不做 singleflight。

func (s *Scanner) resetMetaCaches() {
	s.metaMu.Lock()
	s.seriesNFO = make(map[string]nfoMetaEntry)
	s.seriesArt = make(map[string]seriesArtCache)
	s.seasonNFO = make(map[string]nfoMetaEntry)
	s.seasonArt = make(map[string]string)
	s.metaMu.Unlock()
}

func (s *Scanner) ensureMetaCachesLocked() {
	if s.seriesNFO == nil {
		s.seriesNFO = make(map[string]nfoMetaEntry)
	}
	if s.seriesArt == nil {
		s.seriesArt = make(map[string]seriesArtCache)
	}
	if s.seasonNFO == nil {
		s.seasonNFO = make(map[string]nfoMetaEntry)
	}
	if s.seasonArt == nil {
		s.seasonArt = make(map[string]string)
	}
}

// nfoMetaEntry 缓存一份 NFO 的解析结果和错误。
// 同一目录只解析一次，失败也只报一次，避免几百集刷屏。
type nfoMetaEntry struct {
	meta *nfo.Metadata
	err  error
}

// loadSeriesNFO 读取剧集根目录的 tvshow.nfo。
// 同一个剧集根目录下的所有季共享一份结果。
func (s *Scanner) loadSeriesNFO(dir string) (*nfo.Metadata, error) {
	root := seriesRootDir(dir)
	s.metaMu.Lock()
	s.ensureMetaCachesLocked()
	if v, ok := s.seriesNFO[root]; ok {
		s.metaMu.Unlock()
		return v.meta, v.err
	}
	s.metaMu.Unlock()

	// 用实际目录查一次，保留原来的「先本目录、再上一层」语义；
	// 结果按根目录缓存，后续季目录直接复用。
	v, err := nfo.LoadSeries(dir)

	s.metaMu.Lock()
	s.ensureMetaCachesLocked()
	s.seriesNFO[root] = nfoMetaEntry{meta: v, err: err}
	s.metaMu.Unlock()
	return v, err
}

// loadSeasonNFO 读取季目录的 season.nfo（季名、季简介、首播日期），按目录缓存。
// 同一季目录下的所有单集共享一份结果；NFO 写明的 <seasonnumber> 与当前单集
// 季号不一致时忽略，避免混放目录里把别的季的季名套上来。
func (s *Scanner) loadSeasonNFO(dir string, season int) *nfo.Metadata {
	s.metaMu.Lock()
	s.ensureMetaCachesLocked()
	if v, ok := s.seasonNFO[dir]; ok {
		s.metaMu.Unlock()
		return seasonNFOFor(v.meta, season)
	}
	s.metaMu.Unlock()

	m, err := nfo.LoadSeason(dir)
	if err != nil {
		// NFO 坏了不影响条目入库：按季目录去重记录归因，季名退回默认值。
		s.noteFailure(classifyNFOErr(err), dir, err)
		m = nil
	}

	s.metaMu.Lock()
	s.ensureMetaCachesLocked()
	s.seasonNFO[dir] = nfoMetaEntry{meta: m, err: err}
	s.metaMu.Unlock()
	return seasonNFOFor(m, season)
}

// seasonNFOFor 过滤不属于指定季的 season.nfo：
// 根节点不是 <season>，或 <seasonnumber> 明确写了别的季号。
func seasonNFOFor(m *nfo.Metadata, season int) *nfo.Metadata {
	if m == nil || !m.IsSeason {
		return nil
	}
	if m.SeasonNumber >= 0 && m.SeasonNumber != season {
		return nil
	}
	return m
}

// loadSeasonPoster 查找本地季海报，按「季目录 + 季号」缓存。
func (s *Scanner) loadSeasonPoster(dir string, season int, m *nfo.Metadata) string {
	key := dir + "#" + strconv.Itoa(season)
	s.metaMu.Lock()
	s.ensureMetaCachesLocked()
	if v, ok := s.seasonArt[key]; ok {
		s.metaMu.Unlock()
		return v
	}
	s.metaMu.Unlock()

	poster := seasonPosterFile(dir, season, m)

	s.metaMu.Lock()
	s.ensureMetaCachesLocked()
	s.seasonArt[key] = poster
	s.metaMu.Unlock()
	return poster
}

// loadSeriesArt 返回剧集根目录的海报/背景图/透明标题图，按根目录缓存。
// 一季几百集时把每集十几次 stat 降到每剧一次。
func (s *Scanner) loadSeriesArt(root string, show *nfo.Metadata) (poster, backdrop, clearlogo string) {
	s.metaMu.Lock()
	s.ensureMetaCachesLocked()
	if v, ok := s.seriesArt[root]; ok {
		s.metaMu.Unlock()
		return v.poster, v.backdrop, v.clearlogo
	}
	s.metaMu.Unlock()

	poster = show.PosterFile(root, "tvshow")
	backdrop = show.BackdropFile(root, "tvshow")
	clearlogo = show.ClearLogoFile(root, "tvshow")
	// tvshow.nfo 声明了但实际不存在的图片，按剧集根目录记一次。
	// 这是「有 NFO 却没海报」最常见的静默原因。
	for _, name := range show.MissingImages(root) {
		s.noteFailure(failImgMissing, root,
			fmt.Errorf("nfo declares image %s but file missing", name))
	}

	s.metaMu.Lock()
	s.ensureMetaCachesLocked()
	s.seriesArt[root] = seriesArtCache{poster: poster, backdrop: backdrop, clearlogo: clearlogo}
	s.metaMu.Unlock()
	return poster, backdrop, clearlogo
}
