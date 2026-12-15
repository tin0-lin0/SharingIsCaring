package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"sharingiscaring/internal/router"
)

func chooseNetwork(in *bufio.Reader) (network, error) {
	ns, err := networks()
	if err != nil {
		return network{}, err
	}
	if len(ns) == 0 {
		return network{}, errors.New("no usable network found. Try -local for a preview")
	}
	var routed []network
	for _, n := range ns {
		if slices.ContainsFunc(preferred(n), func(r router.Route) bool { return r.Gateway.IsValid() }) {
			routed = append(routed, n)
		}
	}
	if len(routed) > 0 {
		ns = routed
	}
	fmt.Println("\n" + ui.section("Network"))
	for i, n := range ns {
		title := ui.paint(bold, clean(n.Name, 64))
		if len(ns) > 1 {
			title = ui.key(strconv.Itoa(i+1), title)
		}
		fmt.Println("     " + title)
		for _, ip := range n.candidates() {
			fmt.Println(ui.field(family(ip), ui.paint(sky, ip.String())))
		}
	}
	if len(ns) == 1 {
		return ns[0], nil
	}
	for {
		line, err := ask(in, ui.prompt("Choose network [1]"))
		if err != nil {
			return network{}, err
		}
		if line == "" {
			return ns[0], nil
		}
		i, err := strconv.Atoi(line)
		if err == nil && i > 0 && i <= len(ns) {
			return ns[i-1], nil
		}
	}
}

func (n network) candidates() []netip.Addr {
	var ips []netip.Addr
	for _, routes := range [][]router.Route{n.V6, n.V4} {
		if len(routes) > 0 {
			ips = append(ips, routes[0].Local)
		}
	}
	return ips
}

func (n network) modePath() string {
	base := os.Getenv("LOCALAPPDATA")
	if n.ID == "" || !filepath.IsAbs(base) {
		return ""
	}
	return filepath.Join(base, "SharingIsCaring", "networks", fmt.Sprintf("%x.mode", sha256.Sum256([]byte(n.ID))))
}

func chooseMode(in *bufio.Reader, n network, forget bool) (string, error) {
	file := n.modePath()
	if file != "" {
		if forget {
			if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
				return "", err
			}
		} else if data, err := os.ReadFile(file); err == nil {
			switch string(data) {
			case "auto", "manual", "local":
				fmt.Println(ui.ok("Saved mode  " + ui.paint(mint, string(data)) + ui.paint(muted, "   "+ui.glyph("·", "/")+"   -forget to change")))
				return string(data), nil
			}
		}
	}
	options := []string{ui.key("M", "Manual"), ui.key("L", "Local only"), ui.key("Enter", "Cancel")}
	if n.ID != "" {
		fmt.Println(ui.note("Automatic mode requests temporary router access for TCP " + port + "."))
		fmt.Println(ui.note("Use it only on networks you have permission to manage."))
		options = append([]string{ui.key("A", "Automatic")}, options...)
	} else {
		fmt.Println(ui.warn("Unknown network. Router automation is unavailable."))
	}
	prompt := ui.prompt(options...)
	mode := ""
	for mode == "" {
		answer, err := ask(in, prompt)
		if err != nil {
			return "", err
		}
		switch strings.ToLower(answer) {
		case "a", "auto":
			if n.ID != "" {
				mode = "auto"
			}
		case "m", "manual":
			mode = "manual"
		case "l", "local":
			mode = "local"
		case "", "q":
			return "", errors.New("setup cancelled")
		}
	}
	if file == "" {
		fmt.Println(ui.note("This selection applies once."))
	} else {
		remember, err := ask(in, ui.prompt("Remember for this network?", ui.key("y/N", "")))
		if err != nil {
			return "", err
		}
		if strings.EqualFold(remember, "y") || strings.EqualFold(remember, "yes") {
			if os.MkdirAll(filepath.Dir(file), 0700) != nil || os.WriteFile(file, []byte(mode), 0600) != nil {
				fmt.Println(ui.warn("Could not save the selection. Continuing once."))
			}
		}
	}
	return mode, nil
}

func matchesNetwork(n network, r router.Route, ns []network) bool {
	for _, current := range ns {
		if n.ID != current.ID || n.ID == "" && n.Name != current.Name {
			continue
		}
		if slices.Contains(current.V6, r) || slices.Contains(current.V4, r) {
			return true
		}
	}
	return false
}
func (n network) current(r router.Route) bool {
	ns, err := networks()
	return err == nil && matchesNetwork(n, r, ns)
}

func family(ip netip.Addr) string {
	if ip.Is4() {
		return "IPv4"
	}
	return "IPv6"
}

func bind(ip netip.Addr) (net.Listener, error) {
	proto := "tcp6"
	if ip.Is4() {
		proto = "tcp4"
	}
	return net.Listen(proto, netip.AddrPortFrom(ip, router.Port).String())
}

