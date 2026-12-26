package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"lime/internal/config"
	"lime/internal/library"
	"lime/internal/store"
)

// TestPostgresAPISmoke 在真实 PostgreSQL 上启动完整路由并访问主要读写接口。
// 需要 LIME_TEST_POSTGRES_DSN 指向一个已经完成迁移的测试库（先跑
// internal/store 的 TestPostgresIntegration 即可）。
func TestPostgresAPISmoke(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("LIME_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set LIME_TEST_POSTGRES_DSN to run PostgreSQL API smoke test")
	}
	db, err := store.OpenPostgres(dsn)
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	defer db.Close()

	hash, _ := store.HashPassword("pw")
	admin, err := db.CreateUser("pgadmin_"+time.Now().Format("150405.000"), hash, true)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	tok, err := db.CreateToken(admin.ID, "pg-smoke")
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	cfg := config.Config{
		ServerName:   "LiMePG",
		Version:      config.DefaultVersion,
		DataDir:      t.TempDir(),
		LibraryRoots: []string{os.TempDir()},
	}
	h, _, err := New(cfg, db, log, library.New(db, log), nil, nil)
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}

	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-Emby-Token", tok)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}

	// 数据库设置页应显示当前引擎为 PostgreSQL；迁移接口拒绝重复迁移。
	rr := get("/web/api/database")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /web/api/database = %d: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if !strings.Contains(body, `"ActiveEngine":"postgres"`) {
		t.Fatalf("database status = %s", body)
	}
	req := httptest.NewRequest(http.MethodPost, "/web/api/database/migrate",
		strings.NewReader(`{"Engine":"postgres","Host":"h","Database":"d","User":"u"}`))
	req.Header.Set("X-Emby-Token", tok)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "已经在 PostgreSQL") {
		t.Fatalf("POST migrate on postgres = %d: %s", rr.Code, rr.Body.String())
	}

	firstLib, err := db.ListLibraries()
	if err != nil || len(firstLib) == 0 {
		t.Fatalf("ListLibraries = %v, %v", firstLib, err)
	}
	firstItem, _, err := db.QueryItems(store.ItemQuery{Recursive: true, Limit: 1})
	if err != nil || len(firstItem) == 0 {
		t.Fatalf("QueryItems = %v, %v", firstItem, err)
	}
	searchTerm := string([]rune(firstItem[0].Name)[:1])
	paths := []string{
		"/System/Info",
		"/System/Configuration",
		"/Library/VirtualFolders",
		"/Users/" + admin.ID + "/Items?Recursive=true&Limit=10",
		"/Items?Recursive=true&Limit=10&SortBy=SortName",
		"/Items?SearchTerm=" + url.QueryEscape(searchTerm) + "&Limit=10",
		"/Items/" + firstItem[0].ID,
		"/Items/" + firstItem[0].ID + "/Similar",
		"/Shows/" + firstItem[0].ID + "/Episodes",
		"/web/api/stats",
		"/web/api/featured",
		"/web/api/settings",
		"/web/api/libraries",
		"/web/api/users",
		"/web/api/scan",
		"/web/api/source-preference",
		"/web/api/source-name-format",
		"/web/api/segments/libraries",
		"/web/api/segments/targets",
		"/web/api/tasks/history?limit=10",
		"/web/api/playback-history",
		"/web/api/login-log",
		"/web/api/attention",
		"/web/api/scrape/failures?limit=5",
		"/web/api/images/backdrops",
		"/web/api/images/posters",
		"/web/api/images/stills",
		"/web/api/sessions",
		"/web/api/access-control",
		"/web/api/ui-config",
		"/web/api/logs?limit=20",
	}
	failed := 0
	for _, p := range paths {
		rr := get(p)
		if rr.Code != http.StatusOK {
			failed++
			msg := strings.TrimSpace(rr.Body.String())
			if len(msg) > 240 {
				msg = msg[:240] + "…"
			}
			t.Errorf("GET %s = %d: %s", p, rr.Code, msg)
			continue
		}
		if ct := rr.Header().Get("Content-Type"); ct != "" && !strings.Contains(ct, "json") &&
			!strings.Contains(ct, "mpegurl") && !strings.Contains(ct, "text/plain") {
			// 媒体接口可能直接返回二进制/图片，不在此断言内容。
		}
	}
	if failed == 0 {
		t.Logf("postgres API smoke: %d endpoints OK", len(paths))
	}

	// 写接口：设置保存、用户媒体库访问、条目删除/恢复类不在冒烟范围，只验证设置与库读取。
	req = httptest.NewRequest(http.MethodPut, "/web/api/settings", strings.NewReader(`{"RealtimeMonitor":false}`))
	req.Header.Set("X-Emby-Token", tok)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("PUT settings = %d: %s", rr.Code, rr.Body.String())
	}

	// 备份接口在 PostgreSQL 下应明确拒绝并提示 pg_dump。
	req = httptest.NewRequest(http.MethodPost, "/web/api/backup", nil)
	req.Header.Set("X-Emby-Token", tok)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "pg_dump") {
		t.Fatalf("POST backup on postgres = %d: %s", rr.Code, rr.Body.String())
	}
}

