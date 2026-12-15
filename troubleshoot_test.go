package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sharingiscaring/internal/router"
)

func TestRouterPageRequests(t *testing.T) {
	for _, secure := range []bool{true, false} {
		for _, status := range []int{200, 302, 401, 403, 405} {
			var hits atomic.Int32
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.Method != "HEAD" || r.URL.RequestURI() != "/" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Host != "192.168.1.1" {
					t.Errorf("unexpected request %v", r)
				}
				if status == 302 {
					w.Header().Set("Location", "/login")
				}
				w.WriteHeader(status)
			})
			srv := httptest.NewUnstartedServer(h)
			if secure {
				srv.StartTLS()
			} else {
				srv.Start()
			}
			p := routerPage{sampleNetwork().V4[0], secure}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			ok := p.check(ctx, func(ctx context.Context) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
			})
			cancel()
			srv.Close()
			if !ok || hits.Load() != 1 {
				t.Fatalf("secure %v code %d hits %d", secure, status, hits.Load())
			}
		}
	}
}

func TestRouterPageTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	a, b := net.Pipe()
	defer b.Close()
	p := routerPage{sampleNetwork().V4[0], false}
	if p.check(ctx, func(context.Context) (net.Conn, error) { return a, nil }) {
		t.Fatal("reported a silent endpoint")
	}
}

func TestGatewaySelection(t *testing.T) {
	n := sampleNetwork()
	n.V4 = append(n.V4, n.V4[0])
	routes := gatewayRoutes(n)
	if len(routes) != 2 {
		t.Fatalf("unexpected gateways %v", routes)
	}
	current := func(router.Route) bool { return true }
	var count atomic.Int32
	pages, err := checkGateways(t.Context(), routes, current, func(p routerPage, ctx context.Context) bool {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("no deadline")
		}
		count.Add(1)
		return true
	})
	if err != nil || count.Load() != 4 || len(pages) != 2 || pages[0].address() != "https://192.168.1.1/" || pages[1].address() != "https://[fe80::1%256]/" {
		t.Fatal(pages, err)
	}
	pages, err = checkGateways(t.Context(), routes, current, func(p routerPage, _ context.Context) bool { return !p.https })
	if err != nil || pages[0].address() != "http://192.168.1.1/" {
		t.Fatal(pages, err)
	}
	stale := func(router.Route) bool { return false }
	if _, err = checkGateways(t.Context(), routes, stale, func(routerPage, context.Context) bool {
		t.Error("contacted stale gateway")
		return false
	}); !errors.Is(err, errChangedNetwork) {
		t.Fatal(err)
	}
	n.V6[0].Gateway = netip.MustParseAddr("fe80::1")
	for i := range n.V4 {
		n.V4[i].Gateway = netip.Addr{}
	}
	if len(gatewayRoutes(n)) > 0 {
		t.Fatal("accepted missing or unscoped gateway")
	}
}

func TestRouterHelp(t *testing.T) {
	var out bytes.Buffer
	n := sampleNetwork()
	routes := gatewayRoutes(n)
	pages := []routerPage{{n.V4[0], true}}
	failure := errors.Join(router.ErrUpstreamNAT, errors.New("PCP unavailable"))
	showRouterHelp(&out, routes, pages, failure)
	for _, text := range []string{"https://192.168.1.1/", "UPnP", "admin password", "carrier-grade NAT"} {
		if !strings.Contains(out.String(), text) {
			t.Fatal(out.String())
		}
	}
	reader := func(s string) *bufio.Reader { return bufio.NewReader(strings.NewReader(s)) }
	copied := ""
	action, err := helpMenu(reader("C\nD\nR\n"), &out, pages, failure, func(p routerPage) error { copied = p.address(); return nil })
	if err != nil || action != "retry" || copied != "https://192.168.1.1/" || !strings.Contains(out.String(), "PCP unavailable") {
		t.Fatal(action, err, out.String())
	}
	out.Reset()
	showRouterHelp(&out, routes, nil, failure)
	action, err = helpMenu(reader("m\n"), &out, nil, failure, nil)
	if action != "manual" || err != nil || strings.Contains(out.String(), "Copy address") || !strings.Contains(out.String(), "192.168.1.1") {
		t.Fatal(action, err, out.String())
	}
	out.Reset()
	showRouterHelp(&out, nil, nil, nil)
	action, err = helpMenu(reader("\n"), &out, nil, nil, nil)
	if action != "manual" || err != nil || !strings.Contains(out.String(), "No default gateway") {
		t.Fatal(action, err, out.String())
	}
	if _, err := helpMenu(reader("q\n"), &out, nil, failure, nil); err == nil {
		t.Fatal("quit ignored")
	}
}
