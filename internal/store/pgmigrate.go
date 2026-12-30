package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// CopyTableStat 是单张表从 SQLite 迁移到 PostgreSQL 的结果。
type CopyTableStat struct {
	Table string `json:"Table"`
	Rows  int64  `json:"Rows"`
}

// CopyProgress 汇报迁移阶段：step 为 prepare/schema/copy/verify/done，
// 复制阶段带当前表名与已完成行数 / 总行数。
type CopyProgress func(step, table string, done, total int64)

// MigrateSQLiteToPostgres 把当前 SQLite 数据库的数据完整复制到目标 PostgreSQL。
// 会先在目标库执行建表迁移；目标库业务表必须为空，避免覆盖已有数据。
// 复制在 SQLite 只读事务快照里读取，数据一致；目标端整库单事务写入，
// 失败整体回滚，可以直接重试。
func MigrateSQLiteToPostgres(ctx context.Context, src *DB, dsn string, progress CopyProgress) ([]CopyTableStat, error) {
	if src == nil || src.IsPostgres() {
		return nil, fmt.Errorf("源数据库必须是 SQLite")
	}
	report := func(step, table string, done, total int64) {
		if progress != nil {
			progress(step, table, done, total)
		}
	}
	report("prepare", "", 0, 0)

	dst, err := OpenPostgres(dsn)
	if err != nil {
		return nil, fmt.Errorf("连接目标 PostgreSQL 失败: %w", err)
	}
	defer dst.Close()

	report("schema", "", 0, 0)
	if err := dst.Migrate(); err != nil {
		return nil, fmt.Errorf("目标数据库建表失败: %w", err)
	}

	// 源库以只读事务开启快照，避免复制期间扫描/刮削写入造成数据不一致。
	stx, err := src.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 快照失败: %w", err)
	}
	defer func() { _ = stx.Rollback() }()

	// 两端共有的表：自动排除 SQLite 的 FTS 虚拟表/影子表、sqlite_sequence。
	srcTables, err := sqliteTableNames(ctx, stx)
	if err != nil {
		return nil, fmt.Errorf("读取 SQLite 表列表失败: %w", err)
	}
	dstTables, err := postgresTableNames(ctx, dst)
	if err != nil {
		return nil, fmt.Errorf("读取 PostgreSQL 表列表失败: %w", err)
	}
	tables := make([]string, 0, len(srcTables))
	present := make(map[string]bool, len(dstTables))
	for _, t := range dstTables {
		present[t] = true
	}
	for _, t := range srcTables {
		if t == "schema_migrations" {
			continue
		}
		if present[t] {
			tables = append(tables, t)
		}
	}

	// 目标库必须为空（schema_migrations 除外）。
	for _, t := range tables {
		var n int64
		if err := dst.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+quoteIdent(t)+`"`).Scan(&n); err != nil {
			return nil, fmt.Errorf("检查目标表 %s 失败: %w", t, err)
		}
		if n > 0 {
			return nil, fmt.Errorf("目标 PostgreSQL 的 %s 表已有 %d 行数据，请先清空目标库再迁移", t, n)
		}
	}

	// 按外键依赖排序：被引用的表先写入。
	ordered, err := orderTablesByFK(ctx, dst, tables)
	if err != nil {
		return nil, err
	}

	// 复制期间先移除触发器，否则写入 items/playstates 等表会触发派生表更新，
	// 随后再复制派生表时出现重复或冲突。复制完后再统一重建。
	if err := dropAllPgTriggers(dst); err != nil {
		return nil, fmt.Errorf("准备目标库触发器失败: %w", err)
	}

	// 统计源库行数用于进度显示。
	counts := make(map[string]int64, len(ordered))
	var totalRows int64
	for _, t := range ordered {
		var n int64
		if err := stx.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+quoteIdent(t)+`"`).Scan(&n); err != nil {
			return nil, fmt.Errorf("统计源表 %s 行数失败: %w", t, err)
		}
		counts[t] = n
		totalRows += n
	}

	tx, err := dst.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启目标事务失败: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	stats := make([]CopyTableStat, 0, len(ordered))
	var doneRows int64
	const batchSize = 400
	for _, table := range ordered {
		report("copy", table, doneRows, totalRows)
		srcCols, err := sqliteTableColumns(ctx, stx, table)
		if err != nil {
			return nil, err
		}
		dstCols, err := postgresTableColumns(ctx, dst, table)
		if err != nil {
			return nil, err
		}
		cols := make([]string, 0, len(srcCols))
		for _, c := range srcCols {
			if dstCols[c] {
				cols = append(cols, c)
			}
		}
		if len(cols) == 0 {
			continue
		}

		colList := make([]string, len(cols))
		for i, c := range cols {
			colList[i] = `"` + quoteIdent(c) + `"`
		}
		selectSQL := `SELECT ` + strings.Join(colList, ",") + ` FROM "` + quoteIdent(table) + `"`
		rows, err := stx.QueryContext(ctx, selectSQL)
		if err != nil {
			return nil, fmt.Errorf("读取源表 %s 失败: %w", table, err)
		}

		rowVals := make([]any, len(cols))
		scanDest := make([]any, len(cols))
		for i := range rowVals {
			scanDest[i] = &rowVals[i]
		}
		batch := make([][]any, 0, batchSize)
		var copied int64
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			if err := insertBatch(ctx, tx, table, colList, batch); err != nil {
				return err
			}
			batch = batch[:0]
			return nil
		}
		for rows.Next() {
			if err := rows.Scan(scanDest...); err != nil {
				rows.Close()
				return nil, fmt.Errorf("读取源表 %s 数据失败: %w", table, err)
			}
			row := make([]any, len(cols))
			copy(row, rowVals)
			batch = append(batch, row)
			copied++
			if len(batch) >= batchSize {
				if err := flush(); err != nil {
					rows.Close()
					return nil, fmt.Errorf("写入表 %s 失败: %w", table, err)
				}
				report("copy", table, doneRows+copied, totalRows)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("读取源表 %s 失败: %w", table, err)
		}
		rows.Close()
		if err := flush(); err != nil {
			return nil, fmt.Errorf("写入表 %s 失败: %w", table, err)
		}
		if copied != counts[table] {
			return nil, fmt.Errorf("表 %s 行数不一致：源库 %d，已复制 %d（源库可能正在被修改）", table, counts[table], copied)
		}
		doneRows += copied
		report("copy", table, doneRows, totalRows)
		stats = append(stats, CopyTableStat{Table: table, Rows: copied})
	}

	report("verify", "", totalRows, totalRows)
	for _, st := range stats {
		var n int64
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+quoteIdent(st.Table)+`"`).Scan(&n); err != nil {
			return nil, fmt.Errorf("校验目标表 %s 失败: %w", st.Table, err)
		}
		if n != st.Rows {
			return nil, fmt.Errorf("表 %s 校验失败：期望 %d 行，目标库实际 %d 行", st.Table, st.Rows, n)
		}
	}

	// 重置自增序列，避免迁移后新增记录主键冲突。
	if err := resetPostgresSequences(ctx, tx); err != nil {
		return nil, fmt.Errorf("重置自增序列失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交目标事务失败: %w", err)
	}
	committed = true

	// 重建触发器（迁移前临时移除）。
	for _, fn := range []func() error{
		dst.EnsureItemPersonsIndex,
		dst.EnsureItemGenresIndex,
		dst.EnsureLibraryPersonsIndex,
		dst.EnsureItemSimFlags,
		dst.EnsureItemLastContentAdded,
		dst.EnsureItemLastSourceIngested,
		dst.EnsurePlaystatesItemMeta,
	} {
		if err := fn(); err != nil {
			return stats, fmt.Errorf("重建目标库触发器失败: %w", err)
		}
	}
	report("done", "", totalRows, totalRows)
	return stats, nil
}

