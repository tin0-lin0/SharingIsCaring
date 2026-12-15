package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sharingiscaring/internal/router"
)

func sampleNetwork() network {
	return network{ID: "example", Name: "wifi", V6: []router.Route{{Local: netip.MustParseAddr("2001:4860::5"), Gateway: netip.MustParseAddr("fe80::1%6"), Index: 6}},
		V4: []router.Route{{Local: netip.MustParseAddr("192.168.1.2"), Gateway: netip.MustParseAddr("192.168.1.1"), Index: 6}}}
}

func TestNetworkPreference(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	n := sampleNetwork()
	input := func(s string) *bufio.Reader { return bufio.NewReader(strings.NewReader(s)) }
	mode, err := chooseMode(input("a\ny\n"), n, false)
	if err != nil || mode != "auto" {
		t.Fatal(mode, err)
	}
	if mode, err = chooseMode(input(""), n, false); err != nil || mode != "auto" {
		t.Fatal("mode not remembered")
	}
	other := n
	other.ID = "another"
	if _, err := chooseMode(input(""), other, false); err == nil {
		t.Fatal("reused approval")
	}
	if matchesNetwork(n, n.V4[0], []network{other}) {
		t.Fatal("accepted changed profile")
	}
	if mode, err = chooseMode(input("m\nn\n"), n, true); err != nil || mode != "manual" {
		t.Fatal(mode, err)
	}
	if _, err := os.Stat(n.modePath()); !os.IsNotExist(err) {
		t.Fatal("saved approval still exists")
	}
	n.ID = ""
	if mode, err = chooseMode(input("a\nm\n"), n, false); err != nil || mode != "manual" {
		t.Fatal("automatic mode allowed with no identity")
	}
	if n.modePath() != "" {
		t.Fatal("remembered approval without ID")
	}
	if _, err := chooseMode(input("\n"), n, false); err == nil {
		t.Fatal("blank consent")
	}
}

func TestPublicAndManual(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "0.0.0.0", "169.254.1.1", "192.168.3.2", "172.16.8.4", "10.1.1.1", "100.64.0.1", "100.127.255.255", "::ffff:100.73.3.1", "fc00::1", "fe80::1%3", "::1", "2001:db8::1", "224.0.0.1", "255.255.255.255"} {
		if router.Public(netip.MustParseAddr(ip)) {
			t.Errorf("public %s", ip)
		}
		if _, err := manualIPv4(ip); err == nil {
			t.Errorf("WAN accepted %s", ip)
		}
	}
	n := sampleNetwork()
	r, p, err := manualRoute(t.Context(), bufio.NewReader(strings.NewReader("2\n8.8.8.8\n")), n)
	if err != nil || p.String() != "8.8.8.8:38471" || r != n.V4[0] {
		t.Fatal(p, r, err)
	}
	r, p, err = manualRoute(t.Context(), bufio.NewReader(strings.NewReader("\n")), n)
	if err != nil || p.Addr() != n.V6[0].Local || r != n.V6[0] {
		t.Fatal(p, r, err)
	}
}

func localListener(t *testing.T, ipv4 bool) net.Listener {
	t.Helper()
	addr := "[::1]:0"
	if ipv4 {
		addr = "127.0.0.1:0"
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func TestFallback(t *testing.T) {
	expected := []string{"IPv6 / PCP", "IPv6 / UPnP", "IPv4 / PCP", "IPv4 / NAT-PMP", "IPv4 / UPnP"}
	for success := 0; success <= len(expected); success++ {
		var calls []string
		var reports []attempt
		removed := 0
		c := connector{
			methods:  append([]mapper(nil), protocols...),
			listen:   func(ip netip.Addr) (net.Listener, error) { return localListener(t, ip.Is4()), nil },
			report:   func(a attempt) { reports = append(reports, a) },
			approved: func(router.Route) bool { return true },
		}
		for i, method := range c.methods {
			c.methods[i].open = func(ctx context.Context, r router.Route) (*router.Lease, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("unbounded request")
				}
				calls = append(calls, family(r.Local)+" / "+method.name)
				if len(calls) != success+1 {
					return nil, router.ErrUpstreamNAT
				}
				addr := r.Local
				if addr.Is4() {
					addr = netip.MustParseAddr("1.1.1.1")
				}
				return &router.Lease{External: netip.AddrPortFrom(addr, 44444), Lifetime: router.Lifetime, Remove: func(context.Context) error { removed++; return nil }}, nil
			}
		}
		b, err := c.automatic(t.Context(), preferred(sampleNetwork())...)
		if !reflect.DeepEqual(calls, expected[:min(success+1, len(expected))]) {
			t.Fatal(calls)
		}
		if len(reports) != 2*len(calls) {
			t.Fatalf("missing router check results: %v", reports)
		}
		for i, call := range calls {
			start, end := reports[2*i], reports[2*i+1]
			if !start.pending || end.pending || start.family+" / "+start.method != call || end.family != start.family || end.method != start.method || (end.err == nil) != (i == success) {
				t.Fatalf("bad status for %s: %v %v", call, start, end)
			}
		}
		if success == len(expected) {
			if !errors.Is(err, router.ErrUpstreamNAT) || b != nil {
				t.Fatal(err)
			}
			continue
		}
		if err != nil || !strings.HasSuffix(b.host(), ":44444") {
			t.Fatal(err)
		}
		b.close()
		if removed != 1 {
			t.Fatal("lease removal count", removed)
		}
	}
}

func TestLeaseLifecycle(t *testing.T) {
	for _, scenario := range []string{"renew", "changed", "offline", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			var renewals, removals int
			lease := &router.Lease{Lifetime: time.Second, Renew: func(context.Context) (time.Duration, error) {
				renewals++
				if scenario == "changed" {
					return 0, router.ErrEndpointChanged
				}
				cancel()
				return time.Minute, nil
			}, Remove: func(ctx context.Context) error {
				if ctx.Err() != nil {
					t.Fatal("cleanup using cancelled context")
				}
				removals++
				return nil
			}}
			b := &binding{lease: lease, current: func(router.Route) bool { return scenario != "offline" }, listener: localListener(t, true)}
			e := &endpoint{binding: b, expires: time.Now().Add(400 * time.Millisecond)}
			if scenario == "cancel" {
				cancel()
			}
			err := e.maintain(ctx)
			b.close()
			if scenario == "offline" {
				if err == nil || renewals != 0 || removals != 0 {
					t.Fatal("contacted new network")
				}
				return
			}
			if scenario == "changed" && !errors.Is(err, router.ErrEndpointChanged) {
				t.Fatal(err)
			}
			if renewals != 1 && scenario != "cancel" || removals != 1 {
				t.Fatal(renewals, removals)
			}
		})
	}
}