func manualIPv4(line string) (netip.AddrPort, error) {
	ip, err := netip.ParseAddr(line)
	if err != nil || !ip.Is4() || !router.Public(ip) {
		return netip.AddrPort{}, errors.New("enter the router's public IPv4 address. Private or shared WAN addresses may indicate double NAT or carrier-grade NAT")
	}
	return netip.AddrPortFrom(ip, router.Port), nil
}

func manualRoute(ctx context.Context, in *bufio.Reader, n network) (router.Route, netip.AddrPort, error) {
	routes := slices.Concat(n.V6, n.V4)
	if len(routes) == 0 {
		return router.Route{}, netip.AddrPort{}, errors.New("no address available")
	}
	fmt.Println("\n" + ui.section("Manual setup"))
	for i, r := range routes {
		if r.Local.Is6() {
			fmt.Printf("  %s   Allow TCP %s to %s\n", ui.key(strconv.Itoa(i+1), "IPv6"), port, ui.paint(sky, r.Local.String()))
		} else {
			fmt.Printf("  %s   Forward TCP %s to %s\n", ui.key(strconv.Itoa(i+1), "IPv4"), port, ui.paint(sky, r.Local.String()+":"+port))
		}
	}
	for {
		answer, err := ask(in, ui.prompt("Choose address [1]", ui.key("H", "Router help"), ui.key("Q", "Cancel")))
		if err != nil {
			return router.Route{}, netip.AddrPort{}, err
		}
		if strings.EqualFold(answer, "h") {
			if _, err := troubleshoot(ctx, in, os.Stdout, n, nil); err != nil {
				return router.Route{}, netip.AddrPort{}, err
			}
			continue
		}
		if strings.EqualFold(answer, "q") {
			return router.Route{}, netip.AddrPort{}, errors.New("setup cancelled")
		}
		if answer == "" {
			answer = "1"
		}
		i, err := strconv.Atoi(answer)
		if err != nil || i < 1 || i > len(routes) {
			continue
		}
		r := routes[i-1]
		if r.Local.Is6() || router.Public(r.Local) {
			return r, netip.AddrPortFrom(r.Local, router.Port), nil
		}
		value, err := ask(in, ui.prompt("Router's public IPv4 address (WAN)"))
		if err != nil {
			return router.Route{}, netip.AddrPort{}, err
		}
		external, err := manualIPv4(value)
		if err == nil {
			return r, external, nil
		}
		fmt.Println(ui.fail(err.Error()))
	}
}

type mapper struct {
	name    string
	open    func(context.Context, router.Route) (*router.Lease, error)
	timeout time.Duration
}

var protocols = []mapper{
	{"PCP", router.PCP, 3 * time.Second},
	{"NAT-PMP", router.PMP, 3 * time.Second},
	{"UPnP", router.UPnP, 4 * time.Second},
}

type binding struct {
	route    router.Route
	listener net.Listener
	external netip.AddrPort
	protocol string
	lease    *router.Lease
	current  func(router.Route) bool
	finish   func(bool) error
}

func (b *binding) host() string {
	if b.external.Port() == 443 {
		if b.external.Addr().Is6() {
			return "[" + b.external.Addr().String() + "]"
		}
		return b.external.Addr().String()
	}
	return b.external.String()
}

func releaseLease(lease *router.Lease) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3500*time.Millisecond)
	defer cancel()
	return lease.Remove(ctx)
}

func (b *binding) close() error {
	b.listener.Close()
	if b.lease == nil {
		return nil
	}
	var err error
	if b.current(b.route) {
		err = releaseLease(b.lease)
	} else {
		err = errChangedNetwork
	}
	if b.finish != nil {
		err = errors.Join(err, b.finish(err == nil))
	}
	if b.lease.Permanent {
		if err != nil {
			return fmt.Errorf("TCP %s may still be open. Run Automatic again on this network or check the router: %w", port, err)
		}
		fmt.Println(ui.ok("Router rule removed and verified."))
	} else if err != nil {
		fmt.Println(ui.warn("Could not confirm router cleanup. Temporary lease should expire."))
	}
	return nil
}

type connector struct {
	methods  []mapper
	listen   func(netip.Addr) (net.Listener, error)
	approved func(router.Route) bool
	report   func(attempt)
}

