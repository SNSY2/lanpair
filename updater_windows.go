//go:build windows

package main

import (
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

type winHTTPProxyConfig struct {
	AutoDetect    int32
	AutoConfigURL *uint16
	Proxy         *uint16
	ProxyBypass   *uint16
}

var (
	winhttpDLL     = syscall.NewLazyDLL("winhttp.dll")
	getIEProxyProc = winhttpDLL.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	kernel32DLL    = syscall.NewLazyDLL("kernel32.dll")
	globalFreeProc = kernel32DLL.NewProc("GlobalFree")
)

func resolveProxyURL(req *http.Request) (*url.URL, error) {
	if u, err := http.ProxyFromEnvironment(req); err != nil || u != nil {
		return u, err
	}
	raw := windowsSystemProxy(req.URL.Scheme)
	if raw == "" {
		return nil, nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	return url.Parse(raw)
}

func windowsSystemProxy(scheme string) string {
	var cfg winHTTPProxyConfig
	r1, _, _ := getIEProxyProc.Call(uintptr(unsafe.Pointer(&cfg)))
	if cfg.AutoConfigURL != nil {
		globalFreeProc.Call(uintptr(unsafe.Pointer(cfg.AutoConfigURL)))
	}
	if cfg.ProxyBypass != nil {
		globalFreeProc.Call(uintptr(unsafe.Pointer(cfg.ProxyBypass)))
	}
	if cfg.Proxy == nil {
		return ""
	}
	defer globalFreeProc.Call(uintptr(unsafe.Pointer(cfg.Proxy)))
	if r1 == 0 {
		return ""
	}
	raw := strings.TrimSpace(syscall.UTF16ToString((*[4096]uint16)(unsafe.Pointer(cfg.Proxy))[:]))
	return selectProxyEntry(raw, scheme)
}

func selectProxyEntry(raw, scheme string) string {
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "=") {
		return raw
	}
	want := strings.ToLower(scheme)
	var fallback string
	for _, part := range strings.Split(raw, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || v == "" {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if k == want {
			return v
		}
		if k == "http" && fallback == "" {
			fallback = v
		}
	}
	return fallback
}

func launchUpdatedExecutable(exePath string) error {
	cmd := exec.Command(exePath, os.Args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Start()
}
