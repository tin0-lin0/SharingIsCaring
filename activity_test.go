package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreferencesPortable(t *testing.T) {
	dir := t.TempDir()
	fallback := t.TempDir()
	prefs, err := loadPreferences(dir, fallback)
	if err != nil || prefs.ini != filepath.Join(dir, iniName) || prefs.log != filepath.Join(dir, logName) || prefs.logIP || prefs.folder != "" {
		t.Fatal(prefs, err)
	}
	if err := os.WriteFile(prefs.ini, []byte("\ufeff[sharing]\r\ndefault_folder=D:\\Filme = Zürich\r\n[activity]\r\nactivity_log=false\r\nlog_ip=true\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	prefs, err = loadPreferences(dir, fallback)
	if err != nil || prefs.folder != "D:\\Filme = Zürich" || !prefs.logIP || prefs.log != "" {
		t.Fatal(prefs, err)
	}
	if _, err := readPreferences("activity_log=wrong"); err == nil {
		t.Fatal("ignored invalid setting")
	}
	if err := os.Mkdir(filepath.Join(fallback, logName), 0700); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	p, err := loadPreferences(fallback, dest)
	if err != nil || p.log != filepath.Join(dest, logName) {
		t.Fatal("log fallback", err)
	}
}

type brokenWriter struct{ *httptest.ResponseRecorder }

func (b brokenWriter) Write(p []byte) (int, error) { return len(p) / 2, io.ErrClosedPipe }

func TestActivityRequests(t *testing.T) {
	s, dir := fixture(t)
	p, err := loadPreferences(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	s.activity = newActivityLog(p)
	for _, name := range []string{iniName, "." + iniName + "-123", strings.ToUpper(logName), logName + ".1"} {
		if validName(name) || validName("nested/"+name) {
			t.Fatal("private file", name)
		}
		if f, err := openInside(s.root, name); err == nil {
			f.Close()
			t.Fatal("opened private file")
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.bin"), []byte("abcdefghij"), 0600); err != nil {
		t.Fatal(err)
	}
	entries, err := list(context.Background(), s.root, ".")
	if err != nil || len(entries) != 1 || entries[0].Name != "demo.bin" {
		t.Fatal(entries, err)
	}
	u := "/file/demo.bin?v=" + entries[0].Version
	c := login(t, s)
	do := func(method string, w http.ResponseWriter) {
		r := httptest.NewRequest(method, "https://"+s.host+u, nil)
		r.AddCookie(c)
		s.ServeHTTP(w, r)
	}
	do("HEAD", httptest.NewRecorder())
	request(s, u, nil, "")
	request(s, u, c, "bytes=30-")
	request(s, u+"wrong", c, "")
	if rows, _ := s.activity.snapshot(); len(rows) != 0 {
		t.Fatal("logged a non-transfer", rows)
	}
	request(s, u, c, "bytes=4-")
	request(s, u, c, "bytes=4-")
	request(s, u, c, "bytes=0-4")
	request(s, u, c, "")
	do("GET", brokenWriter{httptest.NewRecorder()})
	log := newActivityLog(p)
	rows, failed := log.snapshot()
	if failed || len(rows) != 5 {
		t.Fatal(rows)
	}
	for i, want := range []string{"Range", "Range", "Sent", "Sent", "Interrupted"} {
		if rows[i].Status != want || rows[i].IP != "" || rows[i].File != "demo.bin" {
			t.Fatal(i, rows[i])
		}
	}
	if rows[4].Bytes != 5 || rows[0].Offset != 4 {
		t.Fatal(rows)
	}
	data, err := os.ReadFile(p.log)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{s.token, c.Value, dir, entries[0].Version, "https://"} {
		if strings.Contains(string(data), secret) {
			t.Fatal("sensitive data in log")
		}
	}
	if !strings.Contains(log.historyPanel(90, 25), "Interrupted") {
		t.Fatal("missing history")
	}
}

func TestActivityRangeBoundaries(t *testing.T) {
	l := newActivityLog(preferences{})
	a := rangeKey{1, "a", "v1"}
	b := rangeKey{2, "a", "v1"}
	c := rangeKey{1, "a", "v2"}
	if l.covered(a, span{0, 4}, 10) || l.covered(b, span{4, 10}, 10) || l.covered(c, span{4, 10}, 10) || l.covered(a, span{5, 10}, 10) || !l.covered(a, span{3, 6}, 10) {
		t.Fatal("range merge")
	}
	if !l.covered(a, span{}, 0) {
		t.Fatal("empty file")
	}
}

func TestActivityRotation(t *testing.T) {
	p := preferences{log: filepath.Join(t.TempDir(), logName), logIP: true}
	if err := os.WriteFile(p.log, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(p.log, logLimit); err != nil {
		t.Fatal(err)
	}
	l := newActivityLog(p)
	x := &transfer{file: "sample.txt", ip: "192.0.2.100"}
	l.record(x, "v", true)
	if _, err := os.Stat(p.log + ".1"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p.log)
	var a activity
	if err != nil || json.Unmarshal(data, &a) != nil || a.IP != x.ip || a.Status != "Sent" {
		t.Fatal(a, err)
	}
	l.prefs.log = t.TempDir()
	l.record(x, "v", true)
	if _, failed := l.snapshot(); !failed {
		t.Fatal("missing disk error")
	}
}
