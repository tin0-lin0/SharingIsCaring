package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed web/*
var assets embed.FS

const cookieName = "__Host-sic"

func secret() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

type page struct {
	folder     string
	at         time.Time
	background bool
}
type client struct {
	id   int
	ip   string
	host string
	tabs map[string]page
}
type transfer struct {
	clientID        int
	file, ip, proto string
	sent            atomic.Int64
	size, offset    int64
	started         time.Time
	stop            chan struct{}
}

type share struct {
	root      *os.Root
	host      string
	lockFiles bool
	mu        sync.Mutex
	token     string
	clients   map[string]*client
	next      int
	active    map[*transfer]bool
	paused    bool
	total     atomic.Int64
	activity  *activityLog
	downloads sync.WaitGroup
	requests  chan struct{}
	scans     chan struct{}
}

func newShare(root *os.Root, host string, lock bool) *share {
	return &share{root: root, host: host, lockFiles: lock, token: secret(), clients: make(map[string]*client), active: make(map[*transfer]bool), requests: make(chan struct{}, 64), scans: make(chan struct{}, 3)}
}

func (s *share) link() string {
	return s.linkFor(s.host)
}

func (s *share) linkFor(host string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return "https://" + host + "/#" + s.token
}

func (s *share) rotate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = secret()
	clear(s.clients)
	for t := range s.active {
		select {
		case <-t.stop:
		default:
			close(t.stop)
		}
	}
}

func (s *share) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.Header.Get("Origin") != "https://"+r.Host {
		http.Error(w, "Forbidden", 403)
		return
	}
	input, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64))
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || subtle.ConstantTimeCompare(input, []byte(s.token)) != 1 {
		http.Error(w, "Invalid link", 401)
		return
	}
	var key string
	if c, err := r.Cookie(cookieName); err == nil && s.clients[c.Value] != nil && s.clients[c.Value].host == r.Host {
		key = c.Value
	}
	if key == "" {
		if len(s.clients) >= 256 {
			http.Error(w, "Session limit", 503)
			return
		}
		key = secret()
		s.next++
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		s.clients[key] = &client{id: s.next, ip: ip, host: r.Host, tabs: make(map[string]page)}
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: key, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(204)
}

func (s *share) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.serveHost(s.host, w, r)
}

func (s *share) serveHost(host string, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; object-src 'none'")
	if r.Host != host {
		http.Error(w, "Unknown host", 421)
		return
	}
	select {
	case s.requests <- struct{}{}:
		defer func() { <-s.requests }()
	default:
		http.Error(w, "Busy", 503)
		return
	}
	p := r.URL.Path
	if p == "/session" {
		s.login(w, r)
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		http.Error(w, "Read only", 405)
		return
	}
	switch p {
	case "/favicon.ico":
		w.WriteHeader(http.StatusNoContent)
		return
	case "/", "/app.js", "/style.css", "/icon.svg":
		if p == "/" {
			p = "/index.html"
		}
		data, _ := assets.ReadFile("web" + p)
		w.Header().Set("Content-Type", map[string]string{"/icon.svg": "image/svg+xml", "/index.html": "text/html; charset=utf-8", "/app.js": "text/javascript; charset=utf-8", "/style.css": "text/css; charset=utf-8"}[p])
		w.Write(data)
		return
	}
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		http.Error(w, "Sign in", 401)
		return
	}
	s.mu.Lock()
	c := s.clients[cookie.Value]
	s.mu.Unlock()
	if c == nil || c.host != host {
		http.Error(w, "Session expired", 401)
		return
	}
	q := r.URL.Query()
	name := q.Get("dir")
	switch {
	case p == "/list":
		select {
		case s.scans <- struct{}{}:
		default:
			http.Error(w, "Busy", 503)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		rows, err := list(ctx, s.root, name)
		cancel()
		<-s.scans
		if err != nil {
			if err == context.DeadlineExceeded {
				http.Error(w, "Folder scan timed out", 503)
				return
			}
			http.NotFound(w, r)
			return
		}
		s.mu.Lock()
		valid := s.clients[cookie.Value] == c
		s.mu.Unlock()
		if !valid {
			http.Error(w, "Session expired", 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(rows)
	case p == "/view":
		tab := q.Get("tab")
		if len(tab) == 0 || len(tab) > 64 || len(name) > 4096 || !validName(name) {
			http.Error(w, "Invalid tab", 400)
			return
		}
		s.mu.Lock()
		if _, ok := c.tabs[tab]; ok || len(c.tabs) < 32 {
			c.tabs[tab] = page{name, time.Now(), q.Get("bg") == "1"}
		}
		s.mu.Unlock()
		w.WriteHeader(204)
	case strings.HasPrefix(p, "/file/"):
		s.download(w, r, cookie.Value, c, strings.TrimPrefix(p, "/file/"))
	default:
		http.NotFound(w, r)
	}
}

func (s *share) download(w http.ResponseWriter, r *http.Request, key string, c *client, name string) {
	if name == "." {
		http.NotFound(w, r)
		return
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	t := &transfer{clientID: c.id, file: name, ip: ip, proto: r.Proto, started: time.Now(), stop: make(chan struct{})}
	s.mu.Lock()
	if s.clients[key] != c || s.paused || len(s.active) >= 16 {
		s.mu.Unlock()
		http.Error(w, "Downloads paused or busy", 503)
		return
	}
	s.active[t] = true
	s.downloads.Add(1)
	defer s.downloads.Done()
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.active, t); s.mu.Unlock() }()
	f, err := openInside(s.root, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	if s.lockFiles {
		protected, err := protect(f)
		if err != nil {
			http.Error(w, "File busy. Try again later.", 409)
			return
		}
		defer protected.Close()
		f = protected
	}
	v, err := version(f)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if v != r.URL.Query().Get("v") {
		http.Error(w, "File changed. Refresh the folder and start again.", 412)
		return
	}
	info, err = f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// Support single ranges, including separate parallel requests. Avoid the
	// cost of synthesizing multipart responses for large range sets.
	if strings.Contains(r.Header.Get("Range"), ",") {
		http.Error(w, "Use one range per request", 400)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(name)}))
	w.Header().Set("ETag", fmt.Sprintf("%q", v))
	ctrl := http.NewResponseController(w)
	defer ctrl.SetWriteDeadline(time.Time{})
	ctrl.SetWriteDeadline(time.Now().Add(45 * time.Second))
	mw := &meter{ResponseWriter: w, t: t, s: s, ctrl: ctrl, refresh: time.Now().Add(5 * time.Second)}
	if r.Method == http.MethodGet && s.activity != nil {
		defer func() {
			if mw.started {
				s.activity.record(t, v, mw.complete)
			}
		}()
	}
	http.ServeContent(mw, r, path.Base(name), info.ModTime(), f)
	if mw.started && r.Method == http.MethodGet && s.activity != nil && !mw.failed && t.sent.Load() == mw.expected && r.Context().Err() == nil {
		select {
		case <-t.stop:
			return
		default:
		}
		mw.complete = ctrl.Flush() == nil
	}
}

type meter struct {
	http.ResponseWriter
	t                         *transfer
	s                         *share
	ctrl                      *http.ResponseController
	refresh                   time.Time
	started, failed, complete bool
	expected                  int64
}

func (m *meter) WriteHeader(code int) {
	if code == 200 || code == 206 {
		var start, end, size int64
		if code == 206 {
			fmt.Sscanf(m.Header().Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &size)
		} else {
			fmt.Sscan(m.Header().Get("Content-Length"), &size)
		}
		m.started = true
		m.expected = size
		if code == 206 {
			m.expected = end - start + 1
		}
		m.s.mu.Lock()
		m.t.offset = start
		m.t.size = size
		m.s.mu.Unlock()
	}
	m.ResponseWriter.WriteHeader(code)
}
func (m *meter) Write(b []byte) (int, error) {
	select {
	case <-m.t.stop:
		panic(http.ErrAbortHandler)
	default:
	}
	if time.Now().After(m.refresh) {
		m.ctrl.SetWriteDeadline(time.Now().Add(45 * time.Second))
		m.refresh = time.Now().Add(5 * time.Second)
	}
	n, err := m.ResponseWriter.Write(b)
	if err != nil || n != len(b) {
		m.failed = true
	}
	m.t.sent.Add(int64(n))
	m.s.total.Add(int64(n))
	return n, err
}
