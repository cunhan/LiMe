# Changelog

## [v1.23.40] - 2026-12-26

### 新增
- **NFO 合集（`<set>`）与 Emby/Jellyfin BoxSet 兼容**：电影 NFO 解析 `<set><name>`、`<overview>` 及纯文本写法写入合集；新增迁移 `0074_boxsets.sql`（`boxsets` / `boxset_items`），扫描入库后同步成员关系，NFO 修改或移除 `<set>` 时自动换绑/移出并清理空合集。
- **合集接口**：新增 `GET /BoxSets`、`GET /Users/{userId}/BoxSets`、`GET /BoxSets/{id}`、`GET /BoxSets/{id}/Items`、`GET /Items/{id}/Collections`；`/Items` 支持 `ParentId=合集` 返回成员、`IncludeItemTypes=BoxSet` 返回合集卡片、`ListItemIds` 只返回包含指定条目（任一）的合集（兼容 Emby 电影详情页的 `IncludeItemTypes=Playlist,BoxSet&ListItemIds={电影ID}` 与 `ParentId=电影ID` 写法）；`/Items/{id}` 返回合集详情，`/Items/Counts` 的 `BoxSetCount` 改为真实数量；合集封面/背景图回退使用首个有图成员。
- **季 NFO 与季海报**：解析 `<season>` / `<seasonmetadata>` 中的季号、标题、简介、首播日期与年份，并缓存季 NFO 与季海报；本地海报按 `season01-poster.jpg` → `poster.jpg` 查找，并回退到剧集根目录的 `seasonNN-poster.jpg` / `season-specials-poster.jpg`。季名缺失时默认「第 N 季」/「Season NN」，第 0 季为「特别篇」；多版本目录中仅带 `season.nfo` 的目录覆盖默认季名，单文件刷新不重置。

### 修复
- **电影库不再被误识别为剧集**：`movies` 库中带「第 N 话」「SxxEyy」标记的片源，只要同目录 NFO 不是 `<episodedetails>`（含无 NFO）就按电影入库，电影 NFO 的标题/简介/年份/评分/海报恢复生效；NFO 明确为 `<episodedetails>` 时仍保留剧集归属。
- **外挂字幕显示标题统一**：外挂字幕 `DisplayTitle` 改为与内嵌字幕一致的「语言 (格式)」格式（如 `Simplified Chinese (ASS)`、`Japanese (SRT)`），`Title` 保留中文语言名；Web 播放器字幕菜单与 track label 优先使用 `DisplayTitle`。
- **超宽屏分辨率分档**：新增 `internal/resolution`（≤16:9 按高度归档，超宽按像素量几何平均归档），3840×1600 归为 2160p、3440×1440 归为 1440p；应用于片源名称、偏好排序、版本命名/排序与 Web 面板。

### 测试
- 新增合集解析、合集存储生命周期、扫描器 `<set>` 变更、合集 API 兼容与 `ListItemIds` 过滤、电影库类型约束、季 NFO/海报/多版本目录、外挂字幕显示标题、超宽屏分辨率等单元测试，`go test ./...` 全部通过。

## [v1.23.39] - 2026-12-25

### 新增
- **NFO 元数据优先的剧集识别**：`parseEntry` 优先采用 `<episodedetails>` 中的 `<season>` / `<episode>`，覆盖文件名与目录名推断；个别 STRM 缺少同名 NFO 时，沿用同目录单集 NFO 的季号并从文件名补齐集号。
- **剧集库类型约束与兜底**：`tvshows` 类型库中未能解析出季集的 STRM 不再降级为 Movie，自动归入同目录剧集（季号：同目录 NFO → 路径 `Sxx` → 默认第 1 季；集号：文件名标记 → 目录内排序序号）。
- **ffprobe / ffmpeg 路径配置与自动发现**：新增 `LIME_FFPROBE_PATH`、`LIME_FFMPEG_PATH`；按「显式配置 → PATH → 数据目录 → 程序目录」查找二进制，兼容 Windows `.exe`。
- **片源体积与码率采集**：解析 ffprobe 的 `format.size` / `format.bit_rate` 并写入片源，容器总码率回填视频轨；体积未知时码率回退到视频轨；手动全量探测支持回填历史数据；Web 面板片源表新增「大小 / 码率」展示。
- **外挂字幕标准语言代码识别**：建立 ISO 639-1/639-2、BCP-47 地区码、发布组简写与中文标签映射表，按分隔符 token 精确匹配，输出规范 ISO 639-2 `Language` 与具体语言 `Title`（如「简体中文」「日语」「法语」），保留 `Forced` / `SDH` 等标记。
- **内嵌字幕显示标题规范化**：内嵌字幕 `DisplayTitle` 统一为「语言 (格式)」，如 `Portuguese (ASS)`、`Simplified Chinese (SRT)`；片源自带的 `Title` 保持原样。

### 修复
- 概览「后台任务」在片源探测禁用时静默隐藏整行 → 始终显示并说明禁用原因。
- 「立即全量探测」因候选/进度仅统计 `probe_status='none'` 且失败片源有 24h 冷却而瞬间结束 → 手动全量纳入 `none` / `failed` / 缺体积片源并强制重试。
- 外挂字幕把裸语言代码（如 `jpn`）直接作为标题显示 → 转为具体语言名；消除 `en` 误伤 `ben` 之类的子串误判。

### 测试
- 新增及更新 NFO 解析、扫描器兜底、探测调度、片源存储、字幕语言与显示标题等单元测试，`go test ./...` 全部通过。
