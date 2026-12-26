package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"lime/internal/config"
	"lime/internal/store"
)

func TestWebDatabaseSettingsAndMigrationGuards(t *testing.T) {
	t.Setenv("LIME_DATABASE_URL", "")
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
	do := func(method, path, body string) *httptest.ResponseRecorder {
		var rd *bytes.Reader
		if body != "" {
			rd = bytes.NewReader([]byte(body))
		} else {
			rd = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rd)
		req.Header.Set("X-Emby-Token", tok)
		rr := httptest.NewRecorder()
		env.handler.ServeHTTP(rr, req)
		return rr
	}

	// 未登录不可访问。
	req := httptest.NewRequest(http.MethodGet, "/web/api/database", nil)
	rr := httptest.NewRecorder()
	env.handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("unauth GET database = %d", rr.Code)
	}

	var status databaseSettingsResponse
	rr = do(http.MethodGet, "/web/api/database", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET database = %d: %s", rr.Code, rr.Body.String())
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.ActiveEngine != "sqlite" || status.Source != "default" || status.Config.Engine != "sqlite" {
		t.Fatalf("initial status = %+v", status)
	}
	if status.ConfigFile != config.DBConfigFile(env.cfg.DataDir) || status.SQLitePath == "" {
		t.Fatalf("paths = %q / %q", status.ConfigFile, status.SQLitePath)
	}

	// 保存 PostgreSQL 配置（字段方式）。
	rr = do(http.MethodPut, "/web/api/database",
		`{"Engine":"postgres","Host":"127.0.0.1","Port":5433,"Database":"lime","User":"lime","Password":"secret","SSLMode":"require"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT database = %d: %s", rr.Code, rr.Body.String())
	}
	var saved map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved["RestartRequired"] != true {
		t.Fatalf("save response = %+v", saved)
	}
	savedCfg := env.api.databaseStatusPayload()
	if savedCfg.Source != "file" || savedCfg.Config.Engine != "postgres" ||
		savedCfg.Config.Host != "127.0.0.1" || savedCfg.Config.Port != 5433 ||
		savedCfg.Config.User != "lime" || !savedCfg.Config.PasswordSet {
		t.Fatalf("after save status = %+v", savedCfg)
	}

	// 密码留空沿用旧值；换主机则不沿用。
	rr = do(http.MethodPut, "/web/api/database",
		`{"Engine":"postgres","Host":"127.0.0.1","Port":5433,"Database":"lime","User":"lime","Password":"","SSLMode":"require"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT keep password = %d: %s", rr.Code, rr.Body.String())
	}
	loaded := config.LoadDBConfig(env.cfg.DataDir)
	if loaded.Password != "secret" || loaded.Port != 5433 || loaded.SSLMode != "require" {
		t.Fatalf("kept config = %+v", loaded)
	}
	if strings.Contains(loaded.RedactedDSN(), "secret") || !strings.Contains(loaded.RedactedDSN(), "******") {
		t.Fatalf("redacted dsn = %q", loaded.RedactedDSN())
	}
	rr = do(http.MethodPut, "/web/api/database",
		`{"Engine":"postgres","Host":"other.host","Port":5433,"Database":"lime","User":"lime","Password":"","SSLMode":"require"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT new host = %d: %s", rr.Code, rr.Body.String())
	}
	if got := config.LoadDBConfig(env.cfg.DataDir); got.Password != "" {
		t.Fatalf("password leaked to new host: %+v", got)
	}

	// URL 方式：回显掩码，原样保存不把掩码写进配置。
	rr = do(http.MethodPut, "/web/api/database",
		`{"Engine":"postgres","URL":"postgres://u:pw@db.local:5432/lime?sslmode=disable"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT url = %d: %s", rr.Code, rr.Body.String())
	}
	status = env.api.databaseStatusPayload()
	if status.Config.URL == "" || strings.Contains(status.Config.URL, "pw") || !strings.Contains(status.Config.URL, "******") {
		t.Fatalf("url echo = %q", status.Config.URL)
	}
	body, _ := json.Marshal(map[string]any{
		"Engine": "postgres", "URL": status.Config.URL,
	})
	rr = do(http.MethodPut, "/web/api/database", string(body))
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT masked url = %d: %s", rr.Code, rr.Body.String())
	}
	if got := config.LoadDBConfig(env.cfg.DataDir); got.URL != "postgres://u:pw@db.local:5432/lime?sslmode=disable" {
		t.Fatalf("saved url = %q", got.URL)
	}

	// 校验：缺字段 / 非法类型。
	if rr = do(http.MethodPut, "/web/api/database", `{"Engine":"postgres","Host":"","Database":"","User":""}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("PUT missing fields = %d: %s", rr.Code, rr.Body.String())
	}
	if rr = do(http.MethodPut, "/web/api/database", `{"Engine":"oracle"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("PUT bad engine = %d: %s", rr.Code, rr.Body.String())
	}

	// 测试连接：SQLite 直接返回成功；PostgreSQL 缺字段报错。
	rr = do(http.MethodPost, "/web/api/database/test", `{"Engine":"sqlite"}`)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "无需连接测试") {
		t.Fatalf("POST test sqlite = %d: %s", rr.Code, rr.Body.String())
	}
	if rr = do(http.MethodPost, "/web/api/database/test", `{"Engine":"postgres","Host":""}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("POST test postgres missing = %d: %s", rr.Code, rr.Body.String())
	}

	// 迁移：GET 默认空闲；缺字段被拒；SQLite 运行中可启动但目标缺失会立即失败（不落配置）。
	rr = do(http.MethodGet, "/web/api/database/migrate", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"Running":false`) {
		t.Fatalf("GET migrate = %d: %s", rr.Code, rr.Body.String())
	}
	if rr = do(http.MethodPost, "/web/api/database/migrate", `{"Engine":"postgres","Host":""}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("POST migrate missing = %d: %s", rr.Code, rr.Body.String())
	}

	// 切回 SQLite。
	rr = do(http.MethodPut, "/web/api/database", `{"Engine":"sqlite"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT sqlite = %d: %s", rr.Code, rr.Body.String())
	}
	if got := config.LoadDBConfig(env.cfg.DataDir); got.Engine != "sqlite" || got.IsPostgres() {
		t.Fatalf("sqlite config = %+v", got)
	}
	raw, err := os.ReadFile(config.DBConfigFile(env.cfg.DataDir))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "pw") || strings.Contains(string(raw), "secret") {
		t.Fatalf("sqlite config still has visible secrets: %s", raw)
	}
}

func TestWebDatabaseEnvLocked(t *testing.T) {
	t.Setenv("LIME_DATABASE_URL", "postgres://envuser:envsecret@envhost:5432/envdb?sslmode=disable")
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
	req := httptest.NewRequest(http.MethodGet, "/web/api/database", nil)
	req.Header.Set("X-Emby-Token", tok)
	rr := httptest.NewRecorder()
	env.handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", rr.Code, rr.Body.String())
	}
	var status databaseSettingsResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.EnvLocked || status.Source != "env" {
		t.Fatalf("env status = %+v", status)
	}
	if status.EnvURL == "" || strings.Contains(status.EnvURL, "envsecret") || !strings.Contains(status.EnvURL, "******") {
		t.Fatalf("env url = %q", status.EnvURL)
	}
	if status.Config.URL == "" || strings.Contains(status.Config.URL, "envsecret") {
		t.Fatalf("config url = %q", status.Config.URL)
	}
}
