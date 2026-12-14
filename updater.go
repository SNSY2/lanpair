package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	appVersion       = "1.3.0"
	releaseRepo      = "SNSY2/lanpair"
	releaseAPIURL    = "https://api.github.com/repos/" + releaseRepo + "/releases/latest"
	releasePageURL   = "https://github.com/" + releaseRepo + "/releases/latest"
	releaseAssetName = "lanpair-windows-amd64.exe"
	checksumAsset    = "checksums.txt"
	maxReleaseBytes  = 64 << 20
)

type updateInfo struct {
	Current    string `json:"current"`
	State      string `json:"state"`
	Latest     string `json:"latest,omitempty"`
	ReleaseURL string `json:"releaseUrl,omitempty"`
	Notes      string `json:"notes,omitempty"`
	Progress   int    `json:"progress,omitempty"`
	Error      string `json:"error,omitempty"`
	CheckedAt  int64  `json:"checkedAt,omitempty"`
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
	Body    string `json:"body"`
	Assets  []struct {
		Name               string `json:"name"`
		Size               int64  `json:"size"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

type updater struct {
	mu             sync.Mutex
	current        string
	apiURL         string
	latestPageURL  string
	downloadBase   string
	allowUntrusted bool
	client         *http.Client
	exePathFn      func() (string, error)
	restartFn      func(exePath string) error
	info           updateInfo
	downloadURL    string
	expectedSHA256 string
	expectedSize   int64
	busy           bool
}

func newUpdater(current string, restartFn func(exePath string) error) *updater {
	u := &updater{
		current:       current,
		apiURL:        releaseAPIURL,
		latestPageURL: releasePageURL,
		downloadBase:  "https://github.com/" + releaseRepo + "/releases/download/",
		exePathFn:     os.Executable,
		restartFn:     restartFn,
		info: updateInfo{
			Current:    current,
			State:      "idle",
			ReleaseURL: releasePageURL,
		},
	}
	u.client = newUpdateHTTPClient(false)
	return u
}

func newUpdateHTTPClient(allowUntrusted bool) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = resolveProxyURL
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("重定向次数过多")
			}
			if !allowUntrusted && !trustedDownloadURL(req.URL) {
				return fmt.Errorf("不受信任的下载地址: %s", req.URL.Host)
			}
			return nil
		},
	}
}

func trustedDownloadURL(u *url.URL) bool {
	if u == nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "github.com" ||
		host == "api.github.com" ||
		strings.HasSuffix(host, ".github.com") ||
		host == "githubusercontent.com" ||
		strings.HasSuffix(host, ".githubusercontent.com")
}

func parseVersion(raw string) ([3]int, bool) {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(raw, "v"), "V"))
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

func newerVersion(latest, current string) bool {
	a, okA := parseVersion(latest)
	b, okB := parseVersion(current)
	if !okA || !okB {
		return false
	}
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func normalizeVersion(raw string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(raw, "v"), "V"))
}

func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func parseChecksumText(text, assetName string) string {
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && isSHA256Hex(fields[0]) {
			name := strings.TrimPrefix(fields[len(fields)-1], "*")
			if strings.EqualFold(filepath.Base(name), assetName) {
				return strings.ToLower(fields[0])
			}
		}
	}
	return ""
}

func parseReleaseBodySHA256(body string) string {
	lines := strings.Split(body, "\n")
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.Contains(strings.ToUpper(line), "SHA-256") || strings.Contains(strings.ToUpper(line), "SHA256") {
			for _, field := range strings.Fields(line) {
				cand := strings.Trim(field, "`*:,;")
				if isSHA256Hex(cand) {
					return strings.ToLower(cand)
				}
			}
			for j := i + 1; j < len(lines) && j <= i+3; j++ {
				cand := strings.Trim(strings.TrimSpace(lines[j]), "`* ")
				if isSHA256Hex(cand) {
					return strings.ToLower(cand)
				}
			}
		}
	}
	return ""
}

func summarizeReleaseNotes(body string) string {
	var kept []string
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "SHA-256") || isSHA256Hex(line) ||
			strings.HasPrefix(line, "[查看使用说明]") || strings.HasPrefix(line, "请在可信网络中使用") ||
			strings.HasPrefix(line, "适用于 Windows") {
			continue
		}
		if strings.HasPrefix(line, "### ") {
			continue
		}
		line = strings.TrimPrefix(line, "- ")
		line = strings.ReplaceAll(line, "**", "")
		line = strings.ReplaceAll(line, "`", "")
		kept = append(kept, line)
		if len(kept) >= 5 {
			break
		}
	}
	return strings.Join(kept, "\n")
}

func (u *updater) snapshot() updateInfo {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.info
}

func (u *updater) fetchChecksum(ctx context.Context, checksumURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", checksumURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "LanPair/"+u.current)
	resp, err := u.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("校验文件下载失败 (HTTP %d)", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", err
	}
	sum := parseChecksumText(string(data), releaseAssetName)
	if sum == "" {
		return "", errors.New("未在校验文件中找到匹配的安装包哈希")
	}
	return sum, nil
}

