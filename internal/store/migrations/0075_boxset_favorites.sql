-- 用户对合集的收藏状态。playstates.item_id 有 items(id) 外键约束，
-- 而合集单独存放在 boxsets 表，不能复用 playstates 存收藏。
CREATE TABLE IF NOT EXISTS boxset_favorites (
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    boxset_id  TEXT NOT NULL REFERENCES boxsets(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, boxset_id)
);

CREATE INDEX IF NOT EXISTS idx_boxset_favorites_boxset ON boxset_favorites(boxset_id);
