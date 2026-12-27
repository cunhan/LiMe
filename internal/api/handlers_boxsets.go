package api

import (
	"net/http"
	"strings"
	"time"

	"lime/internal/dto"
	"lime/internal/store"
)

// boxSetToDto 把合集转成 Emby/Jellyfin 的 BoxSet 条目。
// 合集不是可播放媒体：没有 MediaSources、没有 MediaType，但必须带
// IsFolder / ChildCount，客户端才会当成可点开的合集卡片渲染。
func (h *Handler) boxSetToDto(bs *store.BoxSet, user *store.User) *dto.BaseItemDto {
	tags := make(map[string]string, 1)
	if bs.ImagePath != "" {
		if tag := imageTag(bs.ImagePath); tag != "" {
			tags["Primary"] = tag
		}
	}
	backdrops := []string{}
	if bs.BackdropPath != "" && bs.ImagePath != "" {
		// 背景图沿用成员图，但只有海报存在时客户端才会请求，缺失时不暴露。
		if tag := imageTag(bs.BackdropPath); tag != "" {
			backdrops = append(backdrops, tag)
		}
	}
	favs, err := h.db.BoxSetFavorites(user.ID, []string{bs.ID})
	if err != nil {
		h.log.Warn("load boxset favorite", "boxset", bs.ID, "err", err)
	}
	ud := buildUserData(bs.ID, 0, nil)
	ud.IsFavorite = favs[bs.ID]
	count := bs.ItemCount
	d := &dto.BaseItemDto{
		Name:               bs.Name,
		ServerId:           h.serverID,
		Id:                 bs.ID,
		SortName:           bs.SortName,
		Overview:           bs.Overview,
		Type:               "BoxSet",
		ParentId:           bs.LibraryID,
		IsFolder:           true,
		ChildCount:         &count,
		RecursiveItemCount: &count,
		ImageTags:          tags,
		PrimaryImageTag:    tags["Primary"],
		BackdropImageTags:  backdrops,
		ImageBlurHashes:    map[string]any{},
		LocationType:       "Remote",
		Genres:             []string{},
		People:             []dto.PersonDto{},
		UserData:           ud,
		DateCreated:        formatBoxSetTime(bs.CreatedAt),
		DateModified:       formatBoxSetTime(bs.UpdatedAt),
		DateLastSaved:      formatBoxSetTime(bs.UpdatedAt),
	}
	if tags["Primary"] != "" {
		d.PrimaryImageTag = tags["Primary"]
		d.PrimaryImageItemId = bs.ID
		d.PrimaryImageAspectRatio = 2.0 / 3.0
	}
	if len(backdrops) > 0 {
		d.BackdropImageTags = backdrops
	}
	return d
}

