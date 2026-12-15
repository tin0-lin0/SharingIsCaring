package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"sharingiscaring/internal/router"
)

type routerPage struct {
	route router.Route
	https bool
}

func (p routerPage) address() string {
	host := p.route.Gateway.String()
	if p.route.Gateway.Is6() {
		host = "[" + host + "]"
	}
	scheme := "http"
	if p.https {
		scheme = "https"
	}
	u := url.URL{Scheme: scheme, Host: host, Path: "/"}
	return u.String()
}

// Only ask whether the gateway speaks HTTP. No proxies, redirects, cookies,
// credentials, page content or share identifiers are involved. A home router
// may use a self-signed certificate. This diagnostic does not establish trust.
func (p routerPage) responds(ctx context.Context) bool {
	port := uint16(80)
	if p.https {
		port = 443
	}
	dst := netip.AddrPortFrom(p.route.Gateway, port)
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: p.route.Local.AsSlice()}}
	return p.check(ctx, func(ctx context.Context) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp", dst.String())
	})
}

func (p routerPage) check(ctx context.Context, dial func(context.Context) (net.Conn, error)) bool {
	tr := &http.Transport{
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32 << 10,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // Availability only. See responds.
	}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, p.address(), nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "SharingIsCaring/1.3")
	res, err := tr.RoundTrip(req) // RoundTrip never follows Location.
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode >= 200 && res.StatusCode < 600
}

func gatewayRoutes(n network) []router.Route {
	var result []router.Route
	for _, routes := range [][]router.Route{n.V4, n.V6} {
		for _, r := range routes {
			ip := r.Gateway
			if !r.Local.IsGlobalUnicast() || r.Index <= 0 || !ip.IsValid() || ip.Is4In6() || ip.Is4() != r.Local.Is4() || ip == r.Local || !(ip.IsGlobalUnicast() || ip.IsLinkLocalUnicast()) {
				continue
			}
			if ip.Is6() && ip.IsLinkLocalUnicast() && ip.Zone() == "" {
				continue
			}
			result = append(result, r)
			break
		}
	}
	return result
}

var errChangedNetwork = errors.New("network changed. Restart to select the new network")

type gatewayCheck func(routerPage, context.Context) bool

// Bound total wait independently of the number of available address families.
// Prefer a normal browser URL over a link-local address requiring a zone ID.
func checkGateways(ctx context.Context, routes []router.Route, current func(router.Route) bool, check gatewayCheck) ([]routerPage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, r := range routes {
		if !current(r) {
			return nil, errChangedNetwork
		}
	}
	var pages []routerPage
	for _, secure := range []bool{true, false} {
		for _, r := range routes {
			pages = append(pages, routerPage{r, secure})
		}
	}
	slices.SortStableFunc(pages, func(a, b routerPage) int {
		if (a.route.Gateway.Zone() == "") == (b.route.Gateway.Zone() == "") {
			return 0
		}
		if a.route.Gateway.Zone() == "" {
			return -1
		}
		return 1
	})
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ok := make([]bool, len(pages))
	var group sync.WaitGroup
	for i, p := range pages {
		group.Go(func() { ok[i] = check(p, probe) })
	}
	group.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, r := range routes {
		if !current(r) {
			return nil, errChangedNetwork
		}
	}
	var found []routerPage
	for i, p := range pages {
		if !ok[i] {
			continue
		}
		// Show the best response per gateway, with HTTPS preferred.
		if !slices.ContainsFunc(found, func(f routerPage) bool { return p.route.Gateway == f.route.Gateway }) {
			found = append(found, p)
		}
	}
	return found, nil
}

