-- 「最新一集 / 最近添加内容」按片源最新入库时间排序：
-- items.last_source_ingested_at 由 EnsureItemLastSourceIngested 创建的触发器维护，
-- 单集/电影取本条目的最大 media_sources.ingested_at，剧集取其单集的最大值。
-- 不做历史回填：旧数据该列为 0，排序回退到原有时间；之后新入库片源即会反映。
ALTER TABLE items ADD COLUMN last_source_ingested_at INTEGER NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_media_sources_item_ingested ON media_sources(item_id, ingested_at DESC);
CREATE INDEX IF NOT EXISTS idx_items_series_last_source ON items(series_id, last_source_ingested_at);
