package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"lime/internal/dto"
	"lime/internal/store"
)

func TestBoxSetAPICompat(t *testing.T) {
	f := newUserFixture(t)
	lib, err := f.env.db.UpsertLibrary("里番", "/strm", "movies")
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []*store.Item{
		{ID: "m1", LibraryID: lib.ID, ParentID: lib.ID, Type: store.TypeMovie, Name: "电影甲", SortName: "a", ProductionYear: 2025},
		{ID: "m2", LibraryID: lib.ID, ParentID: lib.ID, Type: store.TypeMovie, Name: "电影乙", SortName: "b", ProductionYear: 2026},
	} {
		if err := f.env.db.UpsertItem(it); err != nil {
			t.Fatal(err)
		}
	}
	bs := &store.BoxSet{ID: "bs1", LibraryID: lib.ID, Name: "社畜シンデレラ", SortName: "社畜シンデレラ", Overview: "合集简介"}
	if err := f.env.db.UpsertBoxSet(bs); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"m1", "m2"} {
		if err := f.env.db.AssignItemBoxSet(id, "bs1"); err != nil {
			t.Fatal(err)
		}
	}

	query := func(path string) dto.QueryResult {
		t.Helper()
		rr := f.do(http.MethodGet, path, nil, f.adminTok)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s status = %d: %s", path, rr.Code, rr.Body.String())
		}
		var out dto.QueryResult
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s decode: %v", path, err)
		}
		return out
	}

	// /BoxSets 与 /emby 前缀
	for _, path := range []string{"/BoxSets", "/emby/BoxSets", "/Users/" + f.admin.ID + "/BoxSets"} {
		res := query(path)
		if res.TotalRecordCount != 1 || len(res.Items) != 1 {
			t.Fatalf("%s = total %d items %d", path, res.TotalRecordCount, len(res.Items))
		}
		item := res.Items[0]
		if item.Type != "BoxSet" || item.Name != "社畜シンデレラ" || item.Id != "bs1" {
			t.Fatalf("%s item = %+v", path, item)
		}
		if !item.IsFolder || item.ChildCount == nil || *item.ChildCount != 2 || item.Overview != "合集简介" {
			t.Fatalf("%s boxset fields = %+v", path, item)
		}
	}

	// /BoxSets/{id}
	rr := f.do(http.MethodGet, "/BoxSets/bs1", nil, f.adminTok)
	if rr.Code != http.StatusOK {
		t.Fatalf("boxset detail = %d: %s", rr.Code, rr.Body.String())
	}
	var detail dto.BaseItemDto
	if err := json.Unmarshal(rr.Body.Bytes(), &detail); err != nil || detail.Type != "BoxSet" || detail.Name != "社畜シンデレラ" {
		t.Fatalf("boxset detail = %+v, err=%v", detail, err)
	}

	// 合集成员：/BoxSets/{id}/Items、/Items?ParentId=、/Users/{id}/Items?ParentId=
	for _, path := range []string{
		"/BoxSets/bs1/Items",
		"/Items?ParentId=bs1",
		"/Users/" + f.admin.ID + "/Items?ParentId=bs1",
	} {
		res := query(path)
		if res.TotalRecordCount != 2 || len(res.Items) != 2 {
			t.Fatalf("%s = total %d items %d", path, res.TotalRecordCount, len(res.Items))
		}
		if res.Items[0].Name != "电影甲" || res.Items[0].Type != "Movie" || res.Items[1].Name != "电影乙" {
			t.Fatalf("%s members = %+v", path, res.Items)
		}
	}

	// IncludeItemTypes=BoxSet（首页合集行）以及 /Items/{id} 详情
	if res := query("/Items?IncludeItemTypes=BoxSet&Recursive=true"); res.TotalRecordCount != 1 || res.Items[0].Type != "BoxSet" {
		t.Fatalf("IncludeItemTypes=BoxSet = %+v", res)
	}
	if res := query("/Items?ParentId=" + lib.ID + "&IncludeItemTypes=BoxSet"); res.TotalRecordCount != 1 {
		t.Fatalf("library-scoped BoxSet list = %+v", res)
	}
	rr = f.do(http.MethodGet, "/Items/bs1", nil, f.adminTok)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /Items/bs1 = %d", rr.Code)
	}
	var boxDetail dto.BaseItemDto
	if err := json.Unmarshal(rr.Body.Bytes(), &boxDetail); err != nil || boxDetail.Type != "BoxSet" {
		t.Fatalf("GET /Items/bs1 dto = %+v, err=%v", boxDetail, err)
	}

	// Included In：/Items/{id}/Collections 返回包含该电影的合集
	res := query("/Items/m1/Collections")
	if res.TotalRecordCount != 1 || res.Items[0].Id != "bs1" || res.Items[0].Type != "BoxSet" {
		t.Fatalf("item collections = %+v", res)
	}
	if res := query("/Items/m2/Collections"); res.TotalRecordCount != 1 {
		t.Fatalf("m2 collections = %+v", res)
	}

	// /Items/Counts 的 BoxSetCount
	countsRR := f.do(http.MethodGet, "/Items/Counts", nil, f.adminTok)
	if countsRR.Code != http.StatusOK {
		t.Fatalf("counts = %d", countsRR.Code)
	}
	var counts map[string]any
	if err := json.Unmarshal(countsRR.Body.Bytes(), &counts); err != nil {
		t.Fatal(err)
	}
	if v, _ := counts["BoxSetCount"].(float64); v != 1 {
		t.Fatalf("BoxSetCount = %v", counts["BoxSetCount"])
	}
}

