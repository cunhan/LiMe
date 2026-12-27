package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"lime/internal/store"
)

// TotalRecordCount 必须是过滤后的真实总数，而不是当前页大小，
// 否则客户端看到 total=limit 就停止翻页。
func TestResumePaginationTotal(t *testing.T) {
	env, user, tok := newAuthedEnv(t)
	lib, err := env.db.UpsertLibrary("M", "/strm/m", "movies")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"m1", "m2", "m3", "m4", "m5"} {
		if err := env.db.UpsertItem(&store.Item{
			ID: id, LibraryID: lib.ID, ParentID: lib.ID,
			Type: store.TypeMovie, Name: id, SortName: id,
		}); err != nil {
			t.Fatal(err)
		}
		if err := env.db.UpsertPlaystate(user.ID, id, 100, false); err != nil {
			t.Fatal(err)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/Users/"+user.ID+"/Items/Resume?Limit=2", nil)
	req.Header.Set("X-Emby-Token", tok)
	rr := httptest.NewRecorder()
	env.handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}

	var out struct {
		Items            []map[string]any
		TotalRecordCount int
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("json: %v body=%s", err, rr.Body.String())
	}
	if len(out.Items) != 2 || out.TotalRecordCount != 5 {
		t.Fatalf("items=%d total=%d, want 2/5", len(out.Items), out.TotalRecordCount)
	}
}

// TestResumeIncludesNextUp 验证「看完第 1 集、没打开第 2 集」的剧会出现在
// 继续观看栏目（/Items/Resume 与 HomeScreen 的 ContinueWatching），
// 而客户端显式要求 IsResumable=true 时仍只返回有进度的续播条目。
func TestResumeIncludesNextUp(t *testing.T) {
	env, user, tok := newAuthedEnv(t)
	lib, err := env.db.UpsertLibrary("剧集", "/strm/tv", "tvshows")
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []*store.Item{
		{ID: "s1", LibraryID: lib.ID, ParentID: lib.ID, Type: store.TypeSeries, Name: "测试剧", SortName: "测试剧"},
		{ID: "se1", LibraryID: lib.ID, ParentID: "s1", Type: store.TypeSeason, Name: "第 1 季", SeriesID: "s1", IndexNumber: 1},
		{ID: "e1", LibraryID: lib.ID, ParentID: "se1", Type: store.TypeEpisode, Name: "第 1 集", SeriesID: "s1", SeasonID: "se1", IndexNumber: 1, ParentIndexNumber: 1},
		{ID: "e2", LibraryID: lib.ID, ParentID: "se1", Type: store.TypeEpisode, Name: "第 2 集", SeriesID: "s1", SeasonID: "se1", IndexNumber: 2, ParentIndexNumber: 1},
	} {
		if err := env.db.UpsertItem(it); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.db.SetPlayed(user.ID, "e1", true); err != nil {
		t.Fatal(err)
	}

	var out struct {
		Items            []struct{ Id string }
		TotalRecordCount int
	}
	getJSON(t, env, tok, "/Users/"+user.ID+"/Items/Resume", &out)
	if out.TotalRecordCount != 1 || len(out.Items) != 1 || out.Items[0].Id != "e2" {
		t.Fatalf("resume = %+v, want [e2]", out)
	}

	var section struct {
		Items []struct{ Id string }
	}
	getJSON(t, env, tok, "/HomeScreen/Section/ContinueWatching", &section)
	if len(section.Items) != 1 || section.Items[0].Id != "e2" {
		t.Fatalf("ContinueWatching = %+v, want [e2]", section.Items)
	}

	getJSON(t, env, tok, "/Users/"+user.ID+"/Items/Resume?IsResumable=true", &out)
	if out.TotalRecordCount != 0 || len(out.Items) != 0 {
		t.Fatalf("IsResumable=true resume = %+v, want empty", out)
	}
}