func (u *updater) fetchLatestViaAPI(ctx context.Context) (*githubRelease, int, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u.apiURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "LanPair/"+u.current)
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return nil, resp.StatusCode, err
	}
	return &rel, 200, nil
}

func (u *updater) fetchLatestViaRedirect(ctx context.Context) (*githubRelease, error) {
	if u.latestPageURL == "" {
		return nil, errors.New("未配置备用更新地址")
	}
	noRedirect := *u.client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	req, err := http.NewRequestWithContext(ctx, "HEAD", u.latestPageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "LanPair/"+u.current)
	resp, err := noRedirect.Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if loc == "" {
		return nil, fmt.Errorf("未获取到版本跳转信息（HTTP %d）", resp.StatusCode)
	}
	target, err := req.URL.Parse(loc)
	if err != nil {
		return nil, err
	}
	if !u.allowUntrusted && !trustedDownloadURL(target) {
		return nil, errors.New("版本跳转地址不受信任")
	}
	const marker = "/releases/tag/"
	idx := strings.Index(target.Path, marker)
	if idx < 0 {
		return nil, errors.New("未解析到最新版本号")
	}
	tag := strings.Trim(target.Path[idx+len(marker):], "/")
	if tag == "" || strings.Contains(tag, "/") {
		return nil, errors.New("版本号格式无效")
	}
	rel := &githubRelease{
		TagName: tag,
		HTMLURL: target.String(),
	}
	if u.downloadBase != "" {
		base := strings.TrimRight(u.downloadBase, "/") + "/" + url.PathEscape(tag) + "/"
		rel.Assets = append(rel.Assets,
			struct {
				Name               string `json:"name"`
				Size               int64  `json:"size"`
				BrowserDownloadURL string `json:"browser_download_url"`
			}{Name: releaseAssetName, Size: 1, BrowserDownloadURL: base + releaseAssetName},
			struct {
				Name               string `json:"name"`
				Size               int64  `json:"size"`
				BrowserDownloadURL string `json:"browser_download_url"`
			}{Name: checksumAsset, Size: 1, BrowserDownloadURL: base + checksumAsset},
		)
	}
	return rel, nil
}

func (u *updater) check(manual bool) updateInfo {
	u.mu.Lock()
	if u.busy {
		info := u.info
		u.mu.Unlock()
		return info
	}
	u.busy = true
	if manual {
		u.info.State = "checking"
		u.info.Error = ""
	}
	u.mu.Unlock()

	defer func() {
		u.mu.Lock()
		u.busy = false
		u.mu.Unlock()
	}()

	timeout := 8 * time.Second
	if manual {
		timeout = 12 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	rel, status, err := u.fetchLatestViaAPI(ctx)
	if err != nil {
		fallback, fbErr := u.fetchLatestViaRedirect(ctx)
		if fbErr != nil {
			if status > 0 {
				return u.recordCheckError(manual, fmt.Sprintf("检查更新失败（HTTP %d）", status))
			}
			return u.recordCheckError(manual, "无法连接 GitHub，请检查网络或代理后重试")
		}
		rel = fallback
	}

	latest := normalizeVersion(rel.TagName)
	now := time.Now().UnixMilli()
	pageURL := rel.HTMLURL
	if pageURL == "" {
		pageURL = releasePageURL
	}

	if !newerVersion(latest, u.current) {
		u.mu.Lock()
		u.info = updateInfo{
			Current:    u.current,
			State:      "latest",
			Latest:     latest,
			ReleaseURL: pageURL,
			CheckedAt:  now,
		}
		u.downloadURL = ""
		u.expectedSHA256 = ""
		u.expectedSize = 0
		info := u.info
		u.mu.Unlock()
		return info
	}

	var binURL, sumURL string
	var binSize int64
	for _, a := range rel.Assets {
		switch {
		case strings.EqualFold(a.Name, releaseAssetName):
			binURL = a.BrowserDownloadURL
			binSize = a.Size
		case strings.EqualFold(a.Name, checksumAsset):
			sumURL = a.BrowserDownloadURL
		}
	}
	if binURL == "" || binSize <= 0 || binSize > maxReleaseBytes {
		return u.recordCheckError(manual, "新版本缺少可用的 Windows 安装包")
	}
	parsedBin, err := url.Parse(binURL)
	if err != nil || (!u.allowUntrusted && !trustedDownloadURL(parsedBin)) {
		return u.recordCheckError(manual, "新版本下载地址不受信任")
	}

	var sum string
	if sumURL != "" {
		if parsedSum, err := url.Parse(sumURL); err == nil && (u.allowUntrusted || trustedDownloadURL(parsedSum)) {
			sum, _ = u.fetchChecksum(ctx, sumURL)
		}
	}
	if sum == "" {
		sum = parseReleaseBodySHA256(rel.Body)
	}
	if sum == "" {
		return u.recordCheckError(manual, "新版本缺少 SHA-256 校验值，请前往 GitHub 手动下载")
	}

	u.mu.Lock()
	u.downloadURL = binURL
	u.expectedSHA256 = sum
	u.expectedSize = binSize
	u.info = updateInfo{
		Current:    u.current,
		State:      "available",
		Latest:     latest,
		ReleaseURL: pageURL,
		Notes:      summarizeReleaseNotes(rel.Body),
		CheckedAt:  now,
	}
	info := u.info
	u.mu.Unlock()
	return info
}

func (u *updater) recordCheckError(manual bool, msg string) updateInfo {
	u.mu.Lock()
	defer u.mu.Unlock()
	if manual {
		u.info.State = "error"
		u.info.Error = msg
		u.info.CheckedAt = time.Now().UnixMilli()
	}
	return u.info
}

func (u *updater) startApply() error {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return errors.New("正在检查或下载更新，请稍候")
	}
	if u.downloadURL == "" || u.expectedSHA256 == "" {
		u.mu.Unlock()
		return errors.New("当前没有可安装的更新，请先检查更新")
	}
	u.busy = true
	u.info.State = "downloading"
	u.info.Progress = 0
	u.info.Error = ""
	binURL := u.downloadURL
	expectedSum := u.expectedSHA256
	expectedSize := u.expectedSize
	u.mu.Unlock()

	go u.runApply(binURL, expectedSum, expectedSize)
	return nil
}

