package router

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

// The full SSDP/description/SOAP exchange takes place on ephemeral
// loopback ports only. The address returned by the mock is never contacted.
type mockIGD struct {
	mu               sync.Mutex
	wan              string
	label            string
	ttl              uint32
	actions          []string
	failVerification bool
	permanentOnly    bool
	ignoreDelete     bool
}

func (m *mockIGD) configure(wan, label string, ttl uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.wan, m.label, m.ttl = wan, label, ttl
}

func (m *mockIGD) request(t *testing.T, v6 bool) (*Lease, error) {
	g, err := m.discover(t, v6)
	if err != nil {
		return nil, err
	}
	if v6 {
		return g.pinhole(t.Context())
	}
	return g.mapping(t.Context(), "")
}
func (m *mockIGD) discover(t *testing.T, v6 bool) (*igd, error) {
	t.Helper()
	ip := netip.MustParseAddr("127.0.0.1")
	service := ip2
	if m.permanentOnly {
		service = ip1
	}
	if v6 {
		ip = netip.IPv6Loopback()
		service = firewall6
	}
	tcp, err := net.ListenTCP("tcp", &net.TCPAddr{IP: ip.AsSlice()})
	if err != nil {
		t.Fatal(err)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/root.xml" {
			fmt.Fprintf(w, `<root><device><deviceList><device><serviceList><service><serviceType>%s</serviceType><controlURL>control</controlURL></service></serviceList></device></deviceList></device></root>`, service)
			return
		}
		if r.URL.Path != "/control" || r.Method != "POST" {
			t.Error("unexpected URI or method", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		text := string(b)
		prefix, action, _ := strings.Cut(strings.Trim(r.Header.Get("SOAPAction"), `"`), "#")
		if prefix != service || !strings.Contains(text, "<u:"+action+" ") {
			t.Error("unexpected action", prefix, action)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.actions = append(m.actions, action)
		val := ""
		switch action {
		case "GetExternalIPAddress":
			val = "<NewExternalIPAddress>" + m.wan + "</NewExternalIPAddress>"
		case "GetSpecificPortMappingEntry":
			if m.label != "" && m.failVerification {
				m.failVerification = false
				http.Error(w, "verification temporarily unavailable", 503)
				return
			}
			if m.label == "" {
				w.WriteHeader(500)
				fmt.Fprint(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><detail><UPnPError><errorCode>714</errorCode></UPnPError></detail></s:Fault></s:Body></s:Envelope>`)
				return
			}
			val = fmt.Sprintf("<NewInternalClient>127.0.0.1</NewInternalClient><NewInternalPort>%d</NewInternalPort><NewEnabled>1</NewEnabled><NewPortMappingDescription>%s</NewPortMappingDescription><NewLeaseDuration>%d</NewLeaseDuration>", Port, m.label, m.ttl)
		case "AddPortMapping":
			if m.permanentOnly && strings.Contains(text, "<NewLeaseDuration>600</NewLeaseDuration>") {
				w.WriteHeader(500)
				fmt.Fprint(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><detail><UPnPError><errorCode>725</errorCode></UPnPError></detail></s:Fault></s:Body></s:Envelope>`)
				return
			}
			duration := "600"
			if m.permanentOnly {
				duration = "0"
			}
			if !strings.Contains(text, "<NewLeaseDuration>"+duration+"</NewLeaseDuration>") || !strings.Contains(text, "<NewProtocol>TCP</NewProtocol>") {
				t.Error("missing lease or protocol")
			}
			_, rest, _ := strings.Cut(text, "<NewPortMappingDescription>")
			m.label, _, _ = strings.Cut(rest, "</NewPortMappingDescription>")
		case "DeletePortMapping":
			if !m.ignoreDelete {
				m.label = ""
			}
		case "AddPinhole":
			if !strings.Contains(text, "<InternalClient>::1</InternalClient><InternalPort>38471</InternalPort><Protocol>6</Protocol><LeaseTime>600</LeaseTime>") {
				t.Error("bad pinhole request")
			}
			val = "<UniqueID>0</UniqueID>"
		case "UpdatePinhole", "DeletePinhole":
			if !strings.Contains(text, "<UniqueID>0</UniqueID>") {
				t.Error("bad pinhole ID")
			}
		default:
			t.Error("unexpected action", action)
		}
		fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:%sResponse xmlns:u="%s">%s</u:%sResponse></s:Body></s:Envelope>`, action, service, val, action)
	})
	server := &httptest.Server{Listener: tcp, Config: &http.Server{Handler: handler}}
	server.Start()
	t.Cleanup(server.Close)
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: ip.AsSlice()})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	go func() {
		var buf [2048]byte
		n, from, err := udp.ReadFromUDP(buf[:])
		if err != nil {
			return
		}
		if !strings.HasPrefix(string(buf[:n]), "M-SEARCH * HTTP/1.1\r\n") {
			t.Error("invalid SSDP request")
		}
		udp.WriteToUDP([]byte("HTTP/1.1 200 OK\r\nLocation: "+server.URL+"/root.xml\r\n\r\n"), from)
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	return discoverOnPort(ctx, Route{Local: ip, Gateway: ip}, udp.LocalAddr().(*net.UDPAddr).AddrPort().Port())
}

func TestUPnPLease(t *testing.T) {
	for _, ipv6 := range []bool{false, true} {
		m := mockIGD{wan: "8.8.8.8", ttl: 590}
		lease, err := m.request(t, ipv6)
		if err != nil {
			t.Fatal(err)
		}
		if lease.External.Addr().Is6() != ipv6 || lease.External.Port() != Port {
			t.Error("wrong external address")
		}
		if d, err := lease.Renew(t.Context()); err != nil || d != lease.Lifetime {
			t.Errorf("renew: %v %v", d, err)
		}
		if err := lease.Remove(t.Context()); err != nil {
			t.Fatal(err)
		}
		m.mu.Lock()
		actions := strings.Join(m.actions, ",")
		m.mu.Unlock()
		if ipv6 && actions != "AddPinhole,UpdatePinhole,DeletePinhole" {
			t.Error(actions)
		}
		if !ipv6 && (!strings.HasSuffix(actions, "GetSpecificPortMappingEntry,DeletePortMapping") || strings.Count(actions, "AddPortMapping") != 2) {
			t.Error(actions)
		}
	}
}

func TestUPnPRefusals(t *testing.T) {
	m := mockIGD{wan: "100.64.1.1"}
	if _, err := m.request(t, false); !errors.Is(err, ErrUpstreamNAT) {
		t.Error(err)
	}
	m.configure("8.8.8.8", "other", 300)
	if _, err := m.request(t, false); err == nil {
		t.Fatal("accepted conflicting mapping")
	}
	m.mu.Lock()
	if strings.Contains(strings.Join(m.actions, ","), "AddPortMapping") {
		t.Error("unexpected mapping request")
	}
	m.mu.Unlock()
	m.configure("8.8.8.8", "", 0)
	if _, err := m.request(t, false); err == nil {
		t.Fatal("accepted permanent lease")
	}
	m.mu.Lock()
	if m.label != "" {
		t.Error("failed to undo permanent lease")
	}
	m.mu.Unlock()
	m.configure("8.8.8.8", "", 600)
	lease, err := m.request(t, false)
	if err != nil {
		t.Fatal(err)
	}
	m.configure("8.8.4.4", "other", 590)
	if _, err := lease.Renew(t.Context()); !errors.Is(err, ErrEndpointChanged) {
		t.Error("WAN address change missed", err)
	}
	if err := lease.Remove(t.Context()); err == nil {
		t.Error("removed another mapping")
	}
}

func TestUPnPGatewayScope(t *testing.T) {
	gateway := netip.MustParseAddr("fe80::1%10")
	base, err := gatewayURL(gateway, nil, "http://[fe80::1]:1234/root.xml")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"http://192.168.1.1/path", "http://example.invalid/", "http://[fe80::1%2511]:1234/path", "//127.0.0.1:8000/path", "file:///c:/temp"} {
		if _, err := gatewayURL(gateway, base, raw); err == nil {
			t.Error("accepted URL outside gateway", raw)
		}
	}
	if u, err := gatewayURL(gateway, base, "/control"); err != nil || u.String() != "http://[fe80::1]:1234/control" {
		t.Error("rejected valid URL")
	}
}

func TestUPnPVerificationFailure(t *testing.T) {
	m := mockIGD{wan: "8.8.8.8", ttl: 600, failVerification: true}
	pending, err := m.request(t, false)
	if err == nil || pending == nil || pending.Renew != nil {
		t.Fatal("missing pending cleanup")
	}
	if err := pending.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.label != "" {
		t.Fatal("unconfirmed mapping left behind")
	}
}

// Only test the search plan and wire format. These routes never reach
// a socket and the integration tests use ephemeral loopback ports.
func TestUPnPDiscoveryTargets(t *testing.T) {
	for _, tc := range []struct{ local, gateway, destination, host string }{
		{"192.0.2.12", "192.0.2.1", "239.255.255.250:1900", "239.255.255.250:1900"},
		{"2001:db8::12", "fe80::1%14", "[ff02::c%14]:1900", "[ff02::c]:1900"},
	} {
		r := Route{Local: netip.MustParseAddr(tc.local), Gateway: netip.MustParseAddr(tc.gateway), Index: 14}
		direct := string(discoveryPacket(netip.AddrPortFrom(r.Gateway, 1900)))
		if strings.Contains(direct, "MX:") || strings.Contains(direct, "%14") {
			t.Error("bad unicast search", direct)
		}
		group, ok := multicastTarget(r, 1900)
		if !ok || group.String() != tc.destination {
			t.Fatalf("got group %v", group)
		}
		packet := string(discoveryPacket(group))
		if !strings.Contains(packet, "HOST: "+tc.host+"\r\n") || !strings.Contains(packet, "MX: 1\r\n") || !strings.HasSuffix(packet, "\r\n\r\n") {
			t.Error("bad multicast packet", packet)
		}
		if _, ok := multicastTarget(r, 50000); ok {
			t.Fatal("unexpected multicast to ephemeral test port")
		}
		r.Index = 0
		if _, ok := multicastTarget(r, 1900); ok {
			t.Fatal("unexpected multicast without a selected interface")
		}
	}
	loop := netip.IPv6Loopback()
	if _, ok := multicastTarget(Route{Local: loop, Gateway: loop, Index: 14}, 1900); ok {
		t.Fatal("unexpected loopback multicast")
	}
}
