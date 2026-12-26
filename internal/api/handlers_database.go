package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"lime/internal/config"
	"lime/internal/store"
)

// databaseMigrateStatus 是 SQLite → PostgreSQL 数据迁移的实时状态。
type databaseMigrateStatus struct {
	Running    bool                  `json:"Running"`
	Step       string                `json:"Step"`
	Table      string                `json:"Table"`
	Done       int64                 `json:"Done"`
	Total      int64                 `json:"Total"`
	StartedAt  int64                 `json:"StartedAt"`
	FinishedAt int64                 `json:"FinishedAt"`
	Error      string                `json:"Error,omitempty"`
	Message    string                `json:"Message,omitempty"`
	Switched   bool                  `json:"Switched,omitempty"`
	Tables     []store.CopyTableStat `json:"Tables,omitempty"`
}

// databaseSettingsResponse 是数据库设置页初始化的数据。
type databaseSettingsResponse struct {
	ActiveEngine string                `json:"ActiveEngine"`
	Dialect      string                `json:"Dialect"`
	Source       string                `json:"Source"` // default | file | env
	EnvLocked    bool                  `json:"EnvLocked"`
	EnvURL       string                `json:"EnvURL,omitempty"`
	ConfigFile   string                `json:"ConfigFile"`
	SQLitePath   string                `json:"SQLitePath"`
	Config       databaseConfigPayload `json:"Config"`
	Migration    databaseMigrateStatus `json:"Migration"`
}

type databaseConfigPayload struct {
	Engine      string `json:"Engine"`
	Host        string `json:"Host"`
	Port        int    `json:"Port"`
	Database    string `json:"Database"`
	User        string `json:"User"`
	PasswordSet bool   `json:"PasswordSet"`
	SSLMode     string `json:"SSLMode"`
	URL         string `json:"URL,omitempty"`
}

type databaseConfigRequest struct {
	Engine   string `json:"Engine"`
	Host     string `json:"Host"`
	Port     int    `json:"Port"`
	Database string `json:"Database"`
	User     string `json:"User"`
	Password string `json:"Password"`
	SSLMode  string `json:"SSLMode"`
	URL      string `json:"URL"`
	// SwitchAfter 仅迁移接口使用：迁移成功后把 database.json 指到 PostgreSQL。
	SwitchAfter bool `json:"SwitchAfter"`
}

func (h *Handler) databaseStatusPayload() databaseSettingsResponse {
	fileCfg := config.LoadDBConfig(h.cfg.DataDir)
	// LoadDBConfig 会应用环境变量；为了显示「文件里保存的目标配置」，
	// 这里单独读 database.json（环境变量锁定时 UI 会提示只读）。
	saved := readSavedDBConfig(h.cfg.DataDir)
	active := h.db.DialectName()
	source := "default"
	if config.DatabaseURLFromEnv() {
		source = "env"
	} else if savedLoaded(h.cfg.DataDir) {
		source = "file"
	}
	cfg := saved
	if cfg.Engine == "" {
		cfg = fileCfg
	}
	sqlitePath := h.cfg.DBPath
	if sqlitePath == "" {
		sqlitePath = h.cfg.DataDir + "/lime.db"
	}
	resp := databaseSettingsResponse{
		ActiveEngine: active,
		Dialect:      active,
		Source:       source,
		EnvLocked:    config.DatabaseURLFromEnv(),
		EnvURL:       config.EnvDatabaseURL(),
		ConfigFile:   config.DBConfigFile(h.cfg.DataDir),
		SQLitePath:   sqlitePath,
		Config: databaseConfigPayload{
			Engine:      cfg.Engine,
			Host:        cfg.Host,
			Port:        cfg.Port,
			Database:    cfg.Database,
			User:        cfg.User,
			PasswordSet: cfg.Password != "",
			SSLMode:     cfg.SSLMode,
			URL:         redactURLPassword(cfg.URL),
		},
		Migration: h.databaseMigrateSnapshot(),
	}
	if resp.Config.Engine == "" {
		resp.Config.Engine = "sqlite"
	}
	if resp.Config.Engine == "postgres" {
		resp.Config.Port = cfg.Normalize().Port
	}
	return resp
}

func readSavedDBConfig(dataDir string) config.DBConfig {
	// 读取文件但不让环境变量覆盖；SaveDBConfig 写入的格式和 LoadDBConfig 一致。
	raw, err := os.ReadFile(config.DBConfigFile(dataDir))
	if err != nil || len(raw) == 0 {
		return config.DBConfig{}
	}
	var cfg config.DBConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return config.DBConfig{}
	}
	return cfg.Normalize()
}