// TestPostgresMigrationAPI 走完整的 HTTP 迁移流程：空目标库 → POST 启迁移 →
// 轮询进度 → 自动切换 database.json。需要 LIME_TEST_POSTGRES_DSN 指向专用测试库
// （会清空 public schema）。
func TestPostgresMigrationAPI(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("LIME_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("set LIME_TEST_POSTGRES_DSN to run PostgreSQL migration API test")
	}
	t.Setenv("LIME_DATABASE_URL", "")
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	port := 5432
	if p := u.Port(); p != "" {
		port, err = strconv.Atoi(p)
		if err != nil {
			t.Fatalf("bad port %q", p)
		}
	}
	password, _ := u.User.Password()
	sslMode := u.Query().Get("sslmode")
	if sslMode == "" {
		sslMode = "disable"
	}

	// 清空目标库，确保迁移看到的是空库。
	pg, err := store.OpenPostgres(dsn)
	if err != nil {
		t.Fatalf("connect target: %v", err)
	}
	for _, q := range []string{`DROP SCHEMA public CASCADE`, `CREATE SCHEMA public`} {
		if _, err := pg.Exec(q); err != nil {
			t.Fatalf("reset schema: %v", err)
		}
	}
	_ = pg.Close()

	env := newTestEnv(t)
	hash, _ := store.HashPassword("pw")
	admin, err := env.db.CreateUser("admin", hash, true)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := env.db.CreateToken(admin.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := env.db.CreateLibrary("电影", []string{os.TempDir()}, "movies")
	if err != nil {
		t.Fatal(err)
	}
	if err := env.db.UpsertItem(&store.Item{
		ID: "mig-api-1", LibraryID: lib.ID, Type: store.TypeMovie, Name: "迁移接口测试",
		SortName: "迁移接口测试", Genres: `["剧情"]`, CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Emby-Token", tok)
		rr := httptest.NewRecorder()
		env.handler.ServeHTTP(rr, req)
		return rr
	}

	payload := map[string]any{
		"Engine": "postgres", "Host": u.Hostname(), "Port": port,
		"Database": strings.TrimPrefix(u.Path, "/"), "User": u.User.Username(),
		"Password": password, "SSLMode": sslMode, "SwitchAfter": true,
	}
	raw, _ := json.Marshal(payload)
	rr := do(http.MethodPost, "/web/api/database/migrate", string(raw))
	if rr.Code != http.StatusAccepted {
		t.Fatalf("POST migrate = %d: %s", rr.Code, rr.Body.String())
	}

	var final databaseMigrateStatus
	deadline := time.Now().Add(60 * time.Second)
	for {
		rr = do(http.MethodGet, "/web/api/database/migrate", "")
		if rr.Code != http.StatusOK {
			t.Fatalf("GET migrate = %d: %s", rr.Code, rr.Body.String())
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &final); err != nil {
			t.Fatal(err)
		}
		if !final.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("migration timeout: %+v", final)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if final.Error != "" {
		t.Fatalf("migration failed: %s", final.Error)
	}
	if final.Step != "done" || !final.Switched || len(final.Tables) == 0 {
		t.Fatalf("migration final = %+v", final)
	}
	if final.Done == 0 {
		t.Log("warning: migrated zero rows")
	}

	// database.json 已切到 PG；重启前运行实例仍是 SQLite。
	cfg := config.LoadDBConfig(env.cfg.DataDir)
	if !cfg.IsPostgres() || cfg.Host != u.Hostname() || cfg.Port != port ||
		cfg.Database != strings.TrimPrefix(u.Path, "/") || cfg.User != u.User.Username() {
		t.Fatalf("switched config = %+v", cfg)
	}
	rr = do(http.MethodGet, "/web/api/database", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET database = %d", rr.Code)
	}
	var status databaseSettingsResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.ActiveEngine != "sqlite" || status.Config.Engine != "postgres" || status.Source != "file" {
		t.Fatalf("status after migration = %+v", status)
	}

	// 目标库里有迁移过去的数据。
	pg, err = store.OpenPostgres(dsn)
	if err != nil {
		t.Fatalf("open migrated target: %v", err)
	}
	defer pg.Close()
	it, err := pg.GetItem("mig-api-1")
	if err != nil || it.Name != "迁移接口测试" {
		t.Fatalf("migrated item = %+v, %v", it, err)
	}
	if _, err := pg.GetUserByName("admin"); err != nil {
		t.Fatalf("migrated admin missing: %v", err)
	}
	t.Logf("migration API flow ok: %d tables, %d rows", len(final.Tables), final.Done)
}
