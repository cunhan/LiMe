package store

import (
	"testing"
	"time"
)

func seedBoxSetMovies(t *testing.T, db *DB) {
	t.Helper()
	now := time.Unix(1700000000, 0)
	for _, it := range []*Item{
		{ID: "m1", LibraryID: "lib", ParentID: "lib", Type: TypeMovie, Name: "合集电影 B", SortName: "b", ImagePath: "images/b.jpg"},
		{ID: "m2", LibraryID: "lib", ParentID: "lib", Type: TypeMovie, Name: "合集电影 A", SortName: "a", ImagePath: "images/a.jpg", BackdropPath: "images/a-bg.jpg"},
		{ID: "m3", LibraryID: "lib", ParentID: "lib", Type: TypeMovie, Name: "普通电影", SortName: "c"},
	} {
		it.CreatedAt, it.UpdatedAt = now, now
		if err := db.UpsertItem(it); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBoxSetMembershipLifecycle(t *testing.T) {
	db := newTestDB(t)
	seedLibrary(t, db)
	seedBoxSetMovies(t, db)

	bs := &BoxSet{ID: "bs1", LibraryID: "lib", Name: "社畜シンデレラ", SortName: "社畜シンデレラ", SortKey: "shechusinderera"}
	if err := db.UpsertBoxSet(bs); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"m1", "m2"} {
		if err := db.AssignItemBoxSet(id, "bs1"); err != nil {
			t.Fatal(err)
		}
	}

	got, err := db.GetBoxSet("bs1")
	if err != nil {
		t.Fatal(err)
	}
	if got.ItemCount != 2 || got.Name != "社畜シンデレラ" {
		t.Fatalf("boxset = %+v", got)
	}
	// 合集封面取排序最靠前、有图的成员的图。
	if got.ImagePath != "images/a.jpg" || got.BackdropPath != "images/a-bg.jpg" {
		t.Fatalf("derived images = %q / %q", got.ImagePath, got.BackdropPath)
	}

	// 成员按排序名返回，分页与总数正确。
	items, total, err := db.BoxSetItems("bs1", 0, 0, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(items) != 2 || items[0].ID != "m2" || items[1].ID != "m1" {
		t.Fatalf("items total=%d ids=%v", total, boxSetItemIDs(items))
	}
	items, total, err = db.BoxSetItems("bs1", 1, 1, "", false)
	if err != nil || total != 2 || len(items) != 1 || items[0].ID != "m1" {
		t.Fatalf("paged items total=%d ids=%v err=%v", total, boxSetItemIDs(items), err)
	}

	// 列表、计数、按条目反查合集。
	list, listTotal, err := db.ListBoxSets(BoxSetQuery{Limit: 10})
	if err != nil || listTotal != 1 || len(list) != 1 || list[0].ID != "bs1" {
		t.Fatalf("list = %v total=%d err=%v", list, listTotal, err)
	}
	if n, err := db.CountBoxSets(nil); err != nil || n != 1 {
		t.Fatalf("CountBoxSets = %d, %v", n, err)
	}
	containing, err := db.BoxSetsForItem("m2", nil)
	if err != nil || len(containing) != 1 || containing[0].ID != "bs1" {
		t.Fatalf("BoxSetsForItem = %v, %v", containing, err)
	}

	// 换合集：旧合集空掉后由 DeleteEmptyBoxSets 清理。
	bs2 := &BoxSet{ID: "bs2", LibraryID: "lib", Name: "新合集", SortName: "新合集"}
	if err := db.UpsertBoxSet(bs2); err != nil {
		t.Fatal(err)
	}
	if err := db.AssignItemBoxSet("m2", "bs2"); err != nil {
		t.Fatal(err)
	}
	containing, err = db.BoxSetsForItem("m2", nil)
	if err != nil || len(containing) != 1 || containing[0].ID != "bs2" {
		t.Fatalf("reassigned = %v, %v", containing, err)
	}
	if n, err := db.DeleteEmptyBoxSets("lib"); err != nil || n != 0 {
		// bs1 还有 m1，不算空。
		t.Fatalf("DeleteEmptyBoxSets removed %d, err=%v", n, err)
	}
	if err := db.AssignItemBoxSet("m1", ""); err != nil {
		t.Fatal(err)
	}
	if n, err := db.DeleteEmptyBoxSets("lib"); err != nil || n != 1 {
		t.Fatalf("DeleteEmptyBoxSets = %d, %v", n, err)
	}
	if _, err := db.GetBoxSet("bs1"); err == nil {
		t.Fatal("empty boxset should be deleted")
	}

	// 删除成员条目时外键级联清掉关联，合集随后变空可清理。
	if err := db.DeleteItem("m2"); err != nil {
		t.Fatal(err)
	}
	if n, err := db.DeleteEmptyBoxSets("lib"); err != nil || n != 1 {
		t.Fatalf("empty after cascade = %d, %v", n, err)
	}
}

func boxSetItemIDs(items []*Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}
