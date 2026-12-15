package main

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestPhonePanel(t *testing.T) {
	s, _ := fixture(t)
	for _, host := range []string{"192.0.2.42:38471", "[2001:db8:1234:1234:1234:1234:1234:1234]:38471"} {
		link := s.linkFor(host)
		rows, err := qrRows(link)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if !strings.HasPrefix(row, "████") || !strings.HasSuffix(row, "████") {
				t.Fatal("missing QR quiet zone")
			}
		}
		frame := phonePanel(rows, "IPv4", true, 79, 24)
		if !strings.Contains(frame, "mobile data") || !strings.Contains(frame, "Scan with your phone") || strings.Contains(frame, link) {
			t.Fatal("mobile help")
		}
		for _, line := range strings.Split(frame, "\033[K\r\n") {
			if utf8.RuneCountInString(line) > 80 {
				t.Fatal("QR overflow")
			}
		}
		if narrow := phonePanel(rows, "IPv4", false, 25, 12); !strings.Contains(narrow, "Resize") || strings.Contains(narrow, "█") {
			t.Fatal("cropped QR")
		}
		s.rotate()
		updated, err := qrRows(s.linkFor(host))
		if err != nil || slices.Equal(rows, updated) {
			t.Fatal("stale QR")
		}
	}
}

func TestGuidance(t *testing.T) {
	s, _ := fixture(t)
	s.activity = newActivityLog(preferences{})
	e := &endpoint{binding: &binding{route: sampleNetwork().V4[0], external: netip.MustParseAddrPort("192.0.2.42:38471"), protocol: "UPnP"}, fp: strings.Repeat("A", 64)}
	m := &session{share: s, primary: e}
	frame := m.frame("", 0, time.Second, 79, 24)
	for _, want := range []string{restartHint, certHint, checkHint, "[C] Copy link", "[M] Phone QR", "[L] Activity"} {
		if !strings.Contains(frame, want) {
			t.Fatal(want)
		}
	}
	e.route.Local = netip.IPv6Loopback()
	local := m.frame("", 0, time.Second, 80, 24)
	if strings.Contains(local, "Phone QR") || strings.Contains(local, sendHint) {
		t.Fatal("offered loopback to friends")
	}
}