func sqliteTableNames(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func postgresTableNames(ctx context.Context, db *DB) ([]string, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT table_name FROM information_schema.tables
		 WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func sqliteTableColumns(ctx context.Context, tx *sql.Tx, table string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info("`+quoteIdent(table)+`")`)
	if err != nil {
		return nil, fmt.Errorf("读取源表 %s 列定义失败: %w", table, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return nil, fmt.Errorf("读取源表 %s 列定义失败: %w", table, err)
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func postgresTableColumns(ctx context.Context, db *DB, table string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT column_name FROM information_schema.columns
		 WHERE table_schema = current_schema() AND table_name = ?`, table)
	if err != nil {
		return nil, fmt.Errorf("读取目标表 %s 列定义失败: %w", table, err)
	}
	defer rows.Close()
	out := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

// orderTablesByFK 按外键依赖做拓扑排序：被引用的表排在前面。
func orderTablesByFK(ctx context.Context, db *DB, tables []string) ([]string, error) {
	inSet := make(map[string]bool, len(tables))
	for _, t := range tables {
		inSet[t] = true
	}
	deps := make(map[string]map[string]bool, len(tables)) // table -> referenced tables
	for _, t := range tables {
		deps[t] = map[string]bool{}
	}
	rows, err := db.QueryContext(ctx, `
SELECT tc.table_name, ccu.table_name AS ref_table
FROM information_schema.table_constraints tc
JOIN information_schema.constraint_column_usage ccu
  ON ccu.constraint_name = tc.constraint_name AND ccu.constraint_schema = tc.constraint_schema
WHERE tc.constraint_type = 'FOREIGN KEY' AND tc.table_schema = current_schema()`)
	if err != nil {
		return nil, fmt.Errorf("读取外键关系失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var tbl, ref string
		if err := rows.Scan(&tbl, &ref); err != nil {
			return nil, err
		}
		if inSet[tbl] && inSet[ref] && tbl != ref {
			deps[tbl][ref] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Kahn 算法；同层按表名稳定排序。
	remaining := make(map[string]map[string]bool, len(tables))
	for t, d := range deps {
		cp := make(map[string]bool, len(d))
		for k := range d {
			cp[k] = true
		}
		remaining[t] = cp
	}
	out := make([]string, 0, len(tables))
	for len(remaining) > 0 {
		ready := make([]string, 0, 8)
		for t, d := range remaining {
			if len(d) == 0 {
				ready = append(ready, t)
			}
		}
		if len(ready) == 0 {
			// 存在环或自引用：剩下的按表名追加，交由数据库外键约束校验。
			rest := make([]string, 0, len(remaining))
			for t := range remaining {
				rest = append(rest, t)
			}
			sort.Strings(rest)
			out = append(out, rest...)
			break
		}
		sort.Strings(ready)
		for _, t := range ready {
			out = append(out, t)
			delete(remaining, t)
			for _, d := range remaining {
				delete(d, t)
			}
		}
	}
	return out, nil
}

func insertBatch(ctx context.Context, tx *sql.Tx, table string, colList []string, batch [][]any) error {
	if len(batch) == 0 {
		return nil
	}
	n := len(colList)
	var b strings.Builder
	b.WriteString(`INSERT INTO "`)
	b.WriteString(quoteIdent(table))
	b.WriteString(`" (`)
	b.WriteString(strings.Join(colList, ","))
	b.WriteString(") VALUES ")
	args := make([]any, 0, len(batch)*n)
	pos := 1
	for r, row := range batch {
		if r > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('(')
		for c := range colList {
			if c > 0 {
				b.WriteByte(',')
			}
			b.WriteByte('$')
			b.WriteString(itoaFast(pos))
			pos++
			args = append(args, row[c])
		}
		b.WriteByte(')')
	}
	_, err := tx.ExecContext(ctx, b.String(), args...)
	return err
}

func resetPostgresSequences(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `
SELECT table_name, column_name
FROM information_schema.columns
WHERE table_schema = current_schema()
  AND (is_identity = 'YES' OR column_default LIKE 'nextval(%')`)
	if err != nil {
		return err
	}
	type col struct{ table, column string }
	var cols []col
	for rows.Next() {
		var c col
		if err := rows.Scan(&c.table, &c.column); err != nil {
			rows.Close()
			return err
		}
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, c := range cols {
		var maxID int64
		if err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX("`+quoteIdent(c.column)+`"), 0) FROM "`+quoteIdent(c.table)+`"`).Scan(&maxID); err != nil {
			return err
		}
		tblName := strings.ReplaceAll(c.table, "'", "''")
		colName := strings.ReplaceAll(c.column, "'", "''")
		var seqSQL string
		if maxID > 0 {
			seqSQL = fmt.Sprintf("SELECT setval(pg_get_serial_sequence('%s', '%s'), %d, true)", tblName, colName, maxID)
		} else {
			seqSQL = fmt.Sprintf("SELECT setval(pg_get_serial_sequence('%s', '%s'), 1, false)", tblName, colName)
		}
		if _, err := tx.ExecContext(ctx, seqSQL); err != nil {
			return err
		}
	}
	return nil
}

func dropAllPgTriggers(db *DB) error {
	triggers := []struct{ name, table string }{
		{"item_genres_ai", "items"}, {"item_genres_au", "items"}, {"item_genres_ad", "items"},
		{"item_persons_ai", "items"}, {"item_persons_au", "items"}, {"item_persons_ad", "items"},
		{"library_persons_ip_ai", "item_persons"}, {"library_persons_ip_au", "item_persons"},
		{"library_persons_ip_ad", "item_persons"}, {"library_persons_items_lib_au", "items"},
		{"items_sim_flags_ai", "items"}, {"items_sim_flags_au", "items"},
		{"items_series_last_content_ai", "items"}, {"items_episode_last_content_ai", "items"},
		{"items_episode_last_content_ad", "items"}, {"items_last_content_au", "items"},
		{"media_sources_last_ingested_ai", "media_sources"},
		{"media_sources_last_ingested_au", "media_sources"},
		{"media_sources_last_ingested_ad", "media_sources"},
		{"items_series_last_source_ai", "items"}, {"items_series_last_source_ad", "items"},
		{"items_series_last_source_au", "items"},
		{"playstates_sync_item_ai", "playstates"}, {"items_sync_playstates_au", "items"},
	}
	for _, t := range triggers {
		if _, err := db.Exec(`DROP TRIGGER IF EXISTS ` + t.name + ` ON ` + t.table); err != nil {
			return err
		}
	}
	return nil
}

func quoteIdent(s string) string {
	return strings.ReplaceAll(s, `"`, `""`)
}
