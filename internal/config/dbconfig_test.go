package config

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestDBConfigDSN(t *testing.T) {
	c := DBConfig{
		Engine:   "postgres",
		Host:     "db.local",
		Port:     5433,
		Database: "lime",
		User:     "lime user",
		Password: "p@ss/word?",
		SSLMode:  "require",
	}.Normalize()
	dsn := c.DSN()
	if !strings.HasPrefix(dsn, "postgres://") {
		t.Fatalf("dsn = %q", dsn)
	}
	if !strings.Contains(dsn, "db.local:5433") || !strings.Contains(dsn, "sslmode=require") {
		t.Fatalf("dsn = %q", dsn)
	}
	if strings.Contains(dsn, "p@ss/word?") {
		t.Fatalf("password should be URL-escaped: %q", dsn)
	}
	red := c.RedactedDSN()
	if strings.Contains(red, "p@ss") || strings.Contains(red, "p%40ss") {
		t.Fatalf("redacted dsn leaks password: %q", red)
	}
	if !strings.Contains(red, "******") {
		t.Fatalf("redacted dsn missing mask: %q", red)
	}

	raw := DBConfig{Engine: "postgres", URL: "postgresql://u:p@h:5432/db"}.Normalize()
	if raw.DSN() != "postgresql://u:p@h:5432/db" {
		t.Fatalf("raw url changed: %q", raw.DSN())
	}
	if strings.Contains(raw.RedactedDSN(), ":p@") {
		t.Fatalf("raw url redacted leaks password: %q", raw.RedactedDSN())
	}

	sqlite := DBConfig{}.Normalize()
	if sqlite.Engine != "sqlite" || sqlite.IsPostgres() || sqlite.DSN() != "" {
		t.Fatalf("sqlite defaults = %+v dsn=%q", sqlite, sqlite.DSN())
	}
}

func TestDBConfigSaveLoadAndEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LIME_DATABASE_URL", "")
	if got := LoadDBConfig(dir); got.Engine != "sqlite" {
		t.Fatalf("default = %+v", got)
	}
	cfg := DBConfig{Engine: "postgres", Host: "127.0.0.1", Port: 5432, Database: "lime", User: "lime", Password: "secret", SSLMode: "disable"}
	if err := SaveDBConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(DBConfigFile(dir)); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		// Windows 上 os.Chmod 只映射只读属性，不表达 POSIX 权限位。
		t.Fatalf("config file permissions too open: %v", info.Mode().Perm())
	}
	loaded := LoadDBConfig(dir)
	if !loaded.IsPostgres() || loaded.Host != "127.0.0.1" || loaded.Password != "secret" {
		t.Fatalf("loaded = %+v", loaded)
	}
	// 环境变量优先于文件。
	t.Setenv("LIME_DATABASE_URL", "postgres://envuser:envpw@envhost:5432/envdb")
	fromEnv := LoadDBConfig(dir)
	if !fromEnv.IsPostgres() || fromEnv.URL == "" || !strings.Contains(fromEnv.DSN(), "envhost") {
		t.Fatalf("env config = %+v", fromEnv)
	}
	if !DatabaseURLFromEnv() {
		t.Fatal("DatabaseURLFromEnv should be true")
	}
	if strings.Contains(EnvDatabaseURL(), "envpw") {
		t.Fatalf("EnvDatabaseURL leaks password: %q", EnvDatabaseURL())
	}
}
