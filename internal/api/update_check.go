package api

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"lime/internal/version"
)

// 版本检查：面板里提示有没有新版本。查 GitHub，失败静默，
// 结果缓存 6 小时，避免匿名 API 的 60 次/小时额度被面板刷新打满。
// 缓存过期后先返回旧结果并后台单飞刷新，不让面板请求等 GitHub。
//
// 发布版（vX.Y.Z）比对仓库 tag 的最大语义版本；edge 构建没有语义版本号，
// 比对 main 分支最新 commit 与构建时注入的 Commit SHA。
// 仓库默认指向部署者自己的仓库，可用 LIME_UPDATE_REPO=owner/repo 覆盖。

const (
	defaultUpdateRepo = "cunhan/LiMe"
	updateRepoEnv     = "LIME_UPDATE_REPO"
	updateBranch      = "main"
	updateCheckTTL    = 6 * time.Hour
	updateCheckLimit  = 5 * time.Second
)

var updateCheckHTTPClient = &http.Client{Timeout: updateCheckLimit}

type updateInfo struct {
	Current   string `json:"Current"`
	Latest    string `json:"Latest"`
	HasUpdate bool   `json:"HasUpdate"`
	URL       string `json:"URL"`
	CheckedAt string `json:"CheckedAt"`
	Error     string `json:"Error,omitempty"`
}

var updateCache struct {
	mu         sync.Mutex
	at         time.Time
	info       updateInfo
	refreshing bool
}

// updateCheckFetch 供测试替换，避免测试里真的访问 GitHub。
var updateCheckFetch = func(h *Handler) updateInfo { return h.fetchLatestRelease() }

func (h *Handler) webUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAdmin(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	now := time.Now()
	updateCache.mu.Lock()
	if !updateCache.at.IsZero() && now.Sub(updateCache.at) < updateCheckTTL {
		info := updateCache.info
		updateCache.mu.Unlock()
		writeJSON(w, http.StatusOK, info)
		return
	}
	// 缓存过期或还没有结果：先返回已有结果（没有则返回当前版本壳），
	// 后台单飞刷新，不让面板打开被 GitHub 请求卡住 2–5 秒。
	info := updateCache.info
	if updateCache.at.IsZero() {
		info = updateInfo{
			Current:   version.Version,
			CheckedAt: now.UTC().Format(time.RFC3339),
			URL:       "https://github.com/" + updateRepo() + "/releases",
		}
	}
	if !updateCache.refreshing {
		updateCache.refreshing = true
		go h.refreshUpdateCache()
	}
	updateCache.mu.Unlock()

	writeJSON(w, http.StatusOK, info)
}

func (h *Handler) refreshUpdateCache() {
	info := updateCheckFetch(h)
	updateCache.mu.Lock()
	updateCache.at = time.Now()
	updateCache.info = info
	updateCache.refreshing = false
	updateCache.mu.Unlock()
}

// updateRepo 返回要检查的 GitHub 仓库，格式 owner/repo。
// 非法配置回退到默认仓库，避免拼出不可信的 API 地址。
func updateRepo() string {
	repo := strings.TrimSpace(os.Getenv(updateRepoEnv))
	if !validUpdateRepo(repo) {
		return defaultUpdateRepo
	}
	return repo
}

func validUpdateRepo(repo string) bool {
	parts := strings.Split(repo, "/")
	if len(parts) != 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || len(p) > 100 {
			return false
		}
		for _, r := range p {
			ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.'
			if !ok {
				return false
			}
		}
	}
	return true
}

func githubGET(url string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "LiMe/"+version.Version)
	return updateCheckHTTPClient.Do(req)
}

func (h *Handler) fetchLatestRelease() updateInfo {
	repo := updateRepo()
	info := updateInfo{
		Current:   version.Version,
		CheckedAt: time.Now().UTC().Format(time.RFC3339),
		URL:       "https://github.com/" + repo + "/releases",
	}
	// 发布版按仓库 tag 比对；edge/dev 构建按 main 分支提交比对。
	if _, ok := parseVersion(version.Version); ok {
		return fetchTagUpdate(repo, info)
	}
	return fetchCommitUpdate(repo, info)
}

// fetchTagUpdate 直接拉 tag 列表自己挑最大的语义版本。
// 只打 tag 不建 release 时 /releases/latest 会停在很旧的版本。
func fetchTagUpdate(repo string, info updateInfo) updateInfo {
	resp, err := githubGET("https://api.github.com/repos/" + repo + "/tags?per_page=100")
	if err != nil {
		info.Error = "无法访问 GitHub"
		return info
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		info.Error = "GitHub 返回 " + resp.Status
		return info
	}

	var tags []struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tags); err != nil {
		info.Error = "解析版本信息失败"
		return info
	}

	// tags 接口不保证顺序，自己挑语义版本最大的。
	var best [3]int
	var bestName string
	for _, t := range tags {
		v, ok := parseVersion(t.Name)
		if !ok {
			continue
		}
		if bestName == "" || compareVersion(v, best) > 0 {
			best, bestName = v, t.Name
		}
	}
	if bestName == "" {
		info.Error = "没有找到版本标签"
		return info
	}
	info.Latest = bestName
	info.URL = "https://github.com/" + repo + "/releases/tag/" + bestName
	info.HasUpdate = versionNewer(version.Version, info.Latest)
	return info
}

// fetchCommitUpdate 用于 edge 构建：比对本地构建 SHA 与仓库 main 最新提交。
func fetchCommitUpdate(repo string, info updateInfo) updateInfo {
	resp, err := githubGET("https://api.github.com/repos/" + repo + "/commits/" + updateBranch)
	if err != nil {
		info.Error = "无法访问 GitHub"
		return info
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		info.Error = "GitHub 返回 " + resp.Status
		return info
	}

	var payload struct {
		SHA string `json:"sha"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || !isHexSHA(payload.SHA) || len(payload.SHA) < 7 {
		info.Error = "解析版本信息失败"
		return info
	}
	short := payload.SHA
	if len(short) > 7 {
		short = short[:7]
	}
	info.Latest = updateBranch + "@" + short
	info.URL = "https://github.com/" + repo + "/commit/" + payload.SHA
	info.HasUpdate = commitNewer(version.Commit, payload.SHA)
	return info
}

// commitNewer 判断远端提交是否比本地构建提交更新。
// 本地构建未注入 SHA（dev/空）时不提示，避免开发构建误报。
// 支持短 SHA 与完整 SHA 互相匹配。
func commitNewer(current, latest string) bool {
	current = strings.ToLower(strings.TrimSpace(current))
	latest = strings.ToLower(strings.TrimSpace(latest))
	if !isHexSHA(current) || !isHexSHA(latest) || len(current) < 7 || len(latest) < 7 {
		return false
	}
	if len(current) > len(latest) {
		current, latest = latest, current
	}
	return !strings.HasPrefix(latest, current)
}

func isHexSHA(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		ok := r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F'
		if !ok {
			return false
		}
	}
	return true
}

func compareVersion(a, b [3]int) int {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			if a[i] > b[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

// versionNewer 比较 v1.6.3 这类标签。开发构建（dev）不提示。
func versionNewer(current, latest string) bool {
	if current == "" || current == "dev" {
		return false
	}
	cur, ok1 := parseVersion(current)
	lat, ok2 := parseVersion(latest)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < 3; i++ {
		if lat[i] != cur[i] {
			return lat[i] > cur[i]
		}
	}
	return false
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "v"))
	// 去掉 -rc1 / +build 这类后缀
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
