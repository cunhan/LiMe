# Changelog

## [v1.23.41] - 2026-12-26

### 新增
- **PostgreSQL 数据库支持**：存储层新增 PostgreSQL 驱动（`pgx/v5`），通过驱动层 SQL 方言改写（`?` → `$n`、`INSERT OR IGNORE/REPLACE`、`LIMIT -1`、`rowid`、`INTEGER` → `BIGINT`、`GLOB`/`date()`/`instr` 函数等）复用全部既有查询；FTS5 搜索索引降级为 `ILIKE`（可选 `pg_trgm` GIN 加速）；触发器用 PL/pgSQL 重建；`Ensure*`、备份、优化等按方言分支。
- **运维面板「数据库」设置页**：`/web/` 系统页新增「数据库」标签，展示当前引擎、配置来源、配置文件与 SQLite 路径，支持 SQLite / PostgreSQL 切换、主机/端口/库名/账号/SSL 模式或完整连接串填写、连接测试（`POST /web/api/database/test`）与保存（`PUT /web/api/database`，写入 `<数据目录>/database.json`，重启生效）；支持 `LIME_DATABASE_URL` 环境变量锁定并只读提示。
- **SQLite → PostgreSQL 迁移向导**：面板内置引导与迁移按钮（`GET/POST /web/api/database/migrate`），后台按外键顺序整库单事务复制、校验行数、重置自增序列并重建触发器，轮询展示阶段/当前表/行数进度与各表结果；完成后可自动切换 `database.json` 并提示重启。迁移接口在 PostgreSQL 运行中或目标库非空时拒绝执行。
- **配置模块**：新增 `internal/config` 的 `database.json` 读写（原子写入、0600 权限）、DSN 拼装与密码脱敏、端口解析；`main.go` 按 `LIME_DATABASE_URL` > `database.json` > 默认 SQLite 启动对应存储。
- **测试**：新增 SQL 方言改写、配置读写与环境变量优先级、数据库设置/测试/迁移接口守卫测试；以及连接真实 PostgreSQL 的迁移集成测试（`LIME_TEST_POSTGRES_DSN` + `LIME_TEST_SQLITE` 触发）与 API 冒烟/完整迁移流程测试（默认跳过）。