func (u *updater) setApplyError(msg string) {
	u.mu.Lock()
	u.busy = false
	u.info.State = "error"
	u.info.Error = msg
	u.mu.Unlock()
}

func (u *updater) runApply(binURL, expectedSum string, expectedSize int64) {
	exePath, err := u.exePathFn()
	if err != nil || exePath == "" {
		u.setApplyError("无法定位当前程序路径，请前往 GitHub 手动下载覆盖")
		return
	}
	exePath, _ = filepath.Abs(exePath)
	dir := filepath.Dir(exePath)
	tmpPath := filepath.Join(dir, filepath.Base(exePath)+".new-"+rand.Text()[:8]+".tmp")

	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0755)
	if err != nil {
		u.setApplyError("当前文件夹没有写入权限，请将程序移到可写目录或手动下载覆盖")
		return
	}
	cleanupTmp := true
	defer func() {
		f.Close()
		if cleanupTmp {
			os.Remove(tmpPath)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", binURL, nil)
	if err != nil {
		u.setApplyError("无法创建下载请求")
		return
	}
	req.Header.Set("User-Agent", "LanPair/"+u.current)
	resp, err := u.client.Do(req)
	if err != nil {
		u.setApplyError("下载更新失败，请检查网络或代理后重试")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		u.setApplyError(fmt.Sprintf("下载更新失败（HTTP %d）", resp.StatusCode))
		return
	}

	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}
	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, maxReleaseBytes+1)
	buf := make([]byte, 32<<10)
	var written int64
	for {
		n, readErr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxReleaseBytes {
				u.setApplyError("更新包体积异常，已取消升级")
				return
			}
			if _, err := f.Write(buf[:n]); err != nil {
				u.setApplyError("写入新版本文件失败，请检查磁盘空间")
				return
			}
			hasher.Write(buf[:n])
			if total > 0 {
				pct := int(written * 100 / total)
				if pct > 99 {
					pct = 99
				}
				u.mu.Lock()
				u.info.Progress = pct
				u.mu.Unlock()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			u.setApplyError("下载中断，请重试或手动下载")
			return
		}
	}
	if err := f.Close(); err != nil {
		u.setApplyError("保存新版本文件失败")
		return
	}

	gotSum := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(gotSum, expectedSum) {
		u.setApplyError("安装包 SHA-256 校验失败，已取消升级")
		return
	}

	if err := swapExecutable(exePath, tmpPath); err != nil {
		u.setApplyError("替换程序文件失败：" + err.Error())
		return
	}
	cleanupTmp = false

	u.mu.Lock()
	u.info.Progress = 100
	u.info.State = "restarting"
	u.info.Error = ""
	u.mu.Unlock()

	if u.restartFn != nil {
		// Give the browser one short poll cycle to read the "restarting" state before closing the server.
		time.Sleep(700 * time.Millisecond)
		if err := u.restartFn(exePath); err != nil {
			u.setApplyError("新版本已就绪但自动重启失败，请手动重新打开程序")
		}
	}
}

func swapExecutable(exePath, newPath string) error {
	oldPath := exePath + ".old"
	_ = os.Remove(oldPath)
	if err := os.Rename(exePath, oldPath); err != nil {
		return err
	}
	if err := os.Rename(newPath, exePath); err != nil {
		_ = os.Rename(oldPath, exePath)
		return err
	}
	return nil
}

func cleanupOldExecutable() {
	exePath, err := os.Executable()
	if err != nil || exePath == "" {
		return
	}
	oldPath := exePath + ".old"
	if _, err := os.Stat(oldPath); err != nil {
		return
	}
	go func() {
		for i := 0; i < 6; i++ {
			if err := os.Remove(oldPath); err == nil || os.IsNotExist(err) {
				return
			}
			time.Sleep(400 * time.Millisecond)
		}
	}()
}