// 电影详情页的「所属合集」：Emby 客户端发
// IncludeItemTypes=Playlist,BoxSet&ListItemIds={电影ID}，只应返回包含该电影的合集。
func TestBoxSetListItemIdsFiltersMembership(t *testing.T) {
	f := newUserFixture(t)
	lib, err := f.env.db.UpsertLibrary("里番", "/strm", "movies")
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []*store.Item{
		{ID: "m1", LibraryID: lib.ID, ParentID: lib.ID, Type: store.TypeMovie, Name: "电影甲", SortName: "a"},
		{ID: "m2", LibraryID: lib.ID, ParentID: lib.ID, Type: store.TypeMovie, Name: "电影乙", SortName: "b"},
		{ID: "m3", LibraryID: lib.ID, ParentID: lib.ID, Type: store.TypeMovie, Name: "电影丙", SortName: "c"},
	} {
		if err := f.env.db.UpsertItem(it); err != nil {
			t.Fatal(err)
		}
	}
	for _, bs := range []*store.BoxSet{
		{ID: "bs1", LibraryID: lib.ID, Name: "合集甲", SortName: "合集甲"},
		{ID: "bs2", LibraryID: lib.ID, Name: "合集乙", SortName: "合集乙"},
	} {
		if err := f.env.db.UpsertBoxSet(bs); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.env.db.AssignItemBoxSet("m1", "bs1"); err != nil {
		t.Fatal(err)
	}
	if err := f.env.db.AssignItemBoxSet("m2", "bs2"); err != nil {
		t.Fatal(err)
	}

	query := func(path string) dto.QueryResult {
		t.Helper()
		rr := f.do(http.MethodGet, path, nil, f.adminTok)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s status = %d: %s", path, rr.Code, rr.Body.String())
		}
		var out dto.QueryResult
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s decode: %v", path, err)
		}
		return out
	}
	names := func(res dto.QueryResult) []string {
		out := make([]string, 0, len(res.Items))
		for _, it := range res.Items {
			if it.Type != "BoxSet" {
				t.Errorf("unexpected type %q in %q", it.Type, it.Name)
			}
			out = append(out, it.Name)
		}
		return out
	}

	// 电影甲只属于合集甲；Emby 客户端实际请求形态（含 Playlist 与 SortBy）。
	res := query("/Users/" + f.admin.ID + "/Items?IncludeItemTypes=Playlist,BoxSet&Recursive=true&SortBy=SortName&ListItemIds=m1&Limit=12")
	if res.TotalRecordCount != 1 || len(res.Items) != 1 || res.Items[0].Id != "bs1" {
		t.Fatalf("ListItemIds=m1 = total %d %v", res.TotalRecordCount, names(res))
	}
	// 电影乙属于合集乙，不应把合集甲也带出来。
	res = query("/Items?IncludeItemTypes=BoxSet&Recursive=true&ListItemIds=m2")
	if res.TotalRecordCount != 1 || len(res.Items) != 1 || res.Items[0].Id != "bs2" {
		t.Fatalf("ListItemIds=m2 = total %d %v", res.TotalRecordCount, names(res))
	}
	// 不属于任何合集的电影返回空，不能退化成全部合集。
	res = query("/Users/" + f.admin.ID + "/Items?IncludeItemTypes=Playlist,BoxSet&Recursive=true&ListItemIds=m3")
	if res.TotalRecordCount != 0 || len(res.Items) != 0 {
		t.Fatalf("ListItemIds=m3 = total %d %v", res.TotalRecordCount, names(res))
	}
	// 多个条目按「任一命中」；不存在的条目不会命中。
	res = query("/Items?IncludeItemTypes=BoxSet&Recursive=true&ListItemIds=m1,missing")
	if res.TotalRecordCount != 1 || res.Items[0].Id != "bs1" {
		t.Fatalf("ListItemIds=m1,missing = total %d %v", res.TotalRecordCount, names(res))
	}
	res = query("/Items?IncludeItemTypes=BoxSet&Recursive=true&ListItemIds=missing")
	if res.TotalRecordCount != 0 || len(res.Items) != 0 {
		t.Fatalf("ListItemIds=missing = total %d %v", res.TotalRecordCount, names(res))
	}
	// /BoxSets 本身也认 ListItemIds。
	res = query("/BoxSets?ListItemIds=m2")
	if res.TotalRecordCount != 1 || len(res.Items) != 1 || res.Items[0].Id != "bs2" {
		t.Fatalf("BoxSets?ListItemIds=m2 = total %d %v", res.TotalRecordCount, names(res))
	}
	// ParentId=电影ID 的等价写法。
	res = query("/Users/" + f.admin.ID + "/Items?ParentId=m1&IncludeItemTypes=BoxSet")
	if res.TotalRecordCount != 1 || res.Items[0].Id != "bs1" {
		t.Fatalf("ParentId=m1 BoxSet = total %d %v", res.TotalRecordCount, names(res))
	}
	// 列表接口（首页合集行）仍返回全部合集。
	res = query("/Items?IncludeItemTypes=BoxSet&Recursive=true")
	if res.TotalRecordCount != 2 || len(res.Items) != 2 {
		t.Fatalf("all boxsets = total %d %v", res.TotalRecordCount, names(res))
	}
}
