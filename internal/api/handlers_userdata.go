package api

import (
	"encoding/json"
	"net/http"

	"lime/internal/dto"
	"lime/internal/store"
)

// Jellyfin 的「标记已看/未看」「收藏」是同一套入口，POST 打开、DELETE 关闭。
func (h *Handler) setPlayed(w http.ResponseWriter, r *http.Request) {
	h.setUserFlag(w, r, true)
}

func (h *Handler) setFavorite(w http.ResponseWriter, r *http.Request) {
	h.setUserFlag(w, r, false)
}

type userDataTarget struct {
	user         *store.User
	itemID       string
	runTimeTicks int64
	isBoxSet     bool
}

// itemUserDataTarget 解析 /UserItems/{itemId}/UserData 的目标用户和条目。
// 新接口把 userId 放在 query 里，老接口放在路径里，两种都兼容。
// 合集（BoxSet）不在 items 表，也能单独读写收藏状态。
func (h *Handler) itemUserDataTarget(w http.ResponseWriter, r *http.Request) (*userDataTarget, bool) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return nil, false
	}
	target := user
	id := r.PathValue("userId")
	if id == "" {
		id = r.URL.Query().Get("userId")
	}
	if id != "" && id != user.ID {
		if !user.IsAdmin {
			writeError(w, http.StatusForbidden, "Forbidden")
			return nil, false
		}
		u, err := h.db.GetUserByID(id)
		if err != nil {
			writeError(w, http.StatusNotFound, "user not found")
			return nil, false
		}
		target = u
	}
	itemID := r.PathValue("itemId")
	it, err := h.db.GetItem(itemID)
	if err == nil {
		if !h.canAccessLibrary(target, it.LibraryID) || !ratingAllowed(target, it) {
			writeError(w, http.StatusNotFound, "item not found")
			return nil, false
		}
		return &userDataTarget{user: target, itemID: it.ID, runTimeTicks: it.RunTimeTicks}, true
	}
	if bs, berr := h.db.GetBoxSet(itemID); berr == nil && h.canAccessLibrary(target, bs.LibraryID) {
		return &userDataTarget{user: target, itemID: bs.ID, isBoxSet: true}, true
	}
	writeError(w, http.StatusNotFound, "item not found")
	return nil, false
}

func (h *Handler) currentItemUserData(t *userDataTarget) (*dto.UserItemDataDto, error) {
	states, err := h.db.Playstates(t.user.ID, []string{t.itemID})
	if err != nil {
		return nil, err
	}
	var ps *store.Playstate
	if s, ok := states[t.itemID]; ok {
		ps = &s
	}
	ud := buildUserData(t.itemID, t.runTimeTicks, ps)
	if t.isBoxSet {
		favs, err := h.db.BoxSetFavorites(t.user.ID, []string{t.itemID})
		if err != nil {
			return nil, err
		}
		ud.IsFavorite = favs[t.itemID]
	}
	return ud, nil
}

func (h *Handler) getItemUserData(w http.ResponseWriter, r *http.Request) {
	t, ok := h.itemUserDataTarget(w, r)
	if !ok {
		return
	}
	ud, err := h.currentItemUserData(t)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, ud)
}

// updateItemUserData 兼容 Jellyfin 新接口中的播放状态写入。
func (h *Handler) updateItemUserData(w http.ResponseWriter, r *http.Request) {
	t, ok := h.itemUserDataTarget(w, r)
	if !ok {
		return
	}
	var p struct {
		Played                *bool  `json:"Played"`
		IsFavorite            *bool  `json:"IsFavorite"`
		PlaybackPositionTicks *int64 `json:"PlaybackPositionTicks"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&p); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !t.isBoxSet {
		if p.PlaybackPositionTicks != nil {
			pos := *p.PlaybackPositionTicks
			if pos < 0 {
				pos = 0
			}
			if err := h.db.UpsertPlaystate(t.user.ID, t.itemID, pos, false); err != nil {
				writeError(w, http.StatusInternalServerError, "internal error")
				return
			}
			h.playbackInfoCacheInvalidate(t.user.ID, t.itemID)
		}
		if p.Played != nil {
			if err := h.db.SetPlayed(t.user.ID, t.itemID, *p.Played); err != nil {
				writeError(w, http.StatusInternalServerError, "internal error")
				return
			}
			h.playbackInfoCacheInvalidate(t.user.ID, t.itemID)
		}
	}
	if p.IsFavorite != nil {
		var err error
		if t.isBoxSet {
			err = h.db.SetBoxSetFavorite(t.user.ID, t.itemID, *p.IsFavorite)
		} else {
			err = h.db.SetFavorite(t.user.ID, t.itemID, *p.IsFavorite)
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
	}
	ud, err := h.currentItemUserData(t)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, ud)
}

func (h *Handler) setUserFlag(w http.ResponseWriter, r *http.Request, played bool) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	// Jellyfin 的路径里带了 userId。客户端一般传自己，但管理员/共享设备
	// 可能替别人操作；以前忽略它，结果永远写到自己头上。
	target := user
	if id := r.PathValue("userId"); id != "" && id != user.ID {
		if !user.IsAdmin {
			writeError(w, http.StatusForbidden, "Forbidden")
			return
		}
		u, err := h.db.GetUserByID(id)
		if err != nil {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		target = u
	}

	itemID := r.PathValue("itemId")
	it, err := h.db.GetItem(itemID)
	if err != nil {
		// 合集不在 items 表，收藏开关单独落到 boxset_favorites。
		if !played {
			bs, berr := h.db.GetBoxSet(itemID)
			if berr == nil && h.canAccessLibrary(target, bs.LibraryID) {
				on := r.Method == http.MethodPost
				if ferr := h.db.SetBoxSetFavorite(target.ID, itemID, on); ferr != nil {
					h.log.Error("update boxset favorite", "item", itemID, "err", ferr)
					writeError(w, http.StatusInternalServerError, "internal error")
					return
				}
				ud := buildUserData(itemID, 0, nil)
				ud.IsFavorite = on
				writeJSON(w, http.StatusOK, ud)
				return
			}
		}
		writeError(w, http.StatusNotFound, "item not found")
		return
	}
	if !h.canAccessLibrary(target, it.LibraryID) || !ratingAllowed(target, it) {
		writeError(w, http.StatusNotFound, "item not found")
		return
	}

	on := r.Method == http.MethodPost
	if played {
		err = h.db.SetPlayed(target.ID, itemID, on)
	} else {
		err = h.db.SetFavorite(target.ID, itemID, on)
	}
	if err != nil {
		h.log.Error("update user data", "item", itemID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if played {
		h.playbackInfoCacheInvalidate(target.ID, itemID)
	}

	states, err := h.db.Playstates(target.ID, []string{itemID})
	if err != nil {
		h.log.Warn("load playstate", "item", itemID, "err", err)
	}

	var ps *store.Playstate
	if s, ok := states[itemID]; ok {
		ps = &s
	}
	writeJSON(w, http.StatusOK, buildUserData(itemID, it.RunTimeTicks, ps))
}
