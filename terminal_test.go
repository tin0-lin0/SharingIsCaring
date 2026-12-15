package main

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"sharingiscaring/internal/router"
)

func TestTerminalResults(t *testing.T) {
	color := terminal{interactive: true, color: true}
	mono := terminal{interactive: true}
	plain := terminal{}
	a := attempt{family: "IPv4", method: "PCP", pending: true}
	if plain.result(a) != "" || !strings.Contains(color.result(a), "Checking") {
		t.Fatal("pending output")
	}
	a.pending = false
	for _, tc := range []struct {
		err   error
		label string
	}{
		{nil, "Ready"}, {context.DeadlineExceeded, "Timed out"}, {context.Canceled, "Cancelled"}, {router.ErrUpstreamNAT, "Upstream NAT"}, {errors.New("sensitive details"), "Unavailable"},
	} {
		a.err = tc.err
		icon, style, tag := "✗", rose, "[X]"
		if a.err == nil {
			icon, style, tag = "✓", mint, "[OK]"
		}
		got := color.result(a)
		for _, want := range []string{"\r\033[2K", style, icon, "IPv4", "PCP", tc.label} {
			if !strings.Contains(got, want) {
				t.Errorf("missing %q in %q", want, got)
			}
		}
		if strings.Contains(got, "sensitive") {
			t.Fatal("diagnostics should only appear in details")
		}
		if v := mono.result(a); !strings.Contains(v, icon) || strings.Contains(strings.TrimPrefix(v, mono.clear()), "\033") {
			t.Errorf("monochrome result %q", v)
		}
		if v := plain.result(a); !strings.Contains(v, tag) || strings.ContainsAny(v, "\r\033") || !strings.HasSuffix(v, "\n") {
			t.Errorf("redirected result %q", v)
		}
	}
	if got := plain.brand() + plain.prompt(plain.key("Q", "Quit")); strings.Contains(got, "\033") || !strings.Contains(got, "[Q] Quit") {
		t.Fatal(got)
	}
	if width := utf8.RuneCountInString(mono.heading("Router checks", 60)); width != 60 {
		t.Fatal(width)
	}
}

func TestDashboardLayout(t *testing.T) {
	old := ui
	defer func() { ui = old }()
	ui = terminal{interactive: true}
	s, _ := fixture(t)
	s.token = strings.Repeat("z", 43)
	e := &endpoint{binding: &binding{route: sampleNetwork().V6[0], external: netip.MustParseAddrPort("[2001:db8:1234:5678:90ab:cdef:1234:5678]:38471"), protocol: "Manual"}, fp: strings.Repeat("F", 64)}
	m := &session{share: s, primary: e}
	for _, width := range []int{60, 80, 120} {
		frame := m.frame("Private", 0, time.Second, width, 24)
		for _, want := range []string{"Listening", s.linkFor(e.host()), e.fp, "Waiting for friends", "[P] Pause", "[Q] Quit"} {
			if !strings.Contains(frame, want) {
				t.Errorf("missing %q at width %d", want, width)
			}
		}
	}
	s.paused = true
	x := &transfer{clientID: 1, ip: "192.0.2.12", proto: "HTTP/2.0", file: "part.iso", size: 100, offset: 40}
	x.sent.Store(10)
	s.active[x] = true
	s.clients["1"] = &client{id: 1, ip: x.ip, host: e.host(), tabs: map[string]page{
		"front": {folder: "Movies", at: time.Now()}, "back": {folder: "Music", at: time.Now(), background: true}, "old": {folder: "expired"},
	}}
	frame := m.frame("Paused", 1024, time.Minute, 80, 24)
	for _, want := range []string{"[P] Resume", "authenticated", "part.iso", "50.0%", "1.0 KiB/s", "viewing", "/Movies", "background", "/Music"} {
		if !strings.Contains(frame, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(frame, "expired") {
		t.Fatal("stale tab")
	}
}
