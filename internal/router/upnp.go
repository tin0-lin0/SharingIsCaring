package router

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	igdService = "urn:schemas-upnp-org:service:"
	firewall6  = igdService + "WANIPv6FirewallControl:1"
	ip2        = igdService + "WANIPConnection:2"
	ip1        = igdService + "WANIPConnection:1"
	ppp1       = igdService + "WANPPPConnection:1"
)

type igd struct {
	client  *http.Client
	route   Route
	control string
	service string
}

// UPnP searches the gateway directly first. Older gateways may respond
// only to multicast on their own link. Neither path follows an off-gateway
// location, redirect, control URL or proxy.
func UPnP(ctx context.Context, r Route) (*Lease, error) {
	g, err := discoverIGD(ctx, r)
	if err != nil {
		return nil, err
	}
	if r.Local.Is6() {
		return g.pinhole(ctx)
	}
	return g.mapping(ctx, "")
}

func discoverIGD(ctx context.Context, r Route) (*igd, error) {
	if !r.Local.IsValid() || !r.Gateway.IsValid() || r.Local.Is4() != r.Gateway.Is4() ||
		r.Gateway.IsMulticast() || r.Gateway.IsUnspecified() || r.Gateway.IsLoopback() || r.Local.Zone() != "" {
		return nil, errors.New("invalid UPnP gateway or local address")
	}
	return discoverOnPort(ctx, r, 1900)
}

func discoverOnPort(ctx context.Context, r Route, ssdpPort uint16) (*igd, error) {
	location, err := searchGateway(ctx, r, ssdpPort)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: r.Local.AsSlice()}}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			// Pin every TCP connection to the scoped numeric address. In particular,
			// never perform a hostname lookup supplied by a discovery response.
			return dialer.DialContext(ctx, network, net.JoinHostPort(r.Gateway.String(), port))
		},
		MaxResponseHeaderBytes: 16 << 10, DisableKeepAlives: true, DisableCompression: true,
	}
	g := igd{route: r, client: &http.Client{
		Transport: transport, Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if err := g.describe(ctx, location); err != nil {
		return nil, err
	}
	return &g, nil
}

func multicastTarget(r Route, port uint16) (netip.AddrPort, bool) {
	// Never multicast when using an alternative test port or loopback.
	if port != 1900 || r.Index <= 0 || r.Local.IsLoopback() || r.Gateway.IsLoopback() {
		return netip.AddrPort{}, false
	}
	if r.Local.Is4() {
		return netip.MustParseAddrPort("239.255.255.250:1900"), true
	}
	group := netip.MustParseAddr("ff02::c").WithZone(strconv.Itoa(r.Index))
	return netip.AddrPortFrom(group, 1900), true
}

func discoveryPacket(destination netip.AddrPort) []byte {
	host := netip.AddrPortFrom(destination.Addr().WithZone(""), destination.Port())
	mx := ""
	if destination.Addr().IsMulticast() {
		mx = "MX: 1\r\n"
	}
	return []byte(fmt.Sprintf("M-SEARCH * HTTP/1.1\r\nHOST: %s\r\nMAN: \"ssdp:discover\"\r\n%sST: upnp:rootdevice\r\nUSER-AGENT: Windows/10 UPnP/1.1 SharingIsCaring/1.3\r\n\r\n", host, mx))
}

// SSDP responses may come from another UDP port, but must originate
// from the same gateway on the selected interface.
func searchGateway(ctx context.Context, r Route, port uint16) (*url.URL, error) {
	family := "udp4"
	if r.Local.Is6() {
		family = "udp6"
	}
	sock, err := net.ListenUDP(family, &net.UDPAddr{IP: r.Local.AsSlice()})
	if err != nil {
		return nil, err
	}
	defer sock.Close()
	stop := context.AfterFunc(ctx, func() { sock.Close() })
	defer stop()
	destination := netip.AddrPortFrom(r.Gateway, port)
	var buf [8192]byte
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if attempt == 1 {
			group, ok := multicastTarget(r, port)
			if !ok {
				break
			}
			if err := selectMulticastInterface(sock, r); err != nil {
				return nil, err
			}
			destination = group
		}
		if err := sock.SetDeadline(time.Now().Add(1150 * time.Millisecond)); err != nil {
			return nil, err
		}
		if _, err := sock.WriteToUDPAddrPort(discoveryPacket(destination), destination); err != nil {
			return nil, err
		}
		for {
			n, from, err := sock.ReadFromUDPAddrPort(buf[:])
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				// A gateway may reject unicast UDP with an ICMP error.
				if e, ok := err.(net.Error); attempt == 0 || (ok && e.Timeout()) {
					break
				}
				return nil, err
			}
			// Zone strings may be interface names or numeric indices.
			if from.Addr().WithZone("") != r.Gateway.WithZone("") {
				continue
			}
			response, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(buf[:n])), nil)
			if err != nil {
				continue
			}
			response.Body.Close()
			if response.StatusCode != 200 {
				continue
			}
			location, err := gatewayURL(r.Gateway, nil, response.Header.Get("Location"))
			if err == nil {
				return location, nil
			}
		}
	}
	return nil, errors.New("no UPnP response from the selected gateway")
}