func formatBoxSetTime(t time.Time) string {
	if t.IsZero() {
		return dto.MinDateTime
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func firstSortBy(sortBy []string) string {
	for _, s := range sortBy {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

// writeBoxSetList 输出合集列表；/BoxSets 与 /Items?IncludeItemTypes=BoxSet 共用。
// scopedLibs 非 nil 时只列指定媒体库的合集（调用方已校验访问权限），
// 否则按用户可见的全部媒体库过滤。
// itemIDs 非空时对应 ListItemIds，只返回包含这些条目的合集（电影详情页的所属合集）。
// favoriteOnly 对应 IsFavorite=true，只返回该用户收藏的合集。
func (h *Handler) writeBoxSetList(w http.ResponseWriter, r *http.Request, user *store.User, start, limit int, sortBy string, desc bool, search string, scopedLibs, itemIDs []string, favoriteOnly bool) {
	q := store.BoxSetQuery{
		SearchTerm:   search,
		ItemIDs:      itemIDs,
		UserID:       user.ID,
		FavoriteOnly: favoriteOnly,
		SortBy:       sortBy,
		Descending:   desc,
		StartIndex:   start,
		Limit:        limit,
	}
	if scopedLibs != nil {
		q.LibraryIDs = scopedLibs
	} else {
		allowed, all, err := h.allowedLibraries(user)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !all {
			q.LibraryIDs = allowed
		}
	}
	sets, total, err := h.db.ListBoxSets(q)
	if err != nil {
		h.log.Warn("list boxsets", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	out := make([]*dto.BaseItemDto, 0, len(sets))
	for _, bs := range sets {
		out = append(out, h.boxSetToDto(bs, user))
	}
	writeJSON(w, http.StatusOK, dto.QueryResult{
		Items:            out,
		TotalRecordCount: total,
		StartIndex:       start,
	})
}

// boxSets 对应 Emby 的 GET /BoxSets（部分客户端也会用 /Users/{userId}/BoxSets）。
func (h *Handler) boxSets(w http.ResponseWriter, r *http.Request) {
	caller, ok := h.requireUser(w, r)
	if !ok {
		return
	}
	user, ok := h.actingUser(w, r, caller)
	if !ok {
		return
	}
	v := r.URL.Query()
	start := atoiDefault(v.Get("StartIndex"), 0)
	limit := h.clampListLimit(atoiDefault(v.Get("Limit"), 0), 20000)
	favoriteOnly := strings.EqualFold(v.Get("IsFavorite"), "true") ||
		containsFold(splitCSV(v.Get("Filters")), "IsFavorite")
	h.writeBoxSetList(w, r, user, start, limit,
		firstSortBy(splitCSV(v.Get("SortBy"))),
		strings.EqualFold(v.Get("SortOrder"), "Descending"),
		v.Get("SearchTerm"), nil, queryList(v, "ListItemIds", "listItemIds"), favoriteOnly)
}

// boxSet 对应 GET /BoxSets/{boxSetId}。
func (h *Handler) boxSet(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}
	bs, err := h.db.GetBoxSet(r.PathValue("boxSetId"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if !h.canAccessLibrary(user, bs.LibraryID) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	writeJSON(w, http.StatusOK, h.boxSetToDto(bs, user))
}

// respondBoxSetItems 输出合集成员（电影）。列表按成员条目正常转换，
// 客户端拿到的依旧是可播放的 Movie 条目，UserData / MediaSources 都齐全。
func (h *Handler) respondBoxSetItems(w http.ResponseWriter, r *http.Request, user *store.User, bs *store.BoxSet, start, limit int, sortBy string, desc bool) {
	items, total, err := h.db.BoxSetItems(bs.ID, start, limit, sortBy, desc)
	if err != nil {
		h.log.Warn("boxset items", "boxset", bs.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	out := h.itemsToDto(r, user, items, parseItemFields(r))
	writeJSON(w, http.StatusOK, dto.QueryResult{
		Items:            out,
		TotalRecordCount: total,
		StartIndex:       start,
	})
}

// boxSetItems 对应 GET /BoxSets/{boxSetId}/Items。
func (h *Handler) boxSetItems(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}
	bs, err := h.db.GetBoxSet(r.PathValue("boxSetId"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if !h.canAccessLibrary(user, bs.LibraryID) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	v := r.URL.Query()
	start := atoiDefault(v.Get("StartIndex"), 0)
	limit := h.clampListLimit(atoiDefault(v.Get("Limit"), 0), 20000)
	h.respondBoxSetItems(w, r, user, bs, start, limit,
		firstSortBy(splitCSV(v.Get("SortBy"))),
		strings.EqualFold(v.Get("SortOrder"), "Descending"))
}

// itemCollections 对应 GET /Items/{itemId}/Collections（Jellyfin 12 的 Included In）：
// 返回包含该条目的合集列表。以前固定返回空 QueryResult，接入 <set> 后返回真实合集。
func (h *Handler) itemCollections(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}
	allowed, all, err := h.allowedLibraries(user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	var libIDs []string
	if !all {
		libIDs = allowed
	}
	sets, err := h.db.BoxSetsForItem(r.PathValue("itemId"), libIDs)
	if err != nil {
		h.log.Warn("item collections", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	out := make([]*dto.BaseItemDto, 0, len(sets))
	for _, bs := range sets {
		out = append(out, h.boxSetToDto(bs, user))
	}
	writeJSON(w, http.StatusOK, dto.QueryResult{
		Items:            out,
		TotalRecordCount: len(out),
	})
}
