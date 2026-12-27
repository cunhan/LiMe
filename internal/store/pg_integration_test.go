package store

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestPostgresIntegration 用真实 PostgreSQL 实例验证 SQLite → PostgreSQL 迁移
// 与迁移后的读写。默认跳过；设置环境变量后运行：
//
//	LIME_TEST_POSTGRES_DSN=postgres://postgres:postgres@host:5432/lime_test?sslmode=disable
//	LIME_TEST_SQLITE=/path/to/copy.db
//
// 注意：测试会清空目标库的 public schema，只能指向专用测试库。
// 源 SQLite 文件会被打开（可能触发迁移/写入 WAL），请传副本而不是线上文件。
func TestPostgresIntegration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("LIME_TEST_POSTGRES_DSN"))
	sqlitePath := strings.TrimSpace(os.Getenv("LIME_TEST_SQLITE"))
	if dsn == "" || sqlitePath == "" {
		t.Skip("set LIME_TEST_POSTGRES_DSN and LIME_TEST_SQLITE to run PostgreSQL integration tests")
	}
	ctx := context.Background()

	// 清空目标测试库。
	admin, err := OpenPostgres(dsn)
	if err != nil {
		t.Fatalf("connect target: %v", err)
	}
	for _, q := range []string{`DROP SCHEMA public CASCADE`, `CREATE SCHEMA public`} {
		if _, err := admin.Exec(q); err != nil {
			t.Fatalf("reset schema %q: %v", q, err)
		}
	}
	_ = admin.Close()

	src, err := Open(sqlitePath)
	if err != nil {
		t.Fatalf("open sqlite snapshot: %v", err)
	}
	defer src.Close()
	if err := src.Migrate(); err != nil {
		t.Fatalf("migrate sqlite snapshot: %v", err)
	}

	var steps []string
	stats, err := MigrateSQLiteToPostgres(ctx, src, dsn, func(step, table string, done, total int64) {
		if len(steps) == 0 || steps[len(steps)-1] != step {
			steps = append(steps, step)
		}
	})
	if err != nil {
		t.Fatalf("migrate to postgres: %v", err)
	}
	if len(stats) == 0 {
		t.Fatal("no tables migrated")
	}
	t.Logf("migrated %d tables, steps=%v", len(stats), steps)
	for _, st := range stats {
		t.Logf("  %-28s %d rows", st.Table, st.Rows)
	}

	dst, err := OpenPostgres(dsn)
	if err != nil {
		t.Fatalf("open target: %v", err)
	}
	defer dst.Close()
	if !dst.IsPostgres() || dst.DialectName() != "postgres" {
		t.Fatalf("dialect = %q", dst.DialectName())
	}

	// 每张表源/目标行数一致（迁移本身已校验，这里再对一遍）。
	for _, st := range stats {
		var n int64
		if err := dst.QueryRow(`SELECT COUNT(*) FROM "` + strings.ReplaceAll(st.Table, `"`, `""`) + `"`).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", st.Table, err)
		}
		if n != st.Rows {
			t.Errorf("%s: postgres rows = %d, migrated = %d", st.Table, n, st.Rows)
		}
	}

	// 自增序列已重置：新建用户可以拿到不与迁移数据冲突的 ID。
	hash, _ := HashPassword("pw")
	user, err := dst.CreateUser("pg_integration_user", hash, false)
	if err != nil {
		t.Fatalf("create user after migration (sequence reset): %v", err)
	}
	if user.ID == "" {
		t.Fatal("empty user id")
	}
	if _, err := dst.CreateToken(user.ID, "integration"); err != nil {
		t.Fatalf("create token: %v", err)
	}
	if err := dst.SetSetting("pg_integration_key", "value"); err != nil {
		t.Fatalf("set setting: %v", err)
	}
	if v, err := dst.GetSetting("pg_integration_key"); err != nil || v != "value" {
		t.Fatalf("get setting = %q, %v", v, err)
	}

	// 迁移后的真实数据可读：库、用户、条目查询与搜索。
	srcLibs, err := src.ListLibraries()
	if err != nil {
		t.Fatalf("sqlite ListLibraries: %v", err)
	}
	dstLibs, err := dst.ListLibraries()
	if err != nil {
		t.Fatalf("postgres ListLibraries: %v", err)
	}
	if len(srcLibs) != len(dstLibs) {
		t.Fatalf("libraries: sqlite=%d postgres=%d", len(srcLibs), len(dstLibs))
	}
	srcUsers, err := src.ListUsers()
	if err != nil {
		t.Fatalf("sqlite ListUsers: %v", err)
	}
	dstUsers, err := dst.ListUsers()
	if err != nil {
		t.Fatalf("postgres ListUsers: %v", err)
	}
	if len(dstUsers) != len(srcUsers)+1 {
		t.Fatalf("users: sqlite=%d postgres=%d (want +1)", len(srcUsers), len(dstUsers))
	}

	query := ItemQuery{Recursive: true, SortBy: []string{"SortName"}, Limit: 50}
	srcItems, srcTotal, err := src.QueryItems(query)
	if err != nil {
		t.Fatalf("sqlite QueryItems: %v", err)
	}
	dstItems, dstTotal, err := dst.QueryItems(query)
	if err != nil {
		t.Fatalf("postgres QueryItems: %v", err)
	}
	if srcTotal != dstTotal || len(srcItems) != len(dstItems) {
		t.Fatalf("items: sqlite=%d/%d postgres=%d/%d", len(srcItems), srcTotal, len(dstItems), dstTotal)
	}
	// 文本排序依赖数据库 collation（SQLite 按字节、PostgreSQL 按库 locale），
	// 同 sort_key 的中文标题先后可能不同；这里比较集合而不是顺序。
	dstIDs := make(map[string]bool, len(dstItems))
	for _, it := range dstItems {
		dstIDs[it.ID] = true
	}
	for _, it := range srcItems {
		if !dstIDs[it.ID] {
			t.Fatalf("postgres QueryItems missing item %s", it.ID)
		}
	}
	t.Logf("verified %d libraries, %d users, %d/%d items", len(dstLibs), len(dstUsers), len(dstItems), dstTotal)

	// 有真实条目时，选第一条按标题搜索，源/目标命中应一致。
	if len(srcItems) > 0 {
		term := srcItems[0].Name
		if len([]rune(term)) > 2 {
			term = string([]rune(term)[:2])
		}
		sq := ItemQuery{Recursive: true, SearchTerm: term, Limit: 30}
		_, srcHits, err := src.QueryItems(sq)
		if err != nil {
			t.Fatalf("sqlite search: %v", err)
		}
		dstHitItems, dstHits, err := dst.QueryItems(sq)
		if err != nil {
			t.Fatalf("postgres search: %v", err)
		}
		if srcHits != dstHits {
			t.Errorf("search %q: sqlite hits=%d postgres hits=%d", term, srcHits, dstHits)
		}
		for _, it := range dstHitItems {
			if it.ID == "" {
				t.Errorf("postgres search returned empty id")
			}
		}
		t.Logf("search %q: %d hits on both sides", term, dstHits)
	}

	// 写入：新条目触发 JSON 索引触发器（item_genres / item_persons / library_persons），
	// 同时覆盖 upsert 里的 instr、标量 MAX、ON CONFLICT 改写与超 int32 的 ticks。
	newIt := &Item{
		ID:           "pgtestitem01",
		LibraryID:    dstLibs[0].ID,
		Type:         TypeMovie,
		Name:         "PG迁移测试影片",
		SortName:     "PG迁移测试影片",
		SortKey:      "zzzzpg",
		Genres:       `["剧情","科幻"]`,
		People:       `[{"Name":"测试演员","Role":"测试角色","Type":"Actor"}]`,
		RunTimeTicks: 13405020000,
		CreatedAt:    time.Now(),
	}
	if err := dst.UpsertItem(newIt); err != nil {
		t.Fatalf("postgres UpsertItem: %v", err)
	}
	got, err := dst.GetItem(newIt.ID)
	if err != nil {
		t.Fatalf("postgres GetItem: %v", err)
	}
	if got.Name != newIt.Name || got.RunTimeTicks != newIt.RunTimeTicks || got.Genres != newIt.Genres {
		t.Fatalf("upserted item = %+v", got)
	}
	if _, _, err := dst.QueryItems(ItemQuery{
		Recursive: true, Types: []string{TypeMovie}, Genres: []string{"剧情"}, Limit: 50,
	}); err != nil {
		t.Fatalf("postgres QueryItems by genre: %v", err)
	}
	hits, total, err := dst.QueryItems(ItemQuery{Recursive: true, SearchTerm: "PG迁移测试", Limit: 10})
	if err != nil {
		t.Fatalf("postgres search new item: %v", err)
	}
	if total != 1 || len(hits) != 1 || hits[0].ID != newIt.ID {
		t.Fatalf("search new item: total=%d len=%d", total, len(hits))
	}
	// 更新 people 触发 item_persons 重建，再查演员名。
	if err := dst.UpdateItemPeople(newIt.ID, `[{"Name":"测试演员","Role":"主角","Type":"Actor"}]`); err != nil {
		t.Fatalf("postgres UpdateItemPeople: %v", err)
	}
	if err := dst.UpsertItem(newIt); err != nil {
		t.Fatalf("postgres UpsertItem update: %v", err)
	}
	hits, total, err = dst.QueryItems(ItemQuery{Recursive: true, Persons: []string{"测试演员"}, Limit: 10})
	if err != nil {
		t.Fatalf("postgres QueryItems by person: %v", err)
	}
	if total < 1 || len(hits) < 1 {
		t.Fatalf("person filter found %d items, want >=1", total)
	}
	if err := dst.DeleteItem(newIt.ID); err != nil {
		t.Errorf("postgres DeleteItem: %v", err)
	}
	t.Log("postgres write path (upsert/search/person trigger/delete) ok")
}