func gatewayURL(gateway netip.Addr, base *url.URL, raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || raw == "" {
		return nil, errors.New("missing or malformed UPnP URL")
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || ip.WithZone("") != gateway.WithZone("") || (ip.Zone() != "" && ip.Zone() != gateway.Zone()) ||
		u.Scheme != "http" || u.User != nil || u.Opaque != "" || u.Fragment != "" {
		return nil, errors.New("UPnP URL outside the selected gateway")
	}
	return u, nil
}

func (g *igd) describe(ctx context.Context, location *url.URL) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location.String(), nil)
	if err != nil {
		return err
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("UPnP description returned HTTP %d", resp.StatusCode)
	}
	dec := xml.NewDecoder(io.LimitReader(resp.Body, 512<<10))
	controls := make(map[string]string)
	base := location
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "URLBase":
			var s string
			if err := dec.DecodeElement(&s, &start); err != nil {
				return err
			}
			if strings.TrimSpace(s) != "" {
				base, err = gatewayURL(g.route.Gateway, nil, s)
				if err != nil {
					return err
				}
			}
		case "service":
			var svc struct {
				Type    string `xml:"serviceType"`
				Control string `xml:"controlURL"`
			}
			if err := dec.DecodeElement(&svc, &start); err != nil {
				return err
			}
			controls[strings.TrimSpace(svc.Type)] = svc.Control
		}
	}
	services := []string{ip2, ip1, ppp1}
	if g.route.Local.Is6() {
		services = []string{firewall6}
	}
	for _, name := range services {
		if raw := controls[name]; raw != "" {
			u, err := gatewayURL(g.route.Gateway, base, raw)
			if err != nil {
				return err
			}
			g.control, g.service = u.String(), name
			return nil
		}
	}
	return errors.New("gateway lacks the requested UPnP service")
}

type soapReply struct {
	XMLName  xml.Name
	ID       string  `xml:"UniqueID"`
	External string  `xml:"NewExternalIPAddress"`
	Client   string  `xml:"NewInternalClient"`
	Port     uint16  `xml:"NewInternalPort"`
	Label    string  `xml:"NewPortMappingDescription"`
	TTL      *uint32 `xml:"NewLeaseDuration"`
	Enabled  bool    `xml:"NewEnabled"`
}
type igdFault int

func (f igdFault) Error() string { return fmt.Sprintf("UPnP error %d", int(f)) }

