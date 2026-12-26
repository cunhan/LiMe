-- 电影 NFO <set> 对应的合集（Emby/Jellyfin 的 BoxSet）。
-- 单独建表而不是塞进 items：合集不是可播放媒体条目，放在 items 里会被
-- 现有 Movie/Series 列表、搜索、排序、清理等查询误当成普通条目。
CREATE TABLE IF NOT EXISTS boxsets (
    id          TEXT PRIMARY KEY,
    library_id  TEXT NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    sort_name   TEXT NOT NULL DEFAULT '',
    sort_key    TEXT NOT NULL DEFAULT '',
    pinyin      TEXT NOT NULL DEFAULT '',
    pinyin_abbr TEXT NOT NULL DEFAULT '',
    overview    TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_boxsets_library ON boxsets(library_id);
CREATE INDEX IF NOT EXISTS idx_boxsets_sort ON boxsets(sort_key, name);

-- 一个电影只归属一个合集（Kodi/Emby 的 movie NFO 也只有一个 <set>）。
-- 成员删掉时级联清掉关联，空合集由扫描结束后的 DeleteEmptyBoxSets 兜底清理。
CREATE TABLE IF NOT EXISTS boxset_items (
    boxset_id TEXT NOT NULL REFERENCES boxsets(id) ON DELETE CASCADE,
    item_id   TEXT NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    PRIMARY KEY (boxset_id, item_id)
);

CREATE INDEX IF NOT EXISTS idx_boxset_items_item ON boxset_items(item_id);
