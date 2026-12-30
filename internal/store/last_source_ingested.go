package store

// EnsureItemLastSourceIngested 创建维护 items.last_source_ingested_at 的触发器：
// 单集/电影行等于其片源最大的 ingested_at，剧集行等于其单集的最大值。
// 这样「最新一集 / 最近添加内容」能反映新片源入库，而 items.created_at
// 仍保持首次入库时间。触发器不能放迁移文件里（迁移按分号切分），每次 Migrate 重建。
func (d *DB) EnsureItemLastSourceIngested() error {
	if d.IsPostgres() {
		return d.ensureItemLastSourceIngestedPG()
	}
	stmts := []string{
		`DROP TRIGGER IF EXISTS media_sources_last_ingested_ai`,
		`CREATE TRIGGER media_sources_last_ingested_ai
AFTER INSERT ON media_sources
WHEN NEW.ingested_at > 0
BEGIN
  UPDATE items SET last_source_ingested_at = NEW.ingested_at
  WHERE id = NEW.item_id AND last_source_ingested_at < NEW.ingested_at;
END`,
		`DROP TRIGGER IF EXISTS media_sources_last_ingested_au`,
		`CREATE TRIGGER media_sources_last_ingested_au
AFTER UPDATE OF item_id, ingested_at ON media_sources
WHEN OLD.item_id IS NOT NEW.item_id OR OLD.ingested_at IS NOT NEW.ingested_at
BEGIN
  UPDATE items SET last_source_ingested_at = COALESCE((
    SELECT MAX(ingested_at) FROM media_sources
    WHERE item_id = OLD.item_id AND ingested_at > 0
  ), 0)
  WHERE id = OLD.item_id;

  UPDATE items SET last_source_ingested_at = COALESCE((
    SELECT MAX(ingested_at) FROM media_sources
    WHERE item_id = NEW.item_id AND ingested_at > 0
  ), 0)
  WHERE id = NEW.item_id AND NEW.item_id IS NOT OLD.item_id;
END`,
		`DROP TRIGGER IF EXISTS media_sources_last_ingested_ad`,
		`CREATE TRIGGER media_sources_last_ingested_ad
AFTER DELETE ON media_sources
WHEN OLD.ingested_at > 0
BEGIN
  UPDATE items SET last_source_ingested_at = COALESCE((
    SELECT MAX(ingested_at) FROM media_sources
    WHERE item_id = OLD.item_id AND ingested_at > 0
  ), 0)
  WHERE id = OLD.item_id;
END`,
		`DROP TRIGGER IF EXISTS items_series_last_source_ai`,
		`CREATE TRIGGER items_series_last_source_ai
AFTER INSERT ON items
WHEN NEW.type = 'Episode' AND NEW.series_id <> '' AND NEW.last_source_ingested_at > 0
BEGIN
  UPDATE items SET last_source_ingested_at = NEW.last_source_ingested_at
  WHERE id = NEW.series_id AND type = 'Series'
    AND last_source_ingested_at < NEW.last_source_ingested_at;
END`,
		`DROP TRIGGER IF EXISTS items_series_last_source_ad`,
		`CREATE TRIGGER items_series_last_source_ad
AFTER DELETE ON items
WHEN OLD.type = 'Episode' AND OLD.series_id <> ''
BEGIN
  UPDATE items SET last_source_ingested_at = COALESCE((
    SELECT MAX(last_source_ingested_at) FROM items
    WHERE type = 'Episode' AND series_id = OLD.series_id
  ), 0)
  WHERE id = OLD.series_id AND type = 'Series';
END`,
		`DROP TRIGGER IF EXISTS items_series_last_source_au`,
		`CREATE TRIGGER items_series_last_source_au
AFTER UPDATE OF last_source_ingested_at, series_id, type ON items
WHEN (OLD.type = 'Episode' OR NEW.type = 'Episode')
  AND (OLD.last_source_ingested_at IS NOT NEW.last_source_ingested_at
    OR OLD.series_id IS NOT NEW.series_id
    OR OLD.type IS NOT NEW.type)
BEGIN
  UPDATE items SET last_source_ingested_at = COALESCE((
    SELECT MAX(last_source_ingested_at) FROM items
    WHERE type = 'Episode' AND series_id = OLD.series_id
  ), 0)
  WHERE OLD.type = 'Episode' AND OLD.series_id <> ''
    AND id = OLD.series_id AND type = 'Series';

  UPDATE items SET last_source_ingested_at = COALESCE((
    SELECT MAX(last_source_ingested_at) FROM items
    WHERE type = 'Episode' AND series_id = NEW.series_id
  ), 0)
  WHERE NEW.type = 'Episode' AND NEW.series_id <> ''
    AND id = NEW.series_id AND type = 'Series';
END`,
	}
	for _, s := range stmts {
		if _, err := d.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) ensureItemLastSourceIngestedPG() error {
	stmts := []string{
		`CREATE OR REPLACE FUNCTION lime_media_sources_last_ingested_ai() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.ingested_at > 0 THEN
    UPDATE items SET last_source_ingested_at = NEW.ingested_at
    WHERE id = NEW.item_id AND last_source_ingested_at < NEW.ingested_at;
  END IF;
  RETURN NULL;
END;
$$`,
		`CREATE OR REPLACE FUNCTION lime_media_sources_last_ingested_au() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  UPDATE items SET last_source_ingested_at = COALESCE((
    SELECT MAX(ingested_at) FROM media_sources
    WHERE item_id = OLD.item_id AND ingested_at > 0
  ), 0)
  WHERE id = OLD.item_id;
  IF NEW.item_id IS DISTINCT FROM OLD.item_id THEN
    UPDATE items SET last_source_ingested_at = COALESCE((
      SELECT MAX(ingested_at) FROM media_sources
      WHERE item_id = NEW.item_id AND ingested_at > 0
    ), 0)
    WHERE id = NEW.item_id;
  END IF;
  RETURN NULL;
END;
$$`,
		`CREATE OR REPLACE FUNCTION lime_media_sources_last_ingested_ad() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.ingested_at > 0 THEN
    UPDATE items SET last_source_ingested_at = COALESCE((
      SELECT MAX(ingested_at) FROM media_sources
      WHERE item_id = OLD.item_id AND ingested_at > 0
    ), 0)
    WHERE id = OLD.item_id;
  END IF;
  RETURN NULL;
END;
$$`,
		`CREATE OR REPLACE FUNCTION lime_items_series_last_source_ai() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.type = 'Episode' AND NEW.series_id <> '' AND NEW.last_source_ingested_at > 0 THEN
    UPDATE items SET last_source_ingested_at = NEW.last_source_ingested_at
    WHERE id = NEW.series_id AND type = 'Series'
      AND last_source_ingested_at < NEW.last_source_ingested_at;
  END IF;
  RETURN NULL;
END;
$$`,
		`CREATE OR REPLACE FUNCTION lime_items_series_last_source_ad() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.type = 'Episode' AND OLD.series_id <> '' THEN
    UPDATE items SET last_source_ingested_at = COALESCE((
      SELECT MAX(last_source_ingested_at) FROM items
      WHERE type = 'Episode' AND series_id = OLD.series_id
    ), 0)
    WHERE id = OLD.series_id AND type = 'Series';
  END IF;
  RETURN NULL;
END;
$$`,
		`CREATE OR REPLACE FUNCTION lime_items_series_last_source_au() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.type = 'Episode' AND OLD.series_id <> '' THEN
    UPDATE items SET last_source_ingested_at = COALESCE((
      SELECT MAX(last_source_ingested_at) FROM items
      WHERE type = 'Episode' AND series_id = OLD.series_id
    ), 0)
    WHERE id = OLD.series_id AND type = 'Series';
  END IF;
  IF NEW.type = 'Episode' AND NEW.series_id <> ''
     AND (NEW.series_id IS DISTINCT FROM OLD.series_id
       OR NEW.last_source_ingested_at IS DISTINCT FROM OLD.last_source_ingested_at
       OR NEW.type IS DISTINCT FROM OLD.type) THEN
    UPDATE items SET last_source_ingested_at = COALESCE((
      SELECT MAX(last_source_ingested_at) FROM items
      WHERE type = 'Episode' AND series_id = NEW.series_id
    ), 0)
    WHERE id = NEW.series_id AND type = 'Series';
  END IF;
  RETURN NULL;
END;
$$`,
		`DROP TRIGGER IF EXISTS media_sources_last_ingested_ai ON media_sources`,
		`DROP TRIGGER IF EXISTS media_sources_last_ingested_au ON media_sources`,
		`DROP TRIGGER IF EXISTS media_sources_last_ingested_ad ON media_sources`,
		`DROP TRIGGER IF EXISTS items_series_last_source_ai ON items`,
		`DROP TRIGGER IF EXISTS items_series_last_source_ad ON items`,
		`DROP TRIGGER IF EXISTS items_series_last_source_au ON items`,
		`CREATE TRIGGER media_sources_last_ingested_ai AFTER INSERT ON media_sources FOR EACH ROW
WHEN (NEW.ingested_at > 0) EXECUTE FUNCTION lime_media_sources_last_ingested_ai()`,
		`CREATE TRIGGER media_sources_last_ingested_au AFTER UPDATE OF item_id, ingested_at ON media_sources
FOR EACH ROW WHEN (OLD.item_id IS DISTINCT FROM NEW.item_id OR OLD.ingested_at IS DISTINCT FROM NEW.ingested_at)
EXECUTE FUNCTION lime_media_sources_last_ingested_au()`,
		`CREATE TRIGGER media_sources_last_ingested_ad AFTER DELETE ON media_sources FOR EACH ROW
WHEN (OLD.ingested_at > 0) EXECUTE FUNCTION lime_media_sources_last_ingested_ad()`,
		`CREATE TRIGGER items_series_last_source_ai AFTER INSERT ON items FOR EACH ROW
WHEN (NEW.type = 'Episode' AND NEW.series_id <> '' AND NEW.last_source_ingested_at > 0)
EXECUTE FUNCTION lime_items_series_last_source_ai()`,
		`CREATE TRIGGER items_series_last_source_ad AFTER DELETE ON items FOR EACH ROW
WHEN (OLD.type = 'Episode' AND OLD.series_id <> '')
EXECUTE FUNCTION lime_items_series_last_source_ad()`,
		`CREATE TRIGGER items_series_last_source_au AFTER UPDATE OF last_source_ingested_at, series_id, type ON items
FOR EACH ROW WHEN (
  (OLD.type = 'Episode' OR NEW.type = 'Episode')
  AND (OLD.last_source_ingested_at IS DISTINCT FROM NEW.last_source_ingested_at
    OR OLD.series_id IS DISTINCT FROM NEW.series_id
    OR OLD.type IS DISTINCT FROM NEW.type)
) EXECUTE FUNCTION lime_items_series_last_source_au()`,
	}
	for _, s := range stmts {
		if _, err := d.Exec(s); err != nil {
			return err
		}
	}
	return nil
}
