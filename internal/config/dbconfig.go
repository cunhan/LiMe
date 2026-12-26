package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DBConfig 是数据库连接配置，保存在数据目录的 database.json，供下次启动使用。
// 环境变量 LIME_DATABASE_URL 优先级最高（容器部署推荐直接用环境变量）。
//
// 用 JSON 文件而不是设置表保存：切换数据库时设置表在旧库里，新库读不到它。
type DBConfig struct {
	Engine   string `json:"engine"` // sqlite（默认）| postgres
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	Database string `json:"database,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	SSLMode  string `json:"sslmode,omitempty"`
	// URL 可选：面板允许直接填完整 DSN（postgres://...），填写后忽略以上字段。
	URL string `json:"url,omitempty"`
}

// DBConfigFile 返回 database.json 的路径。
func DBConfigFile(dataDir string) string {
	return filepath.Join(dataDir, "database.json")
}

// Normalize 补全默认值。
func (c DBConfig) Normalize() DBConfig {
	c.Engine = strings.ToLower(strings.TrimSpace(c.Engine))
	c.Host = strings.TrimSpace(c.Host)
	c.Database = strings.TrimSpace(c.Database)
	c.User = strings.TrimSpace(c.User)
	c.SSLMode = strings.ToLower(strings.TrimSpace(c.SSLMode))
	c.URL = strings.TrimSpace(c.URL)
	if c.Engine == "" {
		if c.URL != "" || c.Host != "" {
			c.Engine = "postgres"
		} else {
			c.Engine = "sqlite"
		}
	}
	if c.Engine == "postgres" {
		if c.Port == 0 {
			c.Port = 5432
		}
		if c.Host == "" && c.URL == "" {
			c.Host = "127.0.0.1"
		}
		if c.Database == "" && c.URL == "" {
			c.Database = "lime"
		}
		if c.SSLMode == "" {
			c.SSLMode = "disable"
		}
	}
	return c
}

// IsPostgres 报告是否使用 PostgreSQL。
func (c DBConfig) IsPostgres() bool {
	return c.Normalize().Engine == "postgres"
}

// DSN 返回 PostgreSQL 连接串。
func (c DBConfig) DSN() string {
	c = c.Normalize()
	if c.URL != "" {
		return c.URL
	}
	if c.Engine != "postgres" {
		return ""
	}
	u := &url.URL{
		Scheme: "postgres",
		Host:   c.Host,
		Path:   "/" + c.Database,
	}
	if c.Port > 0 {
		u.Host = fmt.Sprintf("%s:%d", c.Host, c.Port)
	}
	if c.User != "" {
		if c.Password != "" {
			u.User = url.UserPassword(c.User, c.Password)
		} else {
			u.User = url.User(c.User)
		}
	}
	q := url.Values{}
	if c.SSLMode != "" {
		q.Set("sslmode", c.SSLMode)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// RedactedDSN 返回隐藏密码后的连接串，用于日志和面板展示。
func (c DBConfig) RedactedDSN() string {
	return redactDSNPassword(c.DSN())
}

// redactDSNPassword 把 URL 中 userinfo 的密码替换为固定掩码。
// 不用 url.URL.String() 重建，因为它会把 * 转义成 %2A，面板和日志里不好看。
func redactDSNPassword(dsn string) string {
	if dsn == "" {
		return ""
	}
	schemeEnd := strings.Index(dsn, "://")
	if schemeEnd < 0 {
		return dsn
	}
	rest := dsn[schemeEnd+3:]
	at := strings.Index(rest, "@")
	if at < 0 {
		return dsn
	}
	if slash := strings.IndexAny(rest, "/?"); slash >= 0 && at > slash {
		return dsn
	}
	userinfo := rest[:at]
	colon := strings.Index(userinfo, ":")
	if colon < 0 {
		return dsn
	}
	return dsn[:schemeEnd+3] + userinfo[:colon] + ":******@" + rest[at+1:]
}

// LoadDBConfig 读取环境变量与数据目录下的 database.json。
// 优先级：LIME_DATABASE_URL > database.json > 默认 SQLite。
func LoadDBConfig(dataDir string) DBConfig {
	if envURL := strings.TrimSpace(os.Getenv("LIME_DATABASE_URL")); envURL != "" {
		engine := "postgres"
		if strings.HasPrefix(strings.ToLower(envURL), "sqlite") {
			engine = "sqlite"
		}
		return DBConfig{Engine: engine, URL: envURL}.Normalize()
	}
	raw, err := os.ReadFile(DBConfigFile(dataDir))
	if err == nil {
		var cfg DBConfig
		if jerr := json.Unmarshal(raw, &cfg); jerr == nil {
			return cfg.Normalize()
		}
	}
	return DBConfig{Engine: "sqlite"}
}

// SaveDBConfig 原子写入 database.json（权限 0600，里面有数据库密码）。
func SaveDBConfig(dataDir string, cfg DBConfig) error {
	cfg = cfg.Normalize()
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	path := DBConfigFile(dataDir)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

// DatabaseURLFromEnv 报告是否通过环境变量固定了数据库连接（面板只读提示用）。
func DatabaseURLFromEnv() bool {
	return strings.TrimSpace(os.Getenv("LIME_DATABASE_URL")) != ""
}

// EnvDatabaseURL 返回环境变量配置的数据库连接（已隐藏密码）。
func EnvDatabaseURL() string {
	raw := strings.TrimSpace(os.Getenv("LIME_DATABASE_URL"))
	if raw == "" {
		return ""
	}
	return redactDSNPassword(raw)
}

// ParsePort 解析端口字符串，空或非法时返回默认 5432。
func ParsePort(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n <= 0 || n > 65535 {
		return 5432
	}
	return n
}
