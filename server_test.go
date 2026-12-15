package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func fixture(t *testing.T) (*share, string) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return newShare(root, "[::1]:"+port, true), dir
}

func request(s *share, p string, c *http.Cookie, rg string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "https://"+s.host+p, nil)
	if c != nil {
		r.AddCookie(c)
	}
	if rg != "" {
		r.Header.Set("Range", rg)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func auth(s *share, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://"+s.host+"/session", strings.NewReader(token))
	r.Header.Set("Origin", "https://"+s.host)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func login(t *testing.T, s *share) *http.Cookie {
	t.Helper()
	w := auth(s, s.token)
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
	cookie := w.Result().Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("weak cookie")
	}
	return cookie
}

func TestSharePath(t *testing.T) {
	for _, p := range []string{"", `""`, `"  "`, "  "} {
		if _, err := sharePath(p); err == nil {
			t.Errorf("accepted blank path %q", p)
		}
	}
	dir := t.TempDir()
	p, err := sharePath(`"` + dir + `"`)
	if err != nil {
		t.Fatal(err)
	}
	// Windows may expand an 8.3 name in TEMP when resolving the path.
	want, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(want, got) {
		t.Errorf("resolved %q to a different directory %q", dir, p)
	}
}

type listingWriter struct {
	*httptest.ResponseRecorder
	s       *share
	checked bool
}

func (w *listingWriter) Write(data []byte) (int, error) {
	w.checked = len(w.s.scans) == 0
	return w.ResponseRecorder.Write(data)
}

func TestDirectoryScan(t *testing.T) {
	s, _ := fixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := list(ctx, s.root, "."); err != context.Canceled {
		t.Fatal("cancellation ignored")
	}
	w := &listingWriter{ResponseRecorder: httptest.NewRecorder(), s: s}
	r := httptest.NewRequest("GET", "https://"+s.host+"/list?dir=.", nil)
	r.AddCookie(login(t, s))
	s.ServeHTTP(w, r)
	if w.Code != 200 || !w.checked || server(s, tls.Certificate{}).WriteTimeout <= 0 {
		t.Fatal("directory response held a scan slot or lacked a deadline")
	}
}

func TestSession(t *testing.T) {
	s, _ := fixture(t)
	if auth(s, "wrong").Code != 401 {
		t.Fatal("bad token")
	}
	for _, p := range []string{"/list?dir=.", "/file/x", "/view"} {
		if request(s, p, nil, "").Code != 401 {
			t.Fatal(p)
		}
	}
	c := login(t, s)
	for _, id := range []string{"tab1", "tab2"} {
		if request(s, "/view?dir=.&tab="+id, c, "").Code != 204 {
			t.Fatal("heartbeat")
		}
	}
	if len(s.clients[c.Value].tabs) != 2 {
		t.Fatal("tab count")
	}
	old := s.token
	s.rotate()
	if request(s, "/list?dir=.", c, "").Code != 401 || auth(s, old).Code != 401 {
		t.Fatal("old link still valid")
	}
}

func TestPaths(t *testing.T) {
	s, dir := fixture(t)
	for _, p := range []string{"../outside", "C:/Windows", "CON", "a/../b", "a:b", "folder\\file", "/absolute", ".secret", "a/./b", "a//b", "a. ", "folder/.env", "NUL.txt"} {
		if validName(p) {
			t.Errorf("allowed %q", p)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".secret"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	hidden := filepath.Join(dir, "hidden")
	if err := os.WriteFile(hidden, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ptr, _ := windows.UTF16PtrFromString(hidden)
	if err := windows.SetFileAttributes(ptr, windows.FILE_ATTRIBUTE_HIDDEN); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	t.Setenv("SIC_TEST_OUTSIDE", outside)
	t.Setenv("SIC_TEST_LINK", filepath.Join(dir, "outside"))
	if _, err := powershell(`New-Item -ItemType Junction -Path $env:SIC_TEST_LINK -Target $env:SIC_TEST_OUTSIDE | Out-Null`, ""); err != nil {
		t.Fatal(err)
	}
	rows, err := list(t.Context(), s.root, ".")
	if err != nil || len(rows) != 1 || !rows[0].Dir {
		t.Fatalf("%v %v", rows, err)
	}
	for _, p := range []string{"hidden", ".secret", "outside", "folder/../hidden"} {
		if f, err := openInside(s.root, p); err == nil {
			f.Close()
			t.Fatal(p)
		}
	}
}

func TestReadSharing(t *testing.T) {
	s, dir := fixture(t)
	file := filepath.Join(dir, "download")
	if err := os.WriteFile(file, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := openInside(s.root, "download")
	if err != nil {
		t.Fatal(err)
	}
	g, err := protect(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	other, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	other.Close()
	second, err := protect(g)
	if err != nil {
		t.Fatal(err)
	}
	second.Close()
	if os.Rename(file, file+".new") == nil || os.Remove(file) == nil || os.WriteFile(file, nil, 0600) == nil {
		t.Fatal("file modified during transfer")
	}
	g.Close()
	if err := os.Rename(file, file+".new"); err != nil {
		t.Fatal(err)
	}
}

func TestRangeAndChange(t *testing.T) {
	s, dir := fixture(t)
	file := filepath.Join(dir, "demo.bin")
	if err := os.WriteFile(file, []byte("abcdefghij"), 0600); err != nil {
		t.Fatal(err)
	}
	c := login(t, s)
	var rows []entry
	if err := json.Unmarshal(request(s, "/list?dir=.", c, "").Body.Bytes(), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	p := "/file/demo.bin?v=" + rows[0].Version
	w := request(s, p, c, "bytes=3-5")
	if w.Code != 206 || w.Body.String() != "def" || w.Header().Get("Content-Range") != "bytes 3-5/10" || w.Header().Get("ETag") == "" {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body)
	}
	if request(s, p, c, "bytes=10-").Code != 416 {
		t.Fatal("invalid range")
	}
	if err := os.WriteFile(file, []byte("different content"), 0600); err != nil {
		t.Fatal(err)
	}
	if request(s, p, c, "bytes=3-").Code != 412 {
		t.Fatal("stale version")
	}
}

func TestLargeRange(t *testing.T) {
	s, dir := fixture(t)
	file, err := os.Create(filepath.Join(dir, "large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var n uint32
	if err := windows.DeviceIoControl(windows.Handle(file.Fd()), 0x900c4, nil, 0, nil, 0, &n, nil); err != nil {
		t.Skipf("no sparse files: %v", err)
	}
	const pos int64 = 72 << 30
	marker := []byte("large file tail")
	if _, err := file.WriteAt(marker, pos); err != nil {
		t.Fatal(err)
	}
	file.Close()
	rows, err := list(t.Context(), s.root, ".")
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	c := login(t, s)
	p := "/file/large.bin?v=" + rows[0].Version
	// Bound the recorder even if a regression makes the server send the whole file.
	r := httptest.NewRequest("GET", "https://"+s.host+p, nil)
	r.Header.Set("Range", fmt.Sprintf("bytes=%d-", pos))
	r.Header.Set("If-Range", fmt.Sprintf("%q", rows[0].Version))
	r.AddCookie(c)
	w := &limitedWriter{httptest.NewRecorder()}
	s.ServeHTTP(w, r)
	if w.Code != 206 || !bytes.Equal(w.Body.Bytes(), marker) {
		t.Fatalf("status %d, bytes %d", w.Code, w.Body.Len())
	}
}

type limitedWriter struct{ *httptest.ResponseRecorder }

func TestParallelTLS(t *testing.T) {
	s, dir := fixture(t)
	data := bytes.Repeat([]byte("streamed content"), 1<<20)
	if err := os.WriteFile(filepath.Join(dir, "multi.bin"), data, 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := list(t.Context(), s.root, ".")
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	listener, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	s.host = listener.Addr().String()
	pair, _, err := certificate(netip.IPv6Loopback())
	if err != nil {
		t.Fatal(err)
	}
	srv := server(s, pair)
	go srv.ServeTLS(listener, "", "")
	defer srv.Close()
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	cookie := login(t, s)
	url := "https://" + s.host + "/file/multi.bin?v=" + rows[0].Version
	var bodies []io.ReadCloser
	for _, http2 := range []bool{false, true} {
		protocols := new(http.Protocols)
		protocols.SetHTTP1(true)
		protocols.SetHTTP2(http2)
		client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, Protocols: protocols}, Timeout: 15 * time.Second}
		defer client.CloseIdleConnections()
		r, _ := http.NewRequest("GET", url, nil)
		r.AddCookie(cookie)
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != 200 || (res.ProtoMajor == 2) != http2 {
			t.Fatalf("%s %s", res.Proto, res.Status)
		}
		bodies = append(bodies, res.Body)
	}
	// Both responses are open and neither has been drained.
	for _, body := range bodies {
		b, err := io.ReadAll(body)
		if err != nil || !bytes.Equal(b, data) {
			t.Fatalf("read %d bytes: %v", len(b), err)
		}
	}
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.Body.Len()+len(p) > 1024 {
		return 0, io.ErrShortWrite
	}
	return w.ResponseRecorder.Write(p)
}