func showRouterHelp(out io.Writer, routes []router.Route, pages []routerPage, failure error) {
	fmt.Fprintln(out, "\n"+ui.section("Router help"))
	switch {
	case len(routes) == 0:
		fmt.Fprintln(out, ui.warn("No default gateway found on this network."))
	case len(pages) == 0:
		fmt.Fprintln(out, ui.warn("No HTTPS or HTTP response from the selected gateway."))
		for _, r := range routes {
			fmt.Fprintln(out, ui.field("Gateway", ui.paint(sky, r.Gateway.String())))
		}
	default:
		fmt.Fprintln(out, "     Possible router page   "+ui.paint(bold+sky, pages[0].address()))
		fmt.Fprintln(out, ui.note("Verify this address with your router or ISP before signing in."))
		if pages[0].route.Gateway.Zone() != "" {
			fmt.Fprintln(out, ui.warn("Some browsers cannot open scoped IPv6 addresses. Try your ISP app."))
		}
		if pages[0].https {
			fmt.Fprintln(out, ui.warn("The router certificate has not been verified."))
		} else {
			fmt.Fprintln(out, ui.warn("HTTP is unencrypted. Prefer the official app or verified HTTPS."))
		}
	}
	if errors.Is(failure, router.ErrUpstreamNAT) {
		fmt.Fprintln(out, ui.warn("Possible double NAT or carrier-grade NAT. UPnP may not help."))
		fmt.Fprintln(out, ui.note("Try IPv6 or ask your ISP for a public IPv4 address."))
	}
	step := func(n, text string) { fmt.Fprintln(out, "  "+ui.paint(lilac+bold, n)+"  "+text) }
	fmt.Fprintln(out)
	step("1", "Check the router label or ISP app for the model and admin password.")
	fmt.Fprintln(out, ui.note("The admin password may differ from your Wi-Fi password."))
	if failure != nil {
		step("2", "Look up "+ui.paint(sky, "\"enable UPnP\"")+" in the manufacturer's guide for your model.")
		fmt.Fprintln(out, ui.note("UPnP also lets other devices on your network request port openings."))
		step("3", "Save changes and "+ui.paint(mint, "retry")+", or choose "+ui.paint(lilac, "manual")+" for a single rule.")
	} else {
		step("2", "Look up your model's IPv6 firewall or IPv4 port forwarding guide.")
	}
}

func troubleshoot(ctx context.Context, in *bufio.Reader, out io.Writer, n network, failure error) (string, error) {
	routes := gatewayRoutes(n)
	var pages []routerPage
	if len(routes) > 0 {
		fmt.Fprint(out, ui.pending("Checking the selected gateway for a router page"))
		var err error
		pages, err = checkGateways(ctx, routes, n.current, routerPage.responds)
		fmt.Fprint(out, ui.clear())
		if err != nil {
			return "", err
		}
	}
	showRouterHelp(out, routes, pages, failure)
	return helpMenu(in, out, pages, failure, func(p routerPage) error {
		if !n.current(p.route) {
			return errChangedNetwork
		}
		return copyText(p.address())
	})
}

func helpMenu(in *bufio.Reader, out io.Writer, pages []routerPage, failure error, copyPage func(routerPage) error) (string, error) {
	var options []string
	if len(pages) > 0 {
		options = append(options, ui.key("C", "Copy address"))
	}
	if failure != nil {
		options = append(options, ui.key("R", "Retry"), ui.key("M", "Manual"), ui.key("D", "Details"), ui.key("Q", "Quit"))
	} else {
		options = append(options, ui.key("Enter", "Back to manual setup"))
	}
	for {
		fmt.Fprint(out, "\n"+ui.prompt(options...))
		line, err := in.ReadString('\n')
		if err != nil {
			return "", err
		}
		answer := strings.ToLower(strings.TrimSpace(line))
		switch {
		case answer == "c" && len(pages) > 0:
			if err := copyPage(pages[0]); err != nil {
				if errors.Is(err, errChangedNetwork) {
					return "", err
				}
				fmt.Fprintln(out, ui.fail("Clipboard unavailable. Copy the address above."))
			} else {
				fmt.Fprintln(out, ui.ok("Copied "+ui.paint(sky, pages[0].address())))
			}
		case answer == "d" && failure != nil:
			fmt.Fprintln(out, "\n"+ui.section("Check details"))
			for _, detail := range strings.Split(failure.Error(), "\n") {
				fmt.Fprintln(out, ui.note(clean(detail, 180)))
			}
		case answer == "r" && failure != nil:
			return "retry", nil
		case answer == "m" || answer == "" && failure == nil:
			return "manual", nil
		case answer == "" || answer == "q":
			return "", errors.New("setup cancelled")
		}
	}
}
