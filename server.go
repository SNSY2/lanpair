package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxBytes = 8 << 30
	maxItems = 500
	maxText  = 64 << 10
)

type entry struct {
	ID   string `json:"id"`
	From string `json:"from"`
	At   int64  `json:"at"`
	Text string `json:"text,omitempty"`
	Name string `json:"name,omitempty"`
	Size int64  `json:"size"`
	file *os.File
}
type view struct {
	Role      string            `json:"role"`
	Epoch     string            `json:"epoch"`
	Code      string            `json:"code,omitempty"`
	Addresses []string          `json:"addresses,omitempty"`
	Names     map[string]string `json:"names,omitempty"`
	Peer      string            `json:"peer,omitempty"`
	Online    bool              `json:"online"`
	Items     []entry           `json:"items"`
	Offset    int               `json:"offset"`
	Used      int64             `json:"used"`
	Update    *updateInfo       `json:"update,omitempty"`
}

type room struct {
	mu                          sync.Mutex
	secret, cookie              string
	addresses                   []string
	names                       map[string]string
	find                        func() []string
	updater                     *updater
	code, epoch, guest, guestIP string
	hostSeen, guestSeen         time.Time
	failures                    int
	until                       time.Time
	items                       []entry
	used, reserved              int64
	uploads                     map[*http.ResponseController]string
}

func newRoom(addresses []string) *room {
	s := &room{secret: rand.Text(), cookie: "lanpair_" + rand.Text(), addresses: addresses,
		uploads: make(map[*http.ResponseController]string)}
	s.clear()
	return s
}

func (s *room) rotateCode() {
	for old := s.code; old == s.code; {
		n, err := rand.Int(rand.Reader, big.NewInt(1000000))
		if err != nil {
			panic(err)
		}
		s.code = fmt.Sprintf("%06d", n.Int64())
	}
}

// clear is called under the session lock, or before serving starts.
func (s *room) clear() {
	// Interrupt stalled bodies without waiting for the peer to close its socket.
	for active := range s.uploads {
		active.SetReadDeadline(time.Now())
	}
	for _, e := range s.items {
		if e.file != nil {
			e.file.Close()
		}
	}
	s.items = []entry{}
	s.used = 0
	s.guest, s.guestIP = "", ""
	s.epoch = rand.Text()
	s.guestSeen = time.Time{}
	s.failures = 0
	s.until = time.Time{}
	s.rotateCode()
}

// leave disconnects the current guest while preserving host records and rotating the pairing code.
func (s *room) leave() {
	for active, who := range s.uploads {
		if who == "guest" {
			active.SetReadDeadline(time.Now())
		}
	}
	s.guest, s.guestIP = "", ""
	s.guestSeen = time.Time{}
	s.failures = 0
	s.until = time.Time{}
	s.rotateCode()
}

func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func (s *room) join(w http.ResponseWriter, r *http.Request, ip string, local bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128))
	if err != nil {
		http.Error(w, "请输入 6 位配对码", 400)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	token := s.secret
	if !local || string(raw) != s.secret {
		if s.guest != "" {
			http.Error(w, "已有设备加入，请在主机上重新配对", 409)
			return
		}
		if time.Now().Before(s.until) {
			http.Error(w, "尝试次数过多，请稍后再试，或在主机上更换配对码", 429)
			return
		}
		if s.code != string(raw) {
			s.failures++
			if s.failures >= 5 {
				s.until = time.Now().Add(30 * time.Second)
				s.failures = 0
			}
			http.Error(w, "配对码不正确，请核对主机上的 6 位数字", 403)
			return
		}
		token = rand.Text()
		s.guest, s.guestIP, s.guestSeen = token, ip, time.Now()
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(200)
}

func (s *room) available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.guest == ""
}

func (s *room) state(r *http.Request, role, host string) view {
	v := view{Role: role, Epoch: s.epoch, Used: s.used}
	now := time.Now()
	if role == "host" {
		s.hostSeen = now
		v.Addresses = s.addresses
		v.Names = s.names
		if s.guest == "" {
			v.Code = s.code
		}
		v.Peer = s.guestIP
		v.Online = now.Sub(s.guestSeen) < 12*time.Second
		if s.updater != nil {
			info := s.updater.snapshot()
			v.Update = &info
		}
	} else {
		s.guestSeen = now
		v.Peer = host
		v.Online = now.Sub(s.hostSeen) < 12*time.Second
	}
	q := r.URL.Query()
	if n, err := strconv.Atoi(q.Get("after")); err == nil && n >= 0 && n <= len(s.items) && q.Get("epoch") == s.epoch {
		v.Offset = n
	}
	v.Items = s.items[v.Offset:]
	return v
}