// Route synthetic public hostnames to private loopback listeners. Verify
// certificate identity, origin and cookies even when the router rewrites ports.
func TestDualEndpoints(t *testing.T) {
	s, _ := fixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	m := &session{share: s, ctx: ctx, cancel: cancel, events: make(chan endpointEvent)}
	defer m.close()
	var clients []*http.Client
	var endpoints []*endpoint
	for i, ip := range []string{"2001:4860::5", "1.1.1.1"} {
		l := localListener(t, i == 1)
		b := &binding{listener: l, external: netip.AddrPortFrom(netip.MustParseAddr(ip), 45678)}
		if i == 0 {
			s.host = b.host()
		}
		e, err := m.start(b)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			m.primary = e
		} else {
			m.other = e
		}
		endpoints = append(endpoints, e)
		pool := x509.NewCertPool()
		cert, err := x509.ParseCertificate(e.server.TLSConfig.Certificates[0].Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		pool.AddCert(cert)
		tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", l.Addr().String())
		}, TLSClientConfig: &tls.Config{RootCAs: pool}, ForceAttemptHTTP2: true}
		t.Cleanup(tr.CloseIdleConnections)
		clients = append(clients, &http.Client{Transport: tr, Timeout: 4 * time.Second})
	}
	var cookies []*http.Cookie
	for i, e := range endpoints {
		url := "https://" + e.host()
		r, _ := http.NewRequest("POST", url+"/session", bytes.NewBufferString(s.token))
		r.Header.Set("Origin", url)
		res, err := clients[i].Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 204 {
			t.Fatal(res.Status)
		}
		cookies = append(cookies, res.Cookies()[0])
	}
	check := func(i, j, want int) {
		r, _ := http.NewRequest("GET", "https://"+endpoints[i].host()+"/list?dir=.", nil)
		r.AddCookie(cookies[j])
		res, err := clients[i].Do(r)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatal(res.Status)
		}
	}
	check(0, 0, 200)
	check(1, 1, 200)
	check(1, 0, 401)
	s.rotate()
	check(0, 0, 401)
	check(1, 1, 401)
}

func TestPendingCleanup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s, _ := fixture(t)
	m := &session{ctx: ctx, cancel: cancel, share: s, events: make(chan endpointEvent)}
	var called atomic.Bool
	b := &binding{listener: localListener(t, true), lease: &router.Lease{Remove: func(context.Context) error { called.Store(true); return nil }}, current: func(router.Route) bool { return true }}
	m.tasks.Go(func() { m.send(endpointEvent{added: b}) })
	m.close()
	if !called.Load() {
		t.Fatal("pending lease leaked on shutdown")
	}
}

func TestUnconfirmedCleanup(t *testing.T) {
	for _, networkChanged := range []bool{false, true} {
		changed, removed := false, false
		c := connector{report: func(attempt) {}, listen: func(netip.Addr) (net.Listener, error) { return localListener(t, true), nil },
			approved: func(router.Route) bool { return !changed },
			methods: []mapper{{"UPnP", func(context.Context, router.Route) (*router.Lease, error) {
				changed = networkChanged
				return &router.Lease{Remove: func(ctx context.Context) error {
					if ctx.Err() != nil {
						t.Fatal("cleanup did not receive a fresh context")
					}
					removed = true
					return errors.New("timeout")
				}}, errors.New("unverified lease")
			}, time.Second}},
		}
		if _, err := c.automatic(t.Context(), sampleNetwork().V4[0]); !errors.Is(err, router.ErrCleanup) {
			t.Fatal(err)
		}
		if removed == networkChanged {
			t.Fatal("cleanup on wrong network")
		}
	}
}
