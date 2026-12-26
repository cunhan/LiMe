package store

// PostgreSQL 触发器版本。SQLite 的触发器语法（BEGIN...END、json_each、
// IS NOT、标量 MIN/MAX）在 PostgreSQL 不适用，这里按同样的语义用 PL/pgSQL
// 重建。每次启动都会重建，确保旧版本定义被覆盖。

func (d *DB) ensureItemGenresPG() error {
	stmts := []string{
		`CREATE OR REPLACE FUNCTION lime_item_genres_sync() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'DELETE' THEN
    DELETE FROM item_genres WHERE item_id = OLD.id;
    RETURN NULL;
  END IF;
  IF TG_OP = 'UPDATE' THEN
    DELETE FROM item_genres WHERE item_id = OLD.id;
  END IF;
  IF NEW.genres <> '' THEN
    INSERT INTO item_genres (item_id, genre)
    SELECT NEW.id, TRIM(e.value)
    FROM jsonb_array_elements_text(lime_json_array(NEW.genres)) AS e(value)
    WHERE TRIM(COALESCE(e.value, '')) <> ''
    GROUP BY TRIM(e.value)
    ON CONFLICT DO NOTHING;
  END IF;
  RETURN NULL;
END;
$$`,
		`DROP TRIGGER IF EXISTS item_genres_ai ON items`,
		`CREATE TRIGGER item_genres_ai AFTER INSERT ON items FOR EACH ROW
WHEN (NEW.genres <> '') EXECUTE FUNCTION lime_item_genres_sync()`,
		`DROP TRIGGER IF EXISTS item_genres_au ON items`,
		`CREATE TRIGGER item_genres_au AFTER UPDATE OF genres ON items FOR EACH ROW
WHEN (OLD.genres IS DISTINCT FROM NEW.genres) EXECUTE FUNCTION lime_item_genres_sync()`,
		`DROP TRIGGER IF EXISTS item_genres_ad ON items`,
		`CREATE TRIGGER item_genres_ad AFTER DELETE ON items FOR EACH ROW
EXECUTE FUNCTION lime_item_genres_sync()`,
	}
	for _, s := range stmts {
		if _, err := d.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) ensureItemPersonsPG() error {
	stmts := []string{
		`CREATE OR REPLACE FUNCTION lime_item_persons_sync() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'DELETE' THEN
    DELETE FROM item_persons WHERE item_id = OLD.id;
    RETURN NULL;
  END IF;
  IF TG_OP = 'UPDATE' THEN
    DELETE FROM item_persons WHERE item_id = OLD.id;
  END IF;
  IF NEW.people <> '' THEN
    INSERT INTO item_persons (item_id, name, name_lower, is_actor)
    SELECT NEW.id,
           MIN(TRIM(e.value->>'Name')),
           LOWER(TRIM(e.value->>'Name')),
           MAX(CASE WHEN LOWER(TRIM(COALESCE(e.value->>'Type', 'Actor')))
                         IN ('actor', 'gueststar', 'guest star') THEN 1 ELSE 0 END)
    FROM jsonb_array_elements(lime_json_array(NEW.people)) AS e(value)
    WHERE TRIM(COALESCE(e.value->>'Name', '')) <> ''
    GROUP BY LOWER(TRIM(e.value->>'Name'))
    ON CONFLICT DO NOTHING;
  END IF;
  RETURN NULL;
END;
$$`,
		`DROP TRIGGER IF EXISTS item_persons_ai ON items`,
		`CREATE TRIGGER item_persons_ai AFTER INSERT ON items FOR EACH ROW
WHEN (NEW.people <> '') EXECUTE FUNCTION lime_item_persons_sync()`,
		`DROP TRIGGER IF EXISTS item_persons_au ON items`,
		`CREATE TRIGGER item_persons_au AFTER UPDATE OF people ON items FOR EACH ROW
WHEN (OLD.people IS DISTINCT FROM NEW.people) EXECUTE FUNCTION lime_item_persons_sync()`,
		`DROP TRIGGER IF EXISTS item_persons_ad ON items`,
		`CREATE TRIGGER item_persons_ad AFTER DELETE ON items FOR EACH ROW
EXECUTE FUNCTION lime_item_persons_sync()`,
	}
	for _, s := range stmts {
		if _, err := d.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) ensureLibraryPersonsPG() error {
	stmts := []string{
		`CREATE OR REPLACE FUNCTION lime_library_persons_ip_sync() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP IN ('UPDATE', 'DELETE') THEN
    DELETE FROM library_persons lp
    WHERE lp.name_lower = OLD.name_lower
      AND NOT EXISTS (
        SELECT 1 FROM item_persons ip
        JOIN items i ON i.id = ip.item_id
        WHERE ip.name_lower = OLD.name_lower
          AND ip.is_actor = 1
          AND i.library_id = lp.library_id
      );
  END IF;
  IF TG_OP <> 'DELETE' AND NEW.is_actor = 1 THEN
    INSERT INTO library_persons (library_id, name_lower, name, created_at)
    SELECT i.library_id, NEW.name_lower, NEW.name, i.created_at
    FROM items i
    WHERE i.id = NEW.item_id
    ON CONFLICT (library_id, name_lower) DO UPDATE SET
      name = EXCLUDED.name,
      created_at = LEAST(library_persons.created_at, EXCLUDED.created_at);
  END IF;
  RETURN NULL;
END;
$$`,
		`CREATE OR REPLACE FUNCTION lime_library_persons_lib_sync() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  DELETE FROM library_persons lp
  WHERE lp.library_id = OLD.library_id
    AND lp.name_lower IN (
      SELECT name_lower FROM item_persons
      WHERE item_id = NEW.id AND is_actor = 1
    )
    AND NOT EXISTS (
      SELECT 1 FROM item_persons ip
      JOIN items i ON i.id = ip.item_id
      WHERE ip.name_lower = lp.name_lower
        AND ip.is_actor = 1
        AND i.library_id = OLD.library_id
    );
  INSERT INTO library_persons (library_id, name_lower, name, created_at)
  SELECT NEW.library_id, ip.name_lower, ip.name, NEW.created_at
  FROM item_persons ip
  WHERE ip.item_id = NEW.id AND ip.is_actor = 1
  ON CONFLICT (library_id, name_lower) DO UPDATE SET
    name = EXCLUDED.name,
    created_at = LEAST(library_persons.created_at, EXCLUDED.created_at);
  RETURN NULL;
END;
$$`,
		`DROP TRIGGER IF EXISTS library_persons_ip_ai ON item_persons`,
		`CREATE TRIGGER library_persons_ip_ai AFTER INSERT ON item_persons FOR EACH ROW
WHEN (NEW.is_actor = 1) EXECUTE FUNCTION lime_library_persons_ip_sync()`,
		`DROP TRIGGER IF EXISTS library_persons_ip_au ON item_persons`,
		`CREATE TRIGGER library_persons_ip_au AFTER UPDATE OF name, name_lower, is_actor ON item_persons
FOR EACH ROW EXECUTE FUNCTION lime_library_persons_ip_sync()`,
		`DROP TRIGGER IF EXISTS library_persons_ip_ad ON item_persons`,
		`CREATE TRIGGER library_persons_ip_ad AFTER DELETE ON item_persons FOR EACH ROW
WHEN (OLD.is_actor = 1) EXECUTE FUNCTION lime_library_persons_ip_sync()`,
		`DROP TRIGGER IF EXISTS library_persons_items_lib_au ON items`,
		`CREATE TRIGGER library_persons_items_lib_au AFTER UPDATE OF library_id ON items
FOR EACH ROW WHEN (OLD.library_id IS DISTINCT FROM NEW.library_id)
EXECUTE FUNCTION lime_library_persons_lib_sync()`,
	}
	for _, s := range stmts {
		if _, err := d.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) ensureItemSimFlagsPG() error {
	stmts := []string{
		`CREATE OR REPLACE FUNCTION lime_item_sim_sync() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  UPDATE items SET
    sim_has_image = CASE WHEN NEW.image_path <> '' THEN 1 ELSE 0 END,
    sim_has_overview = CASE WHEN NEW.overview <> '' THEN 1 ELSE 0 END
  WHERE id = NEW.id;
  RETURN NULL;
END;
$$`,
		`DROP TRIGGER IF EXISTS items_sim_flags_ai ON items`,
		`CREATE TRIGGER items_sim_flags_ai AFTER INSERT ON items FOR EACH ROW
WHEN ((CASE WHEN NEW.image_path <> '' THEN 1 ELSE 0 END) <> NEW.sim_has_image
   OR (CASE WHEN NEW.overview <> '' THEN 1 ELSE 0 END) <> NEW.sim_has_overview)
EXECUTE FUNCTION lime_item_sim_sync()`,
		`DROP TRIGGER IF EXISTS items_sim_flags_au ON items`,
		`CREATE TRIGGER items_sim_flags_au AFTER UPDATE OF image_path, overview ON items FOR EACH ROW
WHEN ((CASE WHEN NEW.image_path <> '' THEN 1 ELSE 0 END) <> OLD.sim_has_image
   OR (CASE WHEN NEW.overview <> '' THEN 1 ELSE 0 END) <> OLD.sim_has_overview)
EXECUTE FUNCTION lime_item_sim_sync()`,
	}
	for _, s := range stmts {
		if _, err := d.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) ensureItemLastContentAddedPG() error {
	stmts := []string{
		`CREATE OR REPLACE FUNCTION lime_item_last_content_ai() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.type = 'Series' THEN
    UPDATE items SET last_episode_at = COALESCE((
      SELECT MAX(created_at) FROM items WHERE type = 'Episode' AND series_id = NEW.id
    ), 0)
    WHERE id = NEW.id AND type = 'Series';
  ELSIF NEW.type = 'Episode' AND NEW.series_id <> '' THEN
    UPDATE items SET last_episode_at = NEW.created_at
    WHERE id = NEW.series_id AND type = 'Series' AND last_episode_at < NEW.created_at;
  END IF;
  RETURN NULL;
END;
$$`,
		`CREATE OR REPLACE FUNCTION lime_item_last_content_ad() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.type = 'Episode' AND OLD.series_id <> '' THEN
    UPDATE items SET last_episode_at = COALESCE((
      SELECT MAX(created_at) FROM items WHERE type = 'Episode' AND series_id = OLD.series_id
    ), 0)
    WHERE id = OLD.series_id AND type = 'Series' AND last_episode_at = OLD.created_at;
  END IF;
  RETURN NULL;
END;
$$`,
		`CREATE OR REPLACE FUNCTION lime_item_last_content_au() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.type = 'Episode' AND OLD.series_id <> '' THEN
    UPDATE items SET last_episode_at = COALESCE((
      SELECT MAX(created_at) FROM items WHERE type = 'Episode' AND series_id = OLD.series_id
    ), 0)
    WHERE id = OLD.series_id AND type = 'Series';
  END IF;
  IF NEW.type = 'Episode' AND NEW.series_id <> '' THEN
    UPDATE items SET last_episode_at = COALESCE((
      SELECT MAX(created_at) FROM items WHERE type = 'Episode' AND series_id = NEW.series_id
    ), 0)
    WHERE id = NEW.series_id AND type = 'Series';
  END IF;
  IF NEW.type = 'Series' THEN
    UPDATE items SET last_episode_at = COALESCE((
      SELECT MAX(created_at) FROM items WHERE type = 'Episode' AND series_id = NEW.id
    ), 0)
    WHERE id = NEW.id AND type = 'Series';
  END IF;
  RETURN NULL;
END;
$$`,
		`DROP TRIGGER IF EXISTS items_series_last_content_ai ON items`,
		`DROP TRIGGER IF EXISTS items_episode_last_content_ai ON items`,
		`DROP TRIGGER IF EXISTS items_episode_last_content_ad ON items`,
		`DROP TRIGGER IF EXISTS items_last_content_au ON items`,
		`CREATE TRIGGER items_series_last_content_ai AFTER INSERT ON items FOR EACH ROW
WHEN (NEW.type = 'Series') EXECUTE FUNCTION lime_item_last_content_ai()`,
		`CREATE TRIGGER items_episode_last_content_ai AFTER INSERT ON items FOR EACH ROW
WHEN (NEW.type = 'Episode' AND NEW.series_id <> '') EXECUTE FUNCTION lime_item_last_content_ai()`,
		`CREATE TRIGGER items_episode_last_content_ad AFTER DELETE ON items FOR EACH ROW
WHEN (OLD.type = 'Episode' AND OLD.series_id <> '') EXECUTE FUNCTION lime_item_last_content_ad()`,
		`CREATE TRIGGER items_last_content_au AFTER UPDATE OF created_at, series_id, type ON items
FOR EACH ROW WHEN (
  ((OLD.type = 'Episode' AND OLD.series_id <> '')
    OR (NEW.type = 'Episode' AND NEW.series_id <> '')
    OR NEW.type = 'Series')
  AND (OLD.created_at IS DISTINCT FROM NEW.created_at
    OR OLD.series_id IS DISTINCT FROM NEW.series_id
    OR OLD.type IS DISTINCT FROM NEW.type)
) EXECUTE FUNCTION lime_item_last_content_au()`,
	}
	for _, s := range stmts {
		if _, err := d.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) ensurePlaystatesItemMetaPG() error {
	stmts := []string{
		`CREATE OR REPLACE FUNCTION lime_playstates_sync_item_ai() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  UPDATE playstates SET
    series_id = COALESCE((SELECT series_id FROM items WHERE id = NEW.item_id), ''),
    library_id = COALESCE((SELECT library_id FROM items WHERE id = NEW.item_id), ''),
    item_type = COALESCE((SELECT type FROM items WHERE id = NEW.item_id), '')
  WHERE user_id = NEW.user_id AND item_id = NEW.item_id;
  RETURN NULL;
END;
$$`,
		`CREATE OR REPLACE FUNCTION lime_items_sync_playstates_au() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  UPDATE playstates SET
    series_id = COALESCE(NEW.series_id, ''),
    library_id = NEW.library_id,
    item_type = NEW.type
  WHERE item_id = NEW.id;
  RETURN NULL;
END;
$$`,
		`DROP TRIGGER IF EXISTS playstates_sync_item_ai ON playstates`,
		`CREATE TRIGGER playstates_sync_item_ai AFTER INSERT ON playstates FOR EACH ROW
EXECUTE FUNCTION lime_playstates_sync_item_ai()`,
		`DROP TRIGGER IF EXISTS items_sync_playstates_au ON items`,
		`CREATE TRIGGER items_sync_playstates_au AFTER UPDATE OF series_id, type, library_id ON items
FOR EACH ROW WHEN (OLD.series_id IS DISTINCT FROM NEW.series_id
  OR OLD.type IS DISTINCT FROM NEW.type
  OR OLD.library_id IS DISTINCT FROM NEW.library_id)
EXECUTE FUNCTION lime_items_sync_playstates_au()`,
	}
	for _, s := range stmts {
		if _, err := d.Exec(s); err != nil {
			return err
		}
	}
	return nil
}