func (s *room) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	host, _, _ := net.SplitHostPort(r.Host)
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	local := ip == "127.0.0.1" && host == "127.0.0.1"
	path := r.URL.Path
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
		http.Error(w, "来源不匹配", 403)
		return
	}
	if r.Method == "POST" && r.Header.Get("X-LanPair") != "1" {
		http.Error(w, "请求无效", 403)
		return
	}
	if r.Method == "POST" && path == "/api/join" {
		s.join(w, r, ip, local)
		return
	}
	c, err := r.Cookie(s.cookie)
	if err != nil {
		http.Error(w, "请先配对", 401)
		return
	}
	s.mu.Lock()
	var role string
	switch {
	case local && c.Value == s.secret:
		role = "host"
	case s.guest != "" && c.Value == s.guest && ip == s.guestIP:
		role = "guest"
	default:
		s.mu.Unlock()
		http.Error(w, "连接已结束，请重新配对", 401)
		return
	}

	if r.Method == "GET" {
		if path == "/api/state" {
			v := s.state(r, role, host)
			s.mu.Unlock()
			respond(w, v)
			return
		}
		if id, ok := strings.CutPrefix(path, "/file/"); ok {
			for _, e := range s.items {
				if e.ID == id && e.file != nil {
					s.mu.Unlock()
					w.Header().Set("Content-Type", "application/octet-stream")
					w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": e.Name}))
					http.ServeContent(w, r, "", time.Time{}, io.NewSectionReader(e.file, 0, e.Size))
					return
				}
			}
		}
		s.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if r.Method != "POST" {
		s.mu.Unlock()
		http.Error(w, "请求方式无效", 405)
		return
	}
	if r.Header.Get("X-Session") != s.epoch {
		s.mu.Unlock()
		http.Error(w, "会话已更换，请重新发送", 409)
		return
	}
	if role == "guest" && path == "/api/leave" {
		s.leave()
		s.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: s.cookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		w.WriteHeader(200)
		return
	}
	if role == "host" {
		switch path {
		case "/api/reset":
			s.clear()
			s.mu.Unlock()
			w.WriteHeader(200)
			return
		case "/api/discover":
			s.mu.Unlock()
			var found []string
			if s.find != nil {
				found = s.find()
			}
			respond(w, found)
			return
		case "/api/update/check":
			upd := s.updater
			s.mu.Unlock()
			if upd == nil {
				http.Error(w, "当前环境不支持自动更新", 404)
				return
			}
			respond(w, upd.check(true))
			return
		case "/api/update/apply":
			upd := s.updater
			s.mu.Unlock()
			if upd == nil {
				http.Error(w, "当前环境不支持自动更新", 404)
				return
			}
			if err := upd.startApply(); err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
			respond(w, upd.snapshot())
			return
		}
	}
	if path != "/api/message" && path != "/api/file" {
		s.mu.Unlock()
		http.Error(w, "请求操作不允许", 403)
		return
	}
	if len(s.items)+len(s.uploads) >= maxItems {
		s.mu.Unlock()
		http.Error(w, "已达 500 条，请先下载文件，再由主机清空记录", 409)
		return
	}

	e := entry{From: role, ID: rand.Text()}
	if path == "/api/file" {
		e.Name = r.URL.Query().Get("name")
		e.Size = r.ContentLength
		if !validName(e.Name) || e.Size < 0 {
			s.mu.Unlock()
			http.Error(w, "请检查文件名和文件大小", 400)
			return
		}
		if e.Size > maxBytes-s.used-s.reserved {
			s.mu.Unlock()
			http.Error(w, "单次会话的文件总量不能超过 8 GB，请先下载并清空记录", 413)
			return
		}
	}
	active := http.NewResponseController(w)
	s.uploads[active] = role
	s.reserved += e.Size
	epoch := s.epoch
	guestToken := s.guest
	s.mu.Unlock()

	// Never hold the room lock across a network or disk read.
	status, msg := receive(w, r, &e)
	s.mu.Lock()
	delete(s.uploads, active)
	s.reserved -= e.Size
	if epoch != s.epoch || (role == "guest" && s.guest != guestToken) {
		status, msg = 409, "会话已更换，请重新发送"
	}
	if status == 200 {
		e.At = time.Now().UnixMilli()
		s.items = append(s.items, e)
		s.used += e.Size
	}
	s.mu.Unlock()
	if status != 200 {
		if e.file != nil {
			e.file.Close()
		}
		http.Error(w, msg, status)
		return
	}
	w.WriteHeader(200)
}

func validName(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 1024 && utf8.ValidString(name) &&
		!strings.ContainsAny(name, "/\\:") && strings.IndexFunc(name, unicode.IsControl) < 0
}

func receive(w http.ResponseWriter, r *http.Request, e *entry) (int, string) {
	if e.Name == "" {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxText))
		if err != nil {
			return 413, "文字过长，每条最多 64 KB"
		}
		if !utf8.Valid(data) || strings.TrimSpace(string(data)) == "" {
			return 400, "请输入文字"
		}
		e.Text = string(data)
		return 200, ""
	}
	f, err := newSpool()
	if err != nil {
		return 507, "无法在主机创建临时文件，请检查磁盘空间"
	}
	e.file = f
	if _, err = io.CopyN(f, r.Body, e.Size); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return 400, "文件传输中断，请重试"
		}
		return 500, "文件未传完，请检查网络和主机磁盘空间"
	}
	return 200, ""
}