func savedLoaded(dataDir string) bool {
	raw, err := os.ReadFile(config.DBConfigFile(dataDir))
	return err == nil && len(raw) > 0
}

func (h *Handler) databaseMigrateSnapshot() databaseMigrateStatus {
	h.dbMigrateMu.Lock()
	defer h.dbMigrateMu.Unlock()
	st := h.dbMigrateState
	if len(st.Tables) > 0 {
		st.Tables = append([]store.CopyTableStat(nil), st.Tables...)
	}
	return st
}

func (h *Handler) setDatabaseMigrateState(fn func(*databaseMigrateStatus)) {
	h.dbMigrateMu.Lock()
	fn(&h.dbMigrateState)
	h.dbMigrateMu.Unlock()
}

// reqDBConfig 把请求字段合并成完整配置；密码留空或掩码时沿用已保存的密码。
func reqDBConfig(req databaseConfigRequest, saved config.DBConfig) (config.DBConfig, error) {
	engine := strings.ToLower(strings.TrimSpace(req.Engine))
	if engine == "" {
		engine = "postgres"
	}
	cfg := config.DBConfig{
		Engine:   engine,
		Host:     strings.TrimSpace(req.Host),
		Port:     req.Port,
		Database: strings.TrimSpace(req.Database),
		User:     strings.TrimSpace(req.User),
		Password: req.Password,
		SSLMode:  strings.TrimSpace(req.SSLMode),
		URL:      strings.TrimSpace(req.URL),
	}
	if strings.Contains(cfg.URL, "******") {
		// 面板回显的是掩码连接串：未重填就沿用已保存的完整 URL。
		if saved.URL != "" {
			cfg.URL = saved.URL
		} else {
			return cfg, errBadRequest("连接串里的密码已被隐藏，请重新填写完整连接串")
		}
	}
	if cfg.Password == "" || cfg.Password == maskedSecret {
		// 只有连接目标没换时才沿用旧密码，避免把 A 库密码发给 B 主机。
		if saved.Password != "" && (saved.Host == cfg.Host || cfg.Host == "") &&
			(saved.User == cfg.User || cfg.User == "") &&
			(saved.Database == cfg.Database || cfg.Database == "") {
			cfg.Password = saved.Password
		}
	}
	cfg = cfg.Normalize()
	if engine == "sqlite" {
		return cfg, nil
	}
	if engine != "postgres" {
		return cfg, errBadRequest("数据库类型只能是 sqlite 或 postgres")
	}
	if cfg.URL == "" {
		if cfg.Host == "" || cfg.Database == "" || cfg.User == "" {
			return cfg, errBadRequest("请填写 PostgreSQL 主机、数据库名和用户名")
		}
	}
	if err := store.ValidatePostgresDSN(cfg.DSN()); err != nil {
		return cfg, errBadRequest("PostgreSQL 连接串无效: " + err.Error())
	}
	return cfg, nil
}

type badRequestError string

func (e badRequestError) Error() string { return string(e) }
func errBadRequest(msg string) error    { return badRequestError(msg) }

func redactURLPassword(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	d := config.DBConfig{Engine: "postgres", URL: raw}.Normalize()
	return d.RedactedDSN()
}

// webDatabase 对应 GET /web/api/database：当前引擎、配置文件、迁移状态。
func (h *Handler) webDatabase(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAdmin(w, r); !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, h.databaseStatusPayload())
	case http.MethodPut:
		h.webDatabaseSave(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (h *Handler) webDatabaseSave(w http.ResponseWriter, r *http.Request) {
	var req databaseConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	saved := readSavedDBConfig(h.cfg.DataDir)
	cfg, err := reqDBConfig(req, saved)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := config.SaveDBConfig(h.cfg.DataDir, cfg); err != nil {
		writeError(w, http.StatusInternalServerError, "保存配置失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"OK":              true,
		"RestartRequired": true,
		"Message":         "数据库配置已保存，重启 LiMe 后生效",
		"Config":          h.databaseStatusPayload().Config,
	})
}

// webDatabaseTest 对应 POST /web/api/database/test：测试 PostgreSQL 连通性。
func (h *Handler) webDatabaseTest(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAdmin(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req databaseConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.ToLower(strings.TrimSpace(req.Engine)) == "sqlite" {
		writeJSON(w, http.StatusOK, map[string]any{
			"OK":      true,
			"Message": "SQLite 为内置数据库，无需连接测试",
		})
		return
	}
	cfg, err := reqDBConfig(req, readSavedDBConfig(h.cfg.DataDir))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	res, err := store.TestPostgresConnection(ctx, cfg.DSN())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"OK":      false,
			"Message": "连接失败: " + friendlyDBError(err),
		})
		return
	}
	msg := "连接成功"
	if res.Migrated {
		msg += "，目标库已有 LiMe 表结构"
	}
	if res.HasData {
		msg += "，但已有业务数据（迁移要求目标库业务表为空）"
	} else if res.Migrated {
		msg += "，业务表为空，可以迁移"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"OK":       true,
		"Message":  msg,
		"Result":   res,
		"Redacted": cfg.RedactedDSN(),
	})
}