func (g *igd) call(ctx context.Context, action, params string) (soapReply, error) {
	// action, service and XML fields are constants or local numeric values.
	body := fmt.Sprintf(`<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%s xmlns:u="%s">%s</u:%s></s:Body></s:Envelope>`, action, g.service, params, action)
	var out soapReply
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.control, strings.NewReader(body))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", `"`+g.service+"#"+action+`"`)
	resp, err := g.client.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	var env struct {
		XMLName xml.Name `xml:"Envelope"`
		Body    struct {
			Fault  int       `xml:"Fault>detail>UPnPError>errorCode"`
			Result soapReply `xml:",any"`
		} `xml:"Body"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&env); err != nil {
		return out, err
	}
	if env.Body.Fault != 0 {
		return out, igdFault(env.Body.Fault)
	}
	result := env.Body.Result
	if resp.StatusCode != 200 || result.XMLName.Local != action+"Response" || result.XMLName.Space != g.service {
		return out, fmt.Errorf("unexpected UPnP %s response (HTTP %d)", action, resp.StatusCode)
	}
	return result, nil
}

func (g *igd) pinhole(ctx context.Context) (*Lease, error) {
	// IGD v2 WANIPv6FirewallControl. Remote port 0 and blank RemoteHost
	// permit arbitrary peer addresses, always for this local TCP port only.
	expires := time.Now().Add(Lifetime)
	result, err := g.call(ctx, "AddPinhole", fmt.Sprintf(
		"<RemoteHost></RemoteHost><RemotePort>0</RemotePort><InternalClient>%s</InternalClient><InternalPort>%d</InternalPort><Protocol>6</Protocol><LeaseTime>%d</LeaseTime>", g.route.Local, Port, Lifetime/time.Second))
	if err != nil {
		return nil, err
	}
	id, err := strconv.ParseUint(strings.TrimSpace(result.ID), 10, 16)
	if err != nil {
		return nil, errors.New("invalid UPnP pinhole ID")
	}
	key := fmt.Sprintf("<UniqueID>%d</UniqueID>", id)
	return &Lease{External: netip.AddrPortFrom(g.route.Local, Port), Lifetime: Lifetime,
		Renew: func(ctx context.Context) (time.Duration, error) {
			if !time.Now().Before(expires) {
				return 0, ErrEndpointChanged
			}
			next := time.Now().Add(Lifetime)
			_, err := g.call(ctx, "UpdatePinhole", key+fmt.Sprintf("<NewLeaseTime>%d</NewLeaseTime>", Lifetime/time.Second))
			if errors.Is(err, igdFault(704)) {
				return 0, ErrEndpointChanged
			}
			if err != nil {
				return 0, err
			}
			expires = next
			return Lifetime, nil
		},
		Remove: func(ctx context.Context) error {
			if !time.Now().Before(expires) {
				return nil
			}
			_, err := g.call(ctx, "DeletePinhole", key)
			if errors.Is(err, igdFault(704)) {
				return nil
			}
			return err
		},
	}, nil
}

func (g *igd) external(ctx context.Context) (netip.Addr, error) {
	out, err := g.call(ctx, "GetExternalIPAddress", "")
	if err != nil {
		return netip.Addr{}, err
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(out.External))
	if err != nil || !ip.Is4() {
		return netip.Addr{}, errors.New("invalid WAN IPv4 address")
	}
	if !Public(ip) {
		return netip.Addr{}, ErrUpstreamNAT
	}
	return ip, nil
}

// A caller must persist this label before requesting a rule with no expiry.
func NewMappingLabel() string {
	var nonce [8]byte
	rand.Read(nonce[:])
	return "SIC-" + hex.EncodeToString(nonce[:])
}

func permanentGateway(ctx context.Context, r Route, label string) (*igd, error) {
	_, err := hex.DecodeString(strings.TrimPrefix(label, "SIC-"))
	if !r.Local.Is4() || !strings.HasPrefix(label, "SIC-") || len(label) != 20 || err != nil {
		return nil, errors.New("invalid UPnP recovery record")
	}
	g, err := discoverIGD(ctx, r)
	if err != nil {
		return nil, err
	}
	if g.service != ip1 && g.service != ppp1 {
		return nil, errors.New("expected a version 1 UPnP mapping service")
	}
	return g, nil
}

// PermanentUPnP is only used after an explicit choice following error 725.
func PermanentUPnP(ctx context.Context, r Route, label string) (*Lease, error) {
	g, err := permanentGateway(ctx, r, label)
	if err != nil {
		return nil, err
	}
	return g.mapping(ctx, label)
}

func RecoverUPnP(ctx context.Context, r Route, label string) error {
	g, err := permanentGateway(ctx, r, label)
	if err != nil {
		return err
	}
	return g.removeMapping(ctx, label, true)
}

var mappingKey = fmt.Sprintf("<NewRemoteHost></NewRemoteHost><NewExternalPort>%d</NewExternalPort><NewProtocol>TCP</NewProtocol>", Port)

const missingMapping = igdFault(714)

var errLifetime = errors.New("router did not honor the requested UPnP lifetime")
var mappingConflict = errors.New("another rule uses TCP 38471. Check your router before retrying")

func (g *igd) owned(ctx context.Context, label string) (soapReply, error) {
	record, err := g.call(ctx, "GetSpecificPortMappingEntry", mappingKey)
	if err == nil && (record.Client != g.route.Local.String() || record.Port != Port || record.Label != label) {
		return record, mappingConflict
	}
	return record, err
}

func (g *igd) removeMapping(ctx context.Context, label string, verify bool) error {
	if _, err := g.owned(ctx, label); err != nil {
		if errors.Is(err, missingMapping) {
			return nil
		}
		return err
	}
	_, err := g.call(ctx, "DeletePortMapping", mappingKey)
	if !verify {
		return err
	}
	// Even a lost delete response is safe when a fresh lookup confirms absence.
	if _, check := g.owned(ctx, label); errors.Is(check, missingMapping) {
		return nil
	}
	return errors.Join(ErrCleanup, err)
}

func (g *igd) mapping(ctx context.Context, label string) (*Lease, error) {
	ip, err := g.external(ctx)
	if err != nil {
		return nil, err
	}
	permanent := label != ""
	seconds := Lifetime / time.Second
	if permanent {
		seconds = 0
	} else {
		label = NewMappingLabel()
	}
	if _, err := g.owned(ctx, label); !errors.Is(err, missingMapping) {
		if err == nil {
			err = mappingConflict
		}
		return nil, err
	}
	remove := func(ctx context.Context) error { return g.removeMapping(ctx, label, permanent) }
	check := func(ctx context.Context) (time.Duration, error) {
		entry, err := g.owned(ctx, label)
		if errors.Is(err, missingMapping) || errors.Is(err, mappingConflict) {
			return 0, ErrEndpointChanged
		}
		if err != nil {
			return 0, fmt.Errorf("cannot confirm UPnP lease: %w", err)
		}
		if !entry.Enabled || entry.TTL == nil {
			return 0, errors.New("router did not confirm an enabled mapping and lifetime")
		}
		d := time.Duration(*entry.TTL) * time.Second
		if (d == 0) != permanent || d > Lifetime {
			return 0, errLifetime
		}
		return d, nil
	}
	add := func(ctx context.Context) (time.Duration, error) {
		params := mappingKey + fmt.Sprintf("<NewInternalPort>%d</NewInternalPort><NewInternalClient>%s</NewInternalClient><NewEnabled>1</NewEnabled><NewPortMappingDescription>%s</NewPortMappingDescription><NewLeaseDuration>%d</NewLeaseDuration>", Port, g.route.Local, label, seconds)
		if _, err := g.call(ctx, "AddPortMapping", params); err != nil {
			if !permanent && (g.service == ip1 || g.service == ppp1) && errors.Is(err, igdFault(725)) {
				return 0, ErrPermanentOnly
			}
			return 0, err
		}
		d, err := check(ctx)
		if errors.Is(err, errLifetime) {
			err = errors.Join(err, remove(ctx))
		}
		return d, err
	}
	duration, err := add(ctx)
	if err != nil {
		// A lost response is ambiguous. Only remove a rule with our own label.
		return &Lease{Permanent: permanent, Remove: remove}, err
	}
	return &Lease{External: netip.AddrPortFrom(ip, Port), Lifetime: duration, Permanent: permanent, Remove: remove,
		Renew: func(ctx context.Context) (time.Duration, error) {
			wan, err := g.external(ctx)
			if err != nil {
				return 0, err
			}
			if wan != ip {
				return 0, ErrEndpointChanged
			}
			if d, err := check(ctx); err != nil || permanent {
				return d, err
			}
			return add(ctx)
		}}, nil
}
