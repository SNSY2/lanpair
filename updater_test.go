package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestVersionComparison(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"v1.3.1", "1.3.0", true},
		{"1.4.0", "1.3.9", true},
		{"2.0.0", "1.9.9", true},
		{"v1.3.0", "1.3.0", false},
		{"1.2.9", "1.3.0", false},
		{"invalid", "1.3.0", false},
	}
	for _, c := range cases {
		if got := newerVersion(c.latest, c.current); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v, want %v", c.latest, c.current, got, c.want)
		}
	}
}

func TestChecksumParsing(t *testing.T) {
	sum := "3d69602031bee3f0a1d794b8ba50cee6e36089091c1802a497a8edbf6b447a97"
	if got := parseChecksumText(sum+"  lanpair-windows-amd64.exe\n", releaseAssetName); got != sum {
		t.Fatalf("parseChecksumText got %q, want %q", got, sum)
	}
	body := "更新说明\n\nSHA-256\n" + sum + "\n"
	if got := parseReleaseBodySHA256(body); got != sum {
		t.Fatalf("parseReleaseBodySHA256 got %q, want %q", got, sum)
	}
	if got := selectProxyEntry("http=127.0.0.1:7897;https=127.0.0.1:7898", "https"); got != "127.0.0.1:7898" {
		t.Fatalf("selectProxyEntry got %q", got)
	}
	if got := selectProxyEntry("127.0.0.1:7897", "https"); got != "127.0.0.1:7897" {
		t.Fatalf("selectProxyEntry bare got %q", got)
	}
}

func TestUpdaterCheckApplyAndSwap(t *testing.T) {
	newPayload := []byte("new-lanpair-binary-v1.4.0")
	sumBytes := sha256.Sum256(newPayload)
	sumHex := hex.EncodeToString(sumBytes[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.4.0",
				"html_url": srv.URL + "/releases/v1.4.0",
				"body":     "### v1.4.0 更新内容\n- **更快传输**：优化性能\n\nSHA-256\n" + sumHex,
				"assets": []map[string]any{
					{
						"name":                 releaseAssetName,
						"size":                 len(newPayload),
						"browser_download_url": srv.URL + "/bin",
					},
					{
						"name":                 checksumAsset,
						"size":                 96,
						"browser_download_url": srv.URL + "/checksums.txt",
					},
				},
			})
		case "/checksums.txt":
			w.Write([]byte(sumHex + "  " + releaseAssetName + "\n"))
		case "/bin":
			w.Write(newPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	exePath := filepath.Join(dir, "lanpair-windows-amd64.exe")
	if err := os.WriteFile(exePath, []byte("old-v1.3.0"), 0755); err != nil {
		t.Fatal(err)
	}

	restarted := make(chan string, 1)
	u := newUpdater("1.3.0", func(path string) error {
		restarted <- path
		return nil
	})
	u.apiURL = srv.URL + "/latest"
	u.allowUntrusted = true
	u.client = newUpdateHTTPClient(true)
	u.exePathFn = func() (string, error) { return exePath, nil }

	info := u.check(true)
	if info.State != "available" || info.Latest != "1.4.0" {
		t.Fatalf("unexpected check info: %#v", info)
	}
	if err := u.startApply(); err != nil {
		t.Fatalf("startApply failed: %v", err)
	}
	select {
	case gotPath := <-restarted:
		if gotPath != exePath {
			t.Fatalf("restarted %q, want %q", gotPath, exePath)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for restart; state=%#v", u.snapshot())
	}

	replaced, err := os.ReadFile(exePath)
	if err != nil || string(replaced) != string(newPayload) {
		t.Fatalf("replaced binary mismatch: got %q err %v", replaced, err)
	}
	oldBackup, err := os.ReadFile(exePath + ".old")
	if err != nil || string(oldBackup) != "old-v1.3.0" {
		t.Fatalf("old backup mismatch: got %q err %v", oldBackup, err)
	}
}

func TestUpdaterRejectsBadSHA256(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.4.0",
				"html_url": srv.URL + "/releases/v1.4.0",
				"body":     "SHA-256\n0000000000000000000000000000000000000000000000000000000000000000",
				"assets": []map[string]any{
					{
						"name":                 releaseAssetName,
						"size":                 10,
						"browser_download_url": srv.URL + "/bin",
					},
				},
			})
		case "/bin":
			w.Write([]byte("tampered!!"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	exePath := filepath.Join(dir, "lanpair.exe")
	if err := os.WriteFile(exePath, []byte("original"), 0755); err != nil {
		t.Fatal(err)
	}

	u := newUpdater("1.3.0", func(string) error {
		t.Error("restart must not run on bad checksum")
		return nil
	})
	u.apiURL = srv.URL + "/latest"
	u.allowUntrusted = true
	u.client = newUpdateHTTPClient(true)
	u.exePathFn = func() (string, error) { return exePath, nil }

	if info := u.check(true); info.State != "available" {
		t.Fatalf("expected available, got %#v", info)
	}
	if err := u.startApply(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st := u.snapshot(); st.State == "error" {
			got, _ := os.ReadFile(exePath)
			if string(got) != "original" {
				t.Fatalf("original executable modified: %q", got)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("expected error state, got %#v", u.snapshot())
}

func TestUpdaterFallsBackOnAPIRateLimit(t *testing.T) {
	payload := []byte("fallback-release-v1.4.0")
	sumBytes := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sumBytes[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/latest":
			http.Error(w, "API rate limit exceeded", 403)
		case "/releases/latest":
			w.Header().Set("Location", srv.URL+"/releases/tag/v1.4.0")
			w.WriteHeader(302)
		case "/releases/download/v1.4.0/" + checksumAsset:
			w.Write([]byte(sumHex + "  " + releaseAssetName + "\n"))
		case "/releases/download/v1.4.0/" + releaseAssetName:
			w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	u := newUpdater("1.3.0", nil)
	u.apiURL = srv.URL + "/api/latest"
	u.latestPageURL = srv.URL + "/releases/latest"
	u.downloadBase = srv.URL + "/releases/download/"
	u.allowUntrusted = true
	u.client = newUpdateHTTPClient(true)

	info := u.check(true)
	if info.State != "available" || info.Latest != "1.4.0" {
		t.Fatalf("expected redirect fallback to detect v1.4.0, got %#v", info)
	}
}
