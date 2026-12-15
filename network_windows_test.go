package main

import (
	"net/netip"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestNetworkConsentIdentity(t *testing.T) {
	a, b, c := windows.GUID{Data1: 1}, windows.GUID{Data1: 2}, windows.GUID{Data1: 3}
	id := networkID(a, b)
	if len(id) != 64 || id != networkID(a, b) || id == networkID(a, c) || id == networkID(c, b) {
		t.Fatal("identity must bind both profile and adapter")
	}
	if networkID(a, windows.GUID{}) != "" || networkID(a, a) != "" || networkID(windows.GUID{}, b) != "" {
		t.Fatal("ambiguous identity permitted")
	}
}

func fakeSocketAddress(s string) windows.SocketAddress {
	ip := netip.MustParseAddr(s)
	raw := new(syscall.RawSockaddrAny)
	if ip.Is4() {
		a := (*syscall.RawSockaddrInet4)(unsafe.Pointer(raw))
		a.Family = windows.AF_INET
		a.Addr = ip.As4()
	} else {
		a := (*syscall.RawSockaddrInet6)(unsafe.Pointer(raw))
		a.Family = windows.AF_INET6
		a.Addr = ip.As16()
	}
	return windows.SocketAddress{Sockaddr: raw, SockaddrLength: int32(unsafe.Sizeof(*raw))}
}

func TestAdapterRoutes(t *testing.T) {
	const stable = "2001:1234::1"
	addrs := []windows.IpAdapterUnicastAddress{
		{Address: fakeSocketAddress("2001:1234::2"), SuffixOrigin: windows.IpSuffixOriginRandom},
		{Address: fakeSocketAddress("192.168.1.3"), OnLinkPrefixLength: 24},
		{Address: fakeSocketAddress("172.16.1.3"), PrefixOrigin: windows.IpPrefixOriginDhcp, OnLinkPrefixLength: 24},
		{Address: fakeSocketAddress(stable)},
		{Address: fakeSocketAddress("fe80::1")},
		{Address: fakeSocketAddress("fd00::123")},
		{Address: fakeSocketAddress("169.254.0.1")},
		{Address: fakeSocketAddress("192.168.1.33")},
	}
	for i := 0; i < len(addrs)-1; i++ {
		addrs[i].DadState = windows.IpDadStatePreferred
		addrs[i].Next = &addrs[i+1]
	}
	addrs[len(addrs)-1].DadState = windows.IpDadStateDeprecated
	gw6 := windows.IpAdapterGatewayAddress{Address: fakeSocketAddress("fe80::abc")}
	gw4 := windows.IpAdapterGatewayAddress{Address: fakeSocketAddress("192.168.1.1"), Next: &gw6}
	name, _ := windows.UTF16PtrFromString("Wi-Fi")
	adapter := windows.IpAdapterAddresses{IfIndex: 12, Ipv6IfIndex: 14, FriendlyName: name, FirstUnicastAddress: &addrs[0], FirstGatewayAddress: &gw4}
	n := networkFor(&adapter, windows.GUID{Data1: 1}, connectedProfile{name: "Cafe\x1b[32m", id: windows.GUID{Data1: 3}})
	if n.Name != "Wi-Fi / Cafe?[32m" || n.ID == "" {
		t.Fatal("network label or ID missing or unsafe")
	}
	if len(n.V6) != 2 || n.V6[0].Local.String() != stable || n.V6[0].Gateway.String() != "fe80::abc%14" || n.V6[0].Index != 14 {
		t.Fatalf("incorrect IPv6 order or scope: %v", n.V6)
	}
	if len(n.V4) != 2 || n.V4[0].Local.String() != "192.168.1.3" || n.V4[0].Index != 12 || n.V4[0].Gateway.String() != "192.168.1.1" || n.V4[1].Gateway.IsValid() {
		t.Fatalf("incorrect IPv4 order or gateway: %v", n.V4)
	}
	adapter.FirstGatewayAddress = nil
	n = networkFor(&adapter, windows.GUID{Data1: 1}, connectedProfile{})
	if n.ID != "" || n.V4[0].Gateway.IsValid() || n.V6[0].Gateway.IsValid() {
		t.Fatal("unknown profile or gateway trusted")
	}
}

// Exercise the native API bindings without sending any network traffic.
func TestWindowsLocalAdapterInventory(t *testing.T) {
	ns, err := networks()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range ns {
		if n.ID != "" && len(n.ID) != 64 {
			t.Fatal("invalid profile hash")
		}
		for _, r := range n.V6 {
			if !r.Local.Is6() || (r.Gateway.IsValid() && !r.Gateway.Is6()) || (r.Gateway.IsLinkLocalUnicast() && r.Gateway.Zone() == "") {
				t.Fatal("invalid IPv6 route")
			}
		}
		for _, r := range n.V4 {
			if !r.Local.Is4() || (r.Gateway.IsValid() && !r.Gateway.Is4()) {
				t.Fatal("invalid IPv4 route")
			}
		}
	}
}
