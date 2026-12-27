package store

// postgresInit 在 PostgreSQL 上执行完迁移之后调用：创建 SQLite 触发器 /
// 查询里用到但 PostgreSQL 没有内建的对象（JSON 解析辅助函数、大小写不敏感
// 唯一索引、可选的 pg_trgm 搜索索引）。
func (d *DB) postgresInit() error {
	stmts := []string{
		// 安全解析 JSON 数组：非法内容返回空数组而不是抛错（对应 SQLite 的
		// CASE WHEN json_valid(x) THEN x ELSE '[]' END）。
		`CREATE OR REPLACE FUNCTION lime_json_array(t text) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE PARALLEL SAFE AS $$
BEGIN
  IF t IS NULL OR btrim(t) = '' THEN
    RETURN '[]'::jsonb;
  END IF;
  RETURN t::jsonb;
EXCEPTION WHEN others THEN
  RETURN '[]'::jsonb;
END;
$$`,
		// SQLite 的 users.name 列带 COLLATE NOCASE 唯一约束，迁移时去掉了
		// COLLATE，这里用表达式唯一索引补回「大小写不敏感重名」约束。
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_name_lower ON users (LOWER(name))`,
		// 路径前缀范围查询必须按字节序；en_US.utf8 等非 C 排序规则会忽略 "/"，
		// 使 "/a/b/c" < "/a/b0" 为假，导致扫描清理误判整库片源越界。
		`CREATE INDEX IF NOT EXISTS idx_media_sources_strm_c ON media_sources (strm_path COLLATE "C")`,
	}
	for _, s := range stmts {
		if _, err := d.Exec(s); err != nil {
			return err
		}
	}
	// 中文搜索走 ILIKE。有 pg_trgm 扩展时加 GIN 索引加速；没有权限或没装
	// 扩展时静默跳过，查询仍可正常工作（只是退化为顺序扫描）。
	_, _ = d.Exec(`CREATE EXTENSION IF NOT EXISTS pg_trgm`)
	for _, idx := range []struct{ name, col string }{
		{"idx_items_name_trgm", "name"},
		{"idx_items_original_title_trgm", "original_title"},
		{"idx_items_sort_name_trgm", "sort_name"},
	} {
		_, _ = d.Exec(`CREATE INDEX IF NOT EXISTS ` + idx.name +
			` ON items USING gin (` + idx.col + ` gin_trgm_ops)`)
	}
	return nil
}
