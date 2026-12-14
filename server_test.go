package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type browser struct {
	t     *testing.T
	base  string
	c     *http.Client
	epoch string
}

func setup(t *testing.T) (*room, *browser, *browser) {
	s := newRoom([]string{"http://192.168.1.3:8731"})
	ts := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(func() { ts.Close(); s.clear() })
	client := func() *browser { jar, _ := cookiejar.New(nil); return &browser{t, ts.URL, &http.Client{Jar: jar}, ""} }
	a, b := client(), client()
	a.post("/api/join", s.secret, 200)
	return s, a, b
}

func (b *browser) request(method, path, body string, status int) ([]byte, http.Header) {
	b.t.Helper()
	req, err := http.NewRequest(method, b.base+path, strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("X-LanPair", "1")
	req.Header.Set("X-Session", b.epoch)
	resp, err := b.c.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != status {
		b.t.Fatalf("%s got status %d body %.200q err %v, want %d", path, resp.StatusCode, data, err, status)
	}
	return data, resp.Header
}

func (b *browser) post(path, body string, status int) {
	b.t.Helper()
	b.request("POST", path, body, status)
}
func (b *browser) state() view {
	b.t.Helper()
	var v view
	data, _ := b.request("GET", "/api/state", "", 200)
	if err := json.Unmarshal(data, &v); err != nil {
		b.t.Fatal(err)
	}
	b.epoch = v.Epoch
	return v
}

func TestSinglePeerAndReset(t *testing.T) {
	s, a, b := setup(t)
	host := a.state()
	if host.Items == nil {
		t.Fatal("an empty room must supply the browser an array, not null")
	}
	if host.Role != "host" || len(host.Code) != 6 || len(host.Addresses) != 1 {
		t.Fatal("host needs pairing info")
	}
	b.request("GET", "/api/state", "", 401)
	b.post("/api/join", "invalid", 403)
	b.post("/api/join", host.Code, 200)
	v := b.state()
	if v.Role != "guest" || v.Code != "" || len(v.Addresses) > 0 || !v.Online || s.available() {
		t.Fatal("guest must see online host only")
	}
	jar, _ := cookiejar.New(nil)
	third := &browser{t, a.base, &http.Client{Jar: jar}, ""}
	third.post("/api/join", host.Code, 409)
	a.post("/api/message", " 你好\n<&> ", 200)
	b.post("/api/message", "收到！", 200)
	v = a.state()
	if len(v.Items) != 2 || v.Items[0].Text != " 你好\n<&> " || v.Items[1].From != "guest" || v.Code != "" {
		t.Fatalf("bad history %#v", v)
	}
	b.post("/api/reset", "", 403)
	a.post("/api/reset", "", 200)
	a.post("/api/message", "上次的异步请求", 409)
	b.request("GET", "/api/state", "", 401)
	next := a.state()
	if next.Code == host.Code || len(next.Items) != 0 || next.Epoch == host.Epoch || !s.available() {
		t.Fatal("reset needs new code and empty history")
	}
	third.post("/api/join", host.Code, 403)
}

func TestWrongCodeThrottleAndOrigin(t *testing.T) {
	_, a, b := setup(t)
	pin := a.state().Code
	req, _ := http.NewRequest("POST", a.base+"/api/join", strings.NewReader(pin))
	req.Header.Set("Origin", "http://example.org")
	req.Header.Set("X-LanPair", "1")
	r, err := b.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 403 {
		t.Fatal("foreign origin accepted")
	}
	for i := 0; i < 5; i++ {
		b.post("/api/join", "wrong", 403)
	}
	b.post("/api/join", pin, 429)
	a.post("/api/reset", "", 200)
	b.post("/api/join", a.state().Code, 200)
}

func TestFileAndTextBoundaries(t *testing.T) {
	_, a, b := setup(t)
	v := a.state()
	text := "内容\x00\xff\n"
	name := "报价 100% + #.txt"
	a.post("/api/file?name="+url.QueryEscape(name), text, 200)
	v = a.state()
	if len(v.Items) != 1 || v.Items[0].Size != int64(len(text)) || v.Items[0].Name != name {
		t.Fatalf("bad file %#v", v)
	}
	path := "/file/" + v.Items[0].ID
	b.request("GET", path, "", 401)
	b.post("/api/join", v.Code, 200)
	b.state()
	data, h := b.request("GET", path, "", 200)
	disp, params, err := mime.ParseMediaType(h.Get("Content-Disposition"))
	if err != nil || disp != "attachment" || params["filename"] != name || !bytes.Equal(data, []byte(text)) {
		t.Fatal("bytes or name changed")
	}
	b.post("/api/file?name=empty.bin", "", 200)
	v = a.state()
	a.request("GET", "/file/"+v.Items[1].ID, "", 200)
	b.post("/api/file?name=..%5Cbad.exe", "x", 400)
	b.post("/api/file?name=%0Dbad", "x", 400)
	a.post("/api/message", " \n ", 400)
	a.post("/api/message", strings.Repeat("x", 65537), 413)
	a.post("/api/reset", "", 200)
	a.request("GET", path, "", 404)
}

func TestTruncatedUpload(t *testing.T) {
	s, a, _ := setup(t)
	v := a.state()
	req := httptest.NewRequest("POST", a.base+"/api/file?name=a.txt", strings.NewReader("cut"))
	req.RemoteAddr = "127.0.0.1:1234"
	req.ContentLength = 9
	for _, c := range a.c.Jar.Cookies(req.URL) {
		req.AddCookie(c)
	}
	req.Header.Set("X-LanPair", "1")
	req.Header.Set("X-Session", v.Epoch)
	w := httptest.NewRecorder()
	s.serve(w, req)
	if w.Code < 400 || len(a.state().Items) != 0 {
		t.Fatal("partial file published")
	}
	req.ContentLength = 8<<30 + 1
	w = httptest.NewRecorder()
	s.serve(w, req)
	if w.Code != 413 {
		t.Fatalf("oversize got %d", w.Code)
	}
}

func TestResetCancelsStalledUpload(t *testing.T) {
	s, a, b := setup(t)
	b.post("/api/join", a.state().Code, 200)
	r, w := io.Pipe()
	defer w.Close()
	req, _ := http.NewRequest("POST", b.base+"/api/file?name=slow", r)
	req.ContentLength = 8 << 30
	req.Header.Set("X-LanPair", "1")
	req.Header.Set("X-Session", b.state().Epoch)
	go func() {
		if resp, err := b.c.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	if _, err := w.Write([]byte("incomplete")); err != nil {
		t.Fatal(err)
	}
	waitForReservation := func(n int64) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			s.mu.Lock()
			size := s.reserved
			s.mu.Unlock()
			if size == n {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("reserved %d bytes, want %d", size, n)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitForReservation(8 << 30)
	a.post("/api/reset", "", 200)
	waitForReservation(0)
	a.state()
	a.post("/api/file?name=new", "data", 200)
	if got := a.state().Items; len(got) != 1 || got[0].Name != "new" {
		t.Fatal("previous session interferes with new transfer")
	}
}

func TestGuestLeavePreservesHostItemsAndRotatesCode(t *testing.T) {
	s, a, b := setup(t)
	host := a.state()
	oldCode := host.Code
	b.post("/api/join", oldCode, 200)
	b.state()
	b.post("/api/file?name=pkg.exe", "binary-data", 200)
	a.post("/api/leave", "", 403)

	_, h := b.request("POST", "/api/leave", "", 200)
	if !strings.Contains(h.Get("Set-Cookie"), "Max-Age=0") && !strings.Contains(h.Get("Set-Cookie"), "Max-Age=-1") {
		t.Fatalf("expected leave to expire cookie, got %q", h.Get("Set-Cookie"))
	}
	b.request("GET", "/api/state", "", 401)

	after := a.state()
	if after.Peer != "" || after.Code == "" || after.Code == oldCode || !s.available() {
		t.Fatalf("host should return to waiting with rotated code, got %#v", after)
	}
	if len(after.Items) != 1 || after.Items[0].Name != "pkg.exe" {
		t.Fatalf("host should keep received files after guest leaves, got %#v", after.Items)
	}
	b.post("/api/join", oldCode, 403)
	b.post("/api/join", after.Code, 200)
	if v := b.state(); v.Role != "guest" || !v.Online {
		t.Fatalf("guest should be able to pair again with rotated code, got %#v", v)
	}
}

func TestUpdateEndpointsHostOnly(t *testing.T) {
	s, a, b := setup(t)
	s.updater = newUpdater("1.3.0", nil)
	host := a.state()
	if host.Update == nil || host.Update.Current != "1.3.0" {
		t.Fatalf("host state missing update info: %#v", host.Update)
	}
	b.post("/api/join", host.Code, 200)
	guest := b.state()
	if guest.Update != nil {
		t.Fatalf("guest state must not expose update info: %#v", guest.Update)
	}
	b.post("/api/update/check", "", 403)
	b.post("/api/update/apply", "", 403)
	a.post("/api/update/apply", "", 409)
}