func (c connector) automatic(ctx context.Context, routes ...router.Route) (*binding, error) {
	var failures []error
	for _, r := range routes {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !r.Gateway.IsValid() || r.Gateway.IsUnspecified() || r.Local.Is4() != r.Gateway.Is4() {
			failures = append(failures, fmt.Errorf("%s gateway unavailable", family(r.Local)))
			continue
		}
		if !c.approved(r) {
			return nil, errChangedNetwork
		}
		listener, err := c.listen(r.Local)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, method := range c.methods {
			if r.Local.Is6() && method.name == "NAT-PMP" {
				continue
			}
			if ctx.Err() != nil || !c.approved(r) {
				listener.Close()
				return nil, errChangedNetwork
			}
			label := family(r.Local) + " / " + method.name
			a := attempt{family: family(r.Local), method: method.name, pending: true}
			c.report(a)
			probe, cancel := context.WithTimeout(ctx, method.timeout)
			lease, err := method.open(probe, r)
			cancel()
			a.pending = false
			if err != nil {
				a.err = err
				c.report(a)
				if lease != nil && (!c.approved(r) || releaseLease(lease) != nil) {
					listener.Close()
					return nil, errors.Join(router.ErrCleanup, err)
				}
				failures = append(failures, fmt.Errorf("%s: %w", label, err))
				continue
			}
			b := &binding{route: r, listener: listener, external: lease.External, protocol: method.name, lease: lease, current: c.approved}
			if !router.Public(lease.External.Addr()) || lease.External.Addr().Is4() != r.Local.Is4() || lease.External.Port() == 0 || lease.Lifetime <= 0 || ctx.Err() != nil || !c.approved(r) {
				b.close()
				a.err = errors.New("invalid router lease, network changed or setup cancelled")
				c.report(a)
				return nil, a.err
			}
			c.report(a)
			return b, nil
		}
		listener.Close()
	}
	if len(failures) == 0 {
		return nil, errors.New("no eligible router")
	}
	return nil, errors.Join(failures...)
}

func preferred(n network) []router.Route {
	var routes []router.Route
	if len(n.V6) > 0 {
		routes = append(routes, n.V6[0])
	}
	if len(n.V4) > 0 {
		routes = append(routes, n.V4[0])
	}
	return routes
}

func selectBinding(ctx context.Context, in *bufio.Reader, n network, mode string) (*binding, string, error) {
	if mode == "auto" {
		if n.ID == "" {
			return nil, "", errors.New("network identity unavailable. Use -manual")
		}
		if err := n.recoverMapping(ctx); err != nil {
			return nil, "", err
		}
		fw, err := setup(in, n.candidates())
		if err != nil {
			return nil, "", err
		}
		c := connector{protocols, bind, n.current, func(a attempt) { fmt.Print(ui.result(a)) }}
		for {
			fmt.Println("\n" + ui.section("Router checks"))
			b, err := c.automatic(ctx, preferred(n)...)
			if err == nil {
				return b, fw, nil
			}
			if errors.Is(err, router.ErrCleanup) {
				return nil, "", router.ErrCleanup
			}
			if ctx.Err() != nil {
				return nil, "", ctx.Err()
			}
			if errors.Is(err, errChangedNetwork) {
				return nil, "", err
			}
			if errors.Is(err, router.ErrPermanentOnly) {
				yes, askErr := askPermanent(in)
				if askErr != nil {
					return nil, "", askErr
				}
				if yes {
					fmt.Print(ui.pending("Opening and verifying TCP " + port))
					b, err = n.permanent(ctx, bind)
					fmt.Print(ui.clear())
					if err == nil {
						fmt.Println(ui.ok("Router rule verified. Press Q to remove it when done."))
						return b, fw, nil
					}
					if errors.Is(err, router.ErrCleanup) || errors.Is(err, errChangedNetwork) || ctx.Err() != nil {
						return nil, "", err
					}
					fmt.Println(ui.fail("Couldn't create the rule. " + clean(err.Error(), 160)))
					answer, readErr := ask(in, ui.prompt(ui.key("M", "Manual setup"), ui.key("Enter", "Cancel")))
					if readErr != nil {
						return nil, "", readErr
					}
					if !strings.EqualFold(answer, "m") {
						return nil, "", err
					}
				}
			} else {
				fmt.Println(ui.warn("Automatic setup couldn't open a temporary connection."))
				choice, helpErr := troubleshoot(ctx, in, os.Stdout, n, err)
				if helpErr != nil {
					return nil, "", helpErr
				}
				if choice == "retry" {
					continue
				}
			}
			r, external, err := manualRoute(ctx, in, n)
			if err != nil {
				return nil, "", err
			}
			if !slices.Contains(n.candidates(), r.Local) {
				fw, err = setup(in, []netip.Addr{r.Local})
				if err != nil {
					return nil, "", err
				}
			}
			return n.manualBinding(r, external, fw)
		}
	}
	if mode == "local" {
		ip := netip.IPv6Loopback()
		b, fw, err := n.manualBinding(router.Route{Local: ip}, netip.AddrPortFrom(ip, router.Port), "Local preview only")
		if err == nil {
			return b, fw, nil
		}
		ip = netip.MustParseAddr("127.0.0.1")
		return n.manualBinding(router.Route{Local: ip}, netip.AddrPortFrom(ip, router.Port), "Local preview only")
	}
	r, external, err := manualRoute(ctx, in, n)
	if err != nil {
		return nil, "", err
	}
	fw, err := setup(in, []netip.Addr{r.Local})
	if err != nil {
		return nil, "", err
	}
	return n.manualBinding(r, external, fw)
}
func (n network) manualBinding(r router.Route, external netip.AddrPort, fw string) (*binding, string, error) {
	if !r.Local.IsLoopback() && !n.current(r) {
		return nil, "", errors.New("network changed. Restart to select a network")
	}
	l, err := bind(r.Local)
	if err != nil {
		return nil, "", err
	}
	return &binding{route: r, external: external, listener: l, protocol: "Manual", current: n.current}, fw, nil
}