func friendlyDBError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return msg
}

// webDatabaseMigrate 对应 POST/GET /web/api/database/migrate：
// POST 启动迁移（后台执行、轮询 GET 取进度），GET 查询进度。
func (h *Handler) webDatabaseMigrate(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAdmin(w, r); !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, h.databaseMigrateSnapshot())
	case http.MethodPost:
		h.startDatabaseMigration(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (h *Handler) startDatabaseMigration(w http.ResponseWriter, r *http.Request) {
	if h.db.IsPostgres() {
		writeError(w, http.StatusBadRequest, "当前已经在 PostgreSQL 上运行，无需再迁移；如需回到 SQLite，请把数据库类型改为 SQLite 并保存后重启")
		return
	}
	var req databaseConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	req.Engine = "postgres"
	cfg, err := reqDBConfig(req, readSavedDBConfig(h.cfg.DataDir))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	h.dbMigrateMu.Lock()
	if h.dbMigrateState.Running {
		h.dbMigrateMu.Unlock()
		writeError(w, http.StatusConflict, "已有迁移任务正在进行")
		return
	}
	h.dbMigrateState = databaseMigrateStatus{
		Running:   true,
		Step:      "prepare",
		StartedAt: time.Now().Unix(),
		Message:   "正在连接目标 PostgreSQL…",
	}
	h.dbMigrateMu.Unlock()

	dsn := cfg.DSN()
	switchAfter := req.SwitchAfter
	// 放在独立 goroutine 里执行：大库迁移可能耗时数分钟，HTTP 请求立即返回。
	go h.runDatabaseMigration(cfg, dsn, switchAfter)
	writeJSON(w, http.StatusAccepted, h.databaseMigrateSnapshot())
}

func (h *Handler) runDatabaseMigration(cfg config.DBConfig, dsn string, switchAfter bool) {
	ctx := context.Background()
	progress := func(step, table string, done, total int64) {
		h.setDatabaseMigrateState(func(st *databaseMigrateStatus) {
			st.Step = step
			st.Table = table
			st.Done = done
			st.Total = total
			switch step {
			case "prepare":
				st.Message = "正在连接目标 PostgreSQL…"
			case "schema":
				st.Message = "正在目标库创建表结构…"
			case "copy":
				st.Message = "正在复制数据…"
			case "verify":
				st.Message = "正在校验行数与自增序列…"
			case "done":
				st.Message = "迁移完成"
			}
		})
	}
	stats, err := store.MigrateSQLiteToPostgres(ctx, h.db, dsn, progress)
	now := time.Now().Unix()
	h.setDatabaseMigrateState(func(st *databaseMigrateStatus) {
		st.Running = false
		st.FinishedAt = now
		st.Tables = stats
		if err != nil {
			st.Error = err.Error()
			st.Message = "迁移失败：" + err.Error()
			if st.Step == "" {
				st.Step = "error"
			}
			return
		}
		st.Step = "done"
		st.Message = "数据迁移完成"
		if switchAfter {
			if serr := config.SaveDBConfig(h.cfg.DataDir, cfg); serr != nil {
				st.Error = "迁移成功，但保存配置失败: " + serr.Error()
				st.Message = "数据已迁移，但保存配置失败：" + serr.Error()
				return
			}
			st.Switched = true
			st.Message = "迁移完成，数据库配置已切换到 PostgreSQL；请重启 LiMe 以启用新数据库"
		} else {
			st.Message = "迁移完成；保存数据库配置并重启 LiMe 后即可使用 PostgreSQL"
		}
	})
	h.log.Info("sqlite to postgres migration finished", "err", err, "tables", len(stats))
}