// TestPostgresPathPrefixCollation 验证在 en_US.utf8 等非 C 排序规则的库上，
// 路径前缀范围比较仍能正确判定「子目录在根路径内」（扫描清理的越界判断）。
func TestPostgresPathPrefixCollation(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("LIME_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set LIME_TEST_POSTGRES_DSN to run PostgreSQL collation test")
	}
	db, err := OpenPostgres(dsn)
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	defer db.Close()
	var collate string
	if err := db.QueryRow(`SELECT datcollate FROM pg_database WHERE datname = current_database()`).Scan(&collate); err != nil {
		t.Fatalf("query collation: %v", err)
	}
	t.Logf("database collation = %s, pathRangeCollate = %q", collate, db.pathRangeCollate())
	insideSQL, args := db.pathsWithinSQL([]string{"/my-strm/Anime_emby", "/my-strm/热播电视剧/日漫"})
	check := func(path string, want bool) {
		t.Helper()
		q := `SELECT ` + insideSQL + ` FROM (SELECT $` + strconv.Itoa(len(args)+1) + `::text AS strm_path) t`
		qargs := append(append([]any{}, args...), path)
		var got bool
		if err := db.QueryRow(q, qargs...).Scan(&got); err != nil {
			t.Fatalf("evaluate pathsWithinSQL(%q): %v", path, err)
		}
		if got != want {
			t.Fatalf("path %q judged inside=%v, want %v (collation %s)", path, got, want, collate)
		}
	}
	check("/my-strm/Anime_emby/abc.strm", true)
	check("/my-strm/热播电视剧/日漫/x/y.strm", true)
	check("/my-strm/其他/a.strm", false)
}
