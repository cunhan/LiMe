package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// BoxSet 是电影 NFO <set> 对应的合集（Emby/Jellyfin 的 BoxSet 条目）。
// 单独存放在 boxsets / boxset_items 两张表里，不混进 items：
// 合集不是可播放媒体，混进去会被 Movie/Series 列表、搜索、清理逻辑误伤。
type BoxSet struct {
	ID         string
	LibraryID  string
	Name       string
	SortName   string
	SortKey    string
	Pinyin     string
	PinyinAbbr string
	Overview   string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	// 以下字段是查询时从成员派生，不落库：
	ImagePath    string // 第一个有图的成员海报，供合集卡片显示
	BackdropPath string // 第一个有背景图的成员背景图
	ItemCount    int
}

// BoxSetQuery 是合集列表的查询条件。
type BoxSetQuery struct {
	LibraryIDs []string
	SearchTerm string
	// ItemIDs 对应客户端的 ListItemIds：只返回包含这些条目（任一）的合集。
	// Emby 客户端在电影详情页查「所属合集」就是
	// IncludeItemTypes=Playlist,BoxSet&ListItemIds={电影ID}。
	ItemIDs []string
	// FavoriteOnly 对应客户端的 IsFavorite=true / Filters=IsFavorite，
	// 按 UserID 过滤收藏的合集；UserID 为空时不会命中任何收藏。
	UserID       string
	FavoriteOnly bool
	SortBy       string
	Descending   bool
	StartIndex   int
	Limit        int
}

func (d *DB) UpsertBoxSet(b *BoxSet) error { return upsertBoxSet(d.DB, b) }

func (b *Batch) UpsertBoxSet(bs *BoxSet) error { return upsertBoxSet(b.tx, bs) }

func upsertBoxSet(e execer, b *BoxSet) error {
	now := time.Now().Unix()
	if b.CreatedAt.IsZero() {
		b.CreatedAt = time.Unix(now, 0)
	}
	if b.UpdatedAt.IsZero() {
		b.UpdatedAt = time.Unix(now, 0)
	}
	_, err := e.Exec(`
INSERT INTO boxsets (id, library_id, name, sort_name, sort_key, pinyin, pinyin_abbr, overview, created_at, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
  library_id = excluded.library_id,
  name = excluded.name,
  sort_name = excluded.sort_name,
  sort_key = excluded.sort_key,
  pinyin = excluded.pinyin,
  pinyin_abbr = excluded.pinyin_abbr,
  overview = CASE WHEN excluded.overview <> '' THEN excluded.overview ELSE boxsets.overview END,
  updated_at = CASE
                 WHEN excluded.name <> boxsets.name
                   OR excluded.sort_name <> boxsets.sort_name
                   OR excluded.sort_key <> boxsets.sort_key
                   OR excluded.pinyin <> boxsets.pinyin
                   OR excluded.pinyin_abbr <> boxsets.pinyin_abbr
                   OR (excluded.overview <> '' AND excluded.overview <> boxsets.overview)
                 THEN excluded.updated_at
                 ELSE boxsets.updated_at
               END`,
		b.ID, b.LibraryID, b.Name, b.SortName, b.SortKey, b.Pinyin, b.PinyinAbbr, b.Overview,
		b.CreatedAt.Unix(), b.UpdatedAt.Unix())
	return err
}

// AssignItemBoxSet 把条目归入指定合集（boxsetID 为空表示移出全部合集）。
// 一个电影只属于一个合集：先删旧关联再插入，避免 NFO 改名后残留双份。
func (d *DB) AssignItemBoxSet(itemID, boxsetID string) error {
	return assignItemBoxSet(d.DB, itemID, boxsetID)
}

func (b *Batch) AssignItemBoxSet(itemID, boxsetID string) error {
	return assignItemBoxSet(b.tx, itemID, boxsetID)
}

func assignItemBoxSet(e execer, itemID, boxsetID string) error {
	if _, err := e.Exec(`DELETE FROM boxset_items WHERE item_id = ?`, itemID); err != nil {
		return err
	}
	if boxsetID == "" {
		return nil
	}
	_, err := e.Exec(`INSERT OR IGNORE INTO boxset_items (boxset_id, item_id) VALUES (?, ?)`, boxsetID, itemID)
	return err
}

