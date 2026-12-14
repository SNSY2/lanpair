package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

//go:embed web
var web embed.FS

func secondary(name string) bool {
	name = strings.ToLower(name)
	for _, prefix := range []string{"vethernet", "virtualbox", "vmware", "tailscale", "zerotier", "hyper-v", "wsl", "docker", "tap-", "vpn"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func usable(p netip.Prefix) bool {
	return p.Addr().Is4() && p.Addr().IsPrivate() && p.Bits() < 32
}

func networks() ([]netip.Prefix, map[string]string) {
	var primary, other []netip.Prefix
	names := make(map[string]string)
	ifaces, _ := net.Interfaces()
	for _, i := range ifaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, addr := range addrs {
			p, err := netip.ParsePrefix(addr.String())
			if err != nil || !usable(p) {
				continue
			}
			names[p.Addr().String()] = i.Name
			if secondary(i.Name) {
				other = append(other, p)
			} else {
				primary = append(primary, p)
			}
		}
	}
	return append(primary, other...), names
}

func allowed(nets []netip.Prefix, port int, host, remote string) bool {
	dst, err := netip.ParseAddrPort(host)
	if err != nil || int(dst.Port()) != port {
		return false
	}
	src, err := netip.ParseAddrPort(remote)
	if err != nil {
		return false
	}
	if dst.Addr().IsLoopback() {
		return src.Addr().IsLoopback()
	}
	for _, p := range nets {
		if dst.Addr() == p.Addr() && src.Addr().IsPrivate() && p.Contains(src.Addr()) {
			return true
		}
	}
	return false
}

func handler(s *room, nets []netip.Prefix, port int) http.Handler {
	content, _ := fs.Sub(web, "web")
	files := http.FileServer(http.FS(content))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed(nets, port, r.Host, r.RemoteAddr) {
			http.Error(w, "请使用主机显示的局域网地址", 403)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/", "/index.html", "/app.js", "/style.css", "/icon.svg":
			files.ServeHTTP(w, r)
		default:
			s.serve(w, r)
		}
	})
}

func openURL(address string) {
	// Use Windows' default browser without passing the URL through a shell.
	url, _ := syscall.UTF16PtrFromString(address)
	run := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW")
	run.Call(0, 0, uintptr(unsafe.Pointer(url)), 0, 0, 1)
}

func setConsoleTitle(title string) {
	t, _ := syscall.UTF16PtrFromString(title)
	syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleTitleW").Call(uintptr(unsafe.Pointer(t)))
}

func run() error {
	cleanupOldExecutable()
	local := flag.Bool("local", false, "listen only on loopback for testing")
	skip := flag.Bool("no-browser", false, "print the host URL without opening it")
	flag.Parse()
	var nets []netip.Prefix
	var names map[string]string
	var ln net.Listener
	var err error
	if *local {
		ln, err = net.Listen("tcp4", "127.0.0.1:0")
	} else {
		nets, names = networks()
		ln, err = net.Listen("tcp4", ":8731")
		if err != nil {
			ln, err = net.Listen("tcp4", ":0")
		}
	}
	if err != nil {
		return err
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	var addresses []string
	for _, p := range nets {
		addresses = append(addresses, fmt.Sprintf("http://%s:%d", p.Addr(), port))
	}
	s := newRoom(addresses)
	s.names = names
	var discoveryCloser io.Closer
	if !*local && len(nets) > 0 {
		closer, err := listenDiscovery(nets, port, s.available)
		if err == nil {
			discoveryCloser = closer
			defer closer.Close()
		} else {
			fmt.Println("设备发现不可用，仍可通过地址连接。")
		}
		s.find = func() []string { return discover(nets) }
	}

	var srv http.Server
	s.updater = newUpdater(appVersion, func(exePath string) error {
		s.mu.Lock()
		s.clear()
		s.mu.Unlock()
		if discoveryCloser != nil {
			discoveryCloser.Close()
		}
		srv.Close()
		if err := launchUpdatedExecutable(exePath); err != nil {
			return err
		}
		os.Exit(0)
		return nil
	})
	go s.updater.check(false)

	setConsoleTitle("互传 v" + appVersion)
	owner := fmt.Sprintf("http://127.0.0.1:%d/#%s", port, s.secret)
	fmt.Printf("\n  互传 v%s    |    保持此窗口开启，关闭窗口即结束传输。\n \n", appVersion)
	fmt.Println("  本机管理页（仅供本机打开）")
	fmt.Println("  " + owner)
	fmt.Println("\n  另一台电脑请访问以下地址，输入管理页上的 6 位配对码。")
	for i, addr := range addresses {
		fmt.Println("  " + addr + "  " + names[nets[i].Addr().String()])
	}
	if len(addresses) == 0 {
		fmt.Println("  未找到局域网地址。请连接 Wi-Fi 或网线后重新启动。")
	}
	fmt.Println("\n  文件先临时存放在本机，请在退出前下载要保留的文件。")
	srv = http.Server{Handler: handler(s, nets, port), ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 6 * time.Hour, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	if !*skip {
		go openURL(owner)
	}
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Println("无法启动互传，按回车键退出。", err)
		fmt.Scanln()
	}
}
