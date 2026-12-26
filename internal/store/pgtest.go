package store

import (
	"context"
	"database/sql"
	"errors"
)

// PGTestResult 是面板「测试连接」的结果。
type PGTestResult struct {
	Version        string `json:"Version"`
	Database       string `json:"Database"`
	Migrated       bool   `json:"Migrated"`
	MigrationCount int    `json:"MigrationCount"`
	ItemCount      int64  `json:"ItemCount"`
	HasData        bool   `json:"HasData"`
}

// TestPostgresConnection 连接目标 PostgreSQL 并检查连通性、是否已有 LiMe 表结构
// 以及是否已经写入业务数据（迁移要求目标业务表为空）。
func TestPostgresConnection(ctx context.Context, dsn string) (*PGTestResult, error) {
	db, err := OpenPostgres(dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	var ver, dbname sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT version()`).Scan(&ver); err != nil {
		return nil, err
	}
	_ = db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&dbname)
	res := &PGTestResult{Version: ver.String, Database: dbname.String}

	var hasMig bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_name = 'schema_migrations')`).Scan(&hasMig); err == nil && hasMig {
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&res.MigrationCount)
		res.Migrated = res.MigrationCount > 0
	}
	var hasItems bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_name = 'items')`).Scan(&hasItems); err == nil && hasItems {
		var n sql.NullInt64
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items`).Scan(&n); err == nil {
			res.ItemCount = n.Int64
			res.HasData = n.Int64 > 0
		}
	}
	if res.HasData {
		return res, nil
	}
	// 检查除 schema_migrations 外是否有其他业务表有数据。
	if hasMig {
		rows, err := db.QueryContext(ctx, `
SELECT table_name FROM information_schema.tables
WHERE table_schema = current_schema() AND table_type = 'BASE TABLE' AND table_name <> 'schema_migrations'`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var tbl string
				if err := rows.Scan(&tbl); err != nil {
					break
				}
				var n int64
				if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+quoteIdent(tbl)+`"`).Scan(&n); err == nil && n > 0 {
					res.HasData = true
					break
				}
			}
		}
	}
	return res, nil
}

// ValidatePostgresDSN 仅解析连接串格式（不发网络请求）。
func ValidatePostgresDSN(dsn string) error {
	if dsn == "" {
		return errors.New("PostgreSQL 连接信息不完整")
	}
	_, err := newPGRewriteConnector(dsn)
	return err
}