// DeleteEmptyBoxSets 删掉已经没有任何成员的合集。libraryID 为空表示全库。
// 成员被删/改合集后由扫描收尾调用；成员删除本身靠外键级联清理关联。
func (d *DB) DeleteEmptyBoxSets(libraryID string) (int64, error) {
	q := `DELETE FROM boxsets WHERE NOT EXISTS (
	        SELECT 1 FROM boxset_items bi WHERE bi.boxset_id = boxsets.id)`
	args := []any{}
	if libraryID != "" {
		q += ` AND library_id = ?`
		args = append(args, libraryID)
	}
	res, err := d.Exec(q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

const boxSetSelect = `SELECT b.id, b.library_id, b.name, b.sort_name, b.sort_key, b.pinyin, b.pinyin_abbr, b.overview,
  b.created_at, b.updated_at,
  (SELECT COUNT(*) FROM boxset_items bi WHERE bi.boxset_id = b.id),
  COALESCE((SELECT i.image_path FROM boxset_items bi JOIN items i ON i.id = bi.item_id
            WHERE bi.boxset_id = b.id AND i.image_path <> '' ORDER BY i.sort_name, i.id LIMIT 1), ''),
  COALESCE((SELECT i.backdrop_path FROM boxset_items bi JOIN items i ON i.id = bi.item_id
            WHERE bi.boxset_id = b.id AND i.backdrop_path <> '' ORDER BY i.sort_name, i.id LIMIT 1), '')
FROM boxsets b`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanBoxSet(row rowScanner) (*BoxSet, error) {
	var b BoxSet
	var created, updated int64
	if err := row.Scan(&b.ID, &b.LibraryID, &b.Name, &b.SortName, &b.SortKey, &b.Pinyin, &b.PinyinAbbr,
		&b.Overview, &created, &updated, &b.ItemCount, &b.ImagePath, &b.BackdropPath); err != nil {
		return nil, err
	}
	b.CreatedAt = time.Unix(created, 0)
	b.UpdatedAt = time.Unix(updated, 0)
	return &b, nil
}

// GetBoxSet 读取单个合集（含派生的成员数/封面），不存在返回 ErrNotFound。
func (d *DB) GetBoxSet(id string) (*BoxSet, error) {
	b, err := scanBoxSet(d.QueryRow(boxSetSelect+` WHERE b.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

func boxSetOrder(sortBy string, desc bool) string {
	dir := "ASC"
	if desc {
		dir = "DESC"
	}
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "datecreated":
		return "b.created_at " + dir + ", b.id " + dir
	case "rand", "random":
		return "RANDOM()"
	default:
		return "COALESCE(NULLIF(b.sort_key, ''), b.sort_name, b.name) " + dir + ", b.name " + dir + ", b.id " + dir
	}
}

func boxSetWhere(q BoxSetQuery) (string, []any) {
	where := make([]string, 0, 3)
	args := make([]any, 0, len(q.LibraryIDs)+1)
	if len(q.LibraryIDs) > 0 {
		where = append(where, "b.library_id IN ("+placeholders(len(q.LibraryIDs))+")")
		for _, id := range q.LibraryIDs {
			args = append(args, id)
		}
	}
	if term := strings.TrimSpace(q.SearchTerm); term != "" {
		where = append(where, "b.name LIKE '%' || ? || '%'")
		args = append(args, term)
	}
	if len(q.ItemIDs) > 0 {
		where = append(where, `EXISTS (SELECT 1 FROM boxset_items lbi
			WHERE lbi.boxset_id = b.id AND lbi.item_id IN (`+placeholders(len(q.ItemIDs))+`))`)
		for _, id := range q.ItemIDs {
			args = append(args, id)
		}
	}
	if q.FavoriteOnly {
		where = append(where, `EXISTS (SELECT 1 FROM boxset_favorites bf
			WHERE bf.boxset_id = b.id AND bf.user_id = ?)`)
		args = append(args, q.UserID)
	}
	if len(where) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(where, " AND "), args
}

// SetBoxSetFavorite 切换用户对合集的收藏。
func (d *DB) SetBoxSetFavorite(userID, boxsetID string, favorite bool) error {
	if favorite {
		_, err := d.Exec(`
INSERT INTO boxset_favorites (user_id, boxset_id, created_at)
VALUES (?,?,?)
ON CONFLICT(user_id, boxset_id) DO NOTHING`,
			userID, boxsetID, time.Now().Unix())
		return err
	}
	_, err := d.Exec(`DELETE FROM boxset_favorites WHERE user_id = ? AND boxset_id = ?`, userID, boxsetID)
	return err
}

// BoxSetFavorites 批量读取用户对给定合集的收藏状态。
func (d *DB) BoxSetFavorites(userID string, boxsetIDs []string) (map[string]bool, error) {
	out := make(map[string]bool, len(boxsetIDs))
	if userID == "" || len(boxsetIDs) == 0 {
		return out, nil
	}
	const chunk = 400
	for start := 0; start < len(boxsetIDs); start += chunk {
		end := min(start+chunk, len(boxsetIDs))
		ids := boxsetIDs[start:end]
		q := `SELECT boxset_id FROM boxset_favorites
WHERE user_id = ? AND boxset_id IN (` + placeholders(len(ids)) + `)`
		args := make([]any, 0, len(ids)+1)
		args = append(args, userID)
		for _, id := range ids {
			args = append(args, id)
		}
		rows, err := d.Query(q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

// ListBoxSets 返回合集列表（Emby 的 /BoxSets）。
func (d *DB) ListBoxSets(q BoxSetQuery) ([]*BoxSet, int, error) {
	where, args := boxSetWhere(q)
	var total int
	if err := d.QueryRow(`SELECT COUNT(*) FROM boxsets b`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	query := boxSetSelect + where + ` ORDER BY ` + boxSetOrder(q.SortBy, q.Descending)
	pageArgs := append([]any{}, args...)
	if q.Limit > 0 {
		query += ` LIMIT ? OFFSET ?`
		pageArgs = append(pageArgs, q.Limit, maxInt(q.StartIndex, 0))
	} else if q.StartIndex > 0 {
		query += ` LIMIT -1 OFFSET ?`
		pageArgs = append(pageArgs, q.StartIndex)
	}
	rows, err := d.Query(query, pageArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]*BoxSet, 0, 16)
	for rows.Next() {
		b, err := scanBoxSet(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, b)
	}
	return out, total, rows.Err()
}

// CountBoxSets 统计合集数量（/Items/Counts 的 BoxSetCount）。
func (d *DB) CountBoxSets(libraryIDs []string) (int, error) {
	where := ""
	args := []any{}
	if len(libraryIDs) > 0 {
		where = " WHERE library_id IN (" + placeholders(len(libraryIDs)) + ")"
		for _, id := range libraryIDs {
			args = append(args, id)
		}
	}
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM boxsets`+where, args...).Scan(&n)
	return n, err
}

// BoxSetsForItem 返回包含该条目的合集（/Items/{id}/Collections）。
func (d *DB) BoxSetsForItem(itemID string, libraryIDs []string) ([]*BoxSet, error) {
	query := boxSetSelect + `
JOIN boxset_items mine ON mine.boxset_id = b.id AND mine.item_id = ?`
	args := []any{itemID}
	if len(libraryIDs) > 0 {
		query += ` WHERE b.library_id IN (` + placeholders(len(libraryIDs)) + `)`
		for _, id := range libraryIDs {
			args = append(args, id)
		}
	} else {
		query += ` WHERE 1=1`
	}
	query += ` ORDER BY COALESCE(NULLIF(b.sort_key, ''), b.sort_name, b.name), b.id`
	rows, err := d.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*BoxSet, 0, 4)
	for rows.Next() {
		b, err := scanBoxSet(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func boxSetItemOrder(sortBy string, desc bool) string {
	dir := "ASC"
	if desc {
		dir = "DESC"
	}
	col := "COALESCE(NULLIF(i.sort_key, ''), i.sort_name, i.name)"
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "premieredate":
		col = "COALESCE(NULLIF(i.premiere_date, ''), '9999')"
	case "productionyear":
		col = "COALESCE(NULLIF(i.production_year, 0), 9999)"
	case "datecreated":
		col = "i.created_at"
	case "runtime":
		col = "i.run_time_ticks"
	case "communityrating":
		col = "i.community_rating"
	case "random", "rand":
		return "RANDOM()"
	}
	return col + " " + dir + ", i.name " + dir + ", i.id " + dir
}

// BoxSetItems 返回合集成员（电影），默认按标题排序，支持分页和客户端排序参数。
func (d *DB) BoxSetItems(boxsetID string, start, limit int, sortBy string, desc bool) ([]*Item, int, error) {
	var total int
	if err := d.QueryRow(`SELECT COUNT(*) FROM boxset_items WHERE boxset_id = ?`, boxsetID).Scan(&total); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []*Item{}, 0, nil
	}
	if start < 0 {
		start = 0
	}
	q := `SELECT i.id FROM boxset_items bi JOIN items i ON i.id = bi.item_id
	      WHERE bi.boxset_id = ? ORDER BY ` + boxSetItemOrder(sortBy, desc)
	args := []any{boxsetID}
	if limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		args = append(args, limit, start)
	} else if start > 0 {
		q += ` LIMIT -1 OFFSET ?`
		args = append(args, start)
	}
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	ids := make([]string, 0, min(limitOr(total, limit), 512))
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	byID, err := d.ItemsByIDs(ids)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*Item, 0, len(ids))
	for _, id := range ids {
		if it, ok := byID[id]; ok {
			out = append(out, it)
		}
	}
	return out, total, nil
}

func limitOr(total, limit int) int {
	if limit <= 0 {
		return total
	}
	if limit > total {
		return total
	}
	return limit
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