### 修复
- PostgreSQL 下片源探测/刮削写入失败导致体积与时长缺失：`CASE WHEN ? > 0` 等参数与裸数字比较会被服务端推断为 `int4`，超过 int32 的时长 ticks 报 out of range；改写层把这类数字字面量显式转为 `BIGINT`，并补单测覆盖。
- 相似推荐 SQL 的 `CROSS JOIN ... ON` 改为 `JOIN`，兼容 PostgreSQL（SQLite 同样有效）。
- `PurgeOrphanScrapeFailures` 与 `BackfillPinyin` 的存在性查询改扫布尔值，兼容 PostgreSQL `EXISTS` 返回类型。
- PostgreSQL 下 `/web/api/backup` 提前返回明确的不支持提示（`pg_dump`），不再创建空目录并记为 500。
- Cloudflare Tunnel 等公网反代下无法起播：当上游 302 目标是内网 PanSave 地址时，改由 LiMe 服务端按客户端 UA 中转取流，避免把内网地址暴露给客户端；并跳过预解析 CDN 直链（115 直链与 UA 绑定，UA 不一致会 403）。局域网直连仍保持 302 直连。
- 媒体目录里的本地 ClearLogo（`clearlogo.png` 等）未被读取：扫描器此前只把它当作元数据变更信号，现在解析 NFO `<thumb aspect="clearlogo">` / `<clearlogo>` 及常见本地命名，写入 `logo_path`（`local:` 前缀），透明 PNG 原样提供给 `/Items/{id}/Images/Logo`；重扫与 TMDB 刮削不再覆盖本地标题图。
- PostgreSQL 库使用 `en_US.utf8` 等非 C 排序规则时，扫描收尾的越界清理把全部片源误判为越界并卡死在整库 DELETE：`prefix` 把末尾 `/` 递增成 `0` 的范围上界在忽略标点的排序规则下失效；现在路径前缀比较统一加 `COLLATE "C"` 并补 `idx_media_sources_strm_c` 索引，同时新增真实 PG 排序规则回归测试。
- 查看收藏合集时返回全部合集：合集不在 `items` 表，客户端的 `IsFavorite=true` / `Filters=IsFavorite` 筛选被合集列表忽略，且合集无法收藏。新增 `boxset_favorites` 表保存按用户的合集收藏，收藏开关与 `/BoxSets`、`/Items?IncludeItemTypes=BoxSet`、`/Users/{id}/FavoriteItems`、`/UserItems/{id}/UserData` 全链路支持收藏与筛选。
- 看完一集但没打开下一集的剧从「继续观看」栏目消失：原先 `/Items/Resume` 与首页 `ContinueWatching` 只认 `position_ticks > 0` 的未完成进度，看完一集后进度清零即被移出。现在合并 NextUp 的下一集并按最近观看时间排序、按剧去重，同时尊重 `HideFromResume`、媒体库权限、`IncludeItemTypes` 与显式 `IsResumable=true`。
- 运维面板更新检测写死上游 `Anboyyt/LiMe` 且 `edge` 构建无法提示更新：现在默认检查部署仓库 `cunhan/LiMe`（可用 `LIME_UPDATE_REPO=owner/repo` 覆盖），发布版按 tag 语义版本比对，`edge` 构建由 CI 注入 `LIME_BUILD_SHA` 并与 main 分支最新提交比对。
- 刮削图片改为与 Emby 共用媒体目录并按需下载剧照：海报/背景/季海报/ClearLogo 写入媒体目录（`poster.jpg` / `fanart.jpg` / `seasonNN-poster.jpg` / `clearlogo.png`，`media:` 前缀保护不被重扫降级），废弃下载到 `data/images`；单集剧照只存 `tmdb:` 链接，客户端请求时才下载到 `image-cache/stills`；启动时一次性迁移历史 `images/` 缓存并清理无引用旧图。
- 季海报误写入季目录：`MediaDirForItem` 的季条目改为返回剧集根目录（`seasonNN-poster.jpg` 与剧集海报同目录，与 Emby 及本地季海报读取一致），并在启动时把历史落在季目录的 `media:` 季海报搬回剧集根目录。
- 单集封面切到「TMDB 剧照」后客户端浏览集列表没有剧照下载：此前切换模式只保存设置，需再手动点回填或等每日刮削，数据库中没有 `tmdb:` 链接时客户端拿不到剧照标签。现在开启剧照模式会自动按季回填链接，面板文案同步为「仅记录链接、按需缓存」，并补集列表 DTO → 图片请求触发缓存下载的回归测试。
- 媒体目录里 Emby/tinyMediaManager 风格的本地单集剧照（`<strm 文件名>-thumb.jpg`）未被收录进数据库：扫描器此前只认 `-poster.jpg` / `thumb.jpg`，漏掉 `-thumb.*`，导致有本地剧照的单集图为空。现在补上 `-thumb.jpg/jpeg/png/webp` 识别，并对 `local:` 图片统一加防覆盖保护，TMDB 刮削与剧照回填不再覆盖本地图。
- 非标准季目录的剧集刮削后海报落进季目录、单集没有剧照：扫描器与刮削器对季目录的判定规则不一致（扫描器认资源站 `S01` 目录，刮削器只认 `Season 01`/`S01`），且单集封面会套用目录通用 `poster.jpg`/`fanart.jpg`。现在统一季目录识别规则，单集只认 `<单集文件名>` 专属剧照/背景（不再套季图、也不再以 `local:` 阻止 TMDB 剧照回填），并在启动时把历史落在季目录的剧集/季图片连同单集连带引用一起搬回剧集根目录。
- PostgreSQL 下大库启动扫描卡死在演员索引：按 ID 增量展开演员时 `id IN (...)` 被优化器留在 `LATERAL jsonb_array_elements` 之后，导致每次都全表 `Parallel Seq Scan` 并逐行展开 JSONB，20k 条变更分 50 批反复扫全表。现改为先按主键筛出本批条目及所属剧集的 `people` 再展开 JSONB（单批从分钟级降到约 1 秒），并把扫描变更批次由 20000 降到 2000；启动季目录图片搬迁同时缓存条目与剧目录查询结果，避免重复查库。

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
