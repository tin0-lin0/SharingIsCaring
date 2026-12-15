package main

import (
	"crypto/sha256"
	"fmt"
	"net/netip"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unsafe"

	"sharingiscaring/internal/router"

	"golang.org/x/sys/windows"
)

type network struct {
	Name, ID string
	V6, V4   []router.Route
}

type connectedProfile struct {
	id       windows.GUID
	name     string
	internet bool
}

// Windows Network List Manager (netlistmgr.h). Get-NetConnectionProfile's
// InstanceID can identify the *adapter*, which survives changing networks.
// INetwork.GetNetworkId gives us the connected network's own GUID.
type nlmObject struct{ methods *[13]uintptr }

func (o *nlmObject) get(slot int, dest unsafe.Pointer) bool {
	hr, _, _ := syscall.SyscallN(o.methods[slot], uintptr(unsafe.Pointer(o)), uintptr(dest))
	return hr == 0
}

func (o *nlmObject) release() {
	syscall.SyscallN(o.methods[2], uintptr(unsafe.Pointer(o)))
}

var freeName = windows.NewLazySystemDLL("oleaut32.dll").NewProc("SysFreeString")

func connectedNetwork(c *nlmObject) (windows.GUID, connectedProfile) {
	var adapter windows.GUID
	var net *nlmObject
	var p connectedProfile
	// INetworkConnection.GetAdapterId, GetNetwork, GetConnectivity.
	if !c.get(12, unsafe.Pointer(&adapter)) || !c.get(7, unsafe.Pointer(&net)) || net == nil {
		return adapter, p
	}
	defer net.release()
	var connectivity uint32
	if c.get(10, unsafe.Pointer(&connectivity)) {
		p.internet = connectivity&(0x40|0x400) != 0
	}
	var name *uint16
	if net.get(7, unsafe.Pointer(&name)) && name != nil { // INetwork.GetName
		p.name = windows.UTF16PtrToString(name)
		freeName.Call(uintptr(unsafe.Pointer(name)))
	}
	if !net.get(11, unsafe.Pointer(&p.id)) {
		p.id = windows.GUID{}
	}
	return adapter, p
}

func connectedProfiles() map[windows.GUID]connectedProfile {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && err != syscall.Errno(1) {
		return nil
	}
	defer windows.CoUninitialize()
	clsid := windows.GUID{Data1: 0xdcb00c01, Data2: 0x570f, Data3: 0x4a9b, Data4: [8]byte{0x8d, 0x69, 0x19, 0x9f, 0xdb, 0xa5, 0x72, 0x3b}}
	iid := clsid
	iid.Data1 = 0xdcb00000
	create := windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	var manager, iter *nlmObject
	hr, _, _ := create.Call(uintptr(unsafe.Pointer(&clsid)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&manager)))
	if hr != 0 || manager == nil {
		return nil
	}
	defer manager.release()
	// INetworkListManager.GetNetworkConnections
	if !manager.get(9, unsafe.Pointer(&iter)) || iter == nil {
		return nil
	}
	defer iter.release()
	profiles := make(map[windows.GUID]connectedProfile)
	for {
		var c *nlmObject
		var count uint32
		// IEnumNetworkConnections.Next
		hr, _, _ := syscall.SyscallN(iter.methods[8], uintptr(unsafe.Pointer(iter)), 1, uintptr(unsafe.Pointer(&c)), uintptr(unsafe.Pointer(&count)))
		if hr == 1 && count == 0 { // S_FALSE, reached the end of enumeration
			break
		}
		if hr != 0 || count != 1 || c == nil {
			return nil // Never infer profile identity from a partial enumeration.
		}
		adapter, p := connectedNetwork(c)
		c.release()
		if prev, ok := profiles[adapter]; ok && prev.id != p.id {
			// More than one profile on the same adapter. Require interactive consent.
			p = connectedProfile{internet: p.internet || prev.internet}
		}
		profiles[adapter] = p
	}
	return profiles
}

func networkID(adapter, profile windows.GUID) string {
	if adapter == (windows.GUID{}) || profile == (windows.GUID{}) || adapter == profile {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(adapter.String()+profile.String())))
}

func adapterIP(s windows.SocketAddress) netip.Addr {
	ip, _ := netip.AddrFromSlice(s.IP())
	return ip.Unmap()
}

func gateway(a *windows.IpAdapterAddresses, ip netip.Addr, index int, prefix uint8) netip.Addr {
	for g := a.FirstGatewayAddress; g != nil; g = g.Next {
		addr := adapterIP(g.Address)
		if !addr.IsValid() || ip.Is4() != addr.Is4() || addr == ip || addr.IsLoopback() {
			continue
		}
		if addr.Is6() && addr.IsLinkLocalUnicast() {
			return addr.WithZone(strconv.Itoa(index))
		}
		if addr.IsGlobalUnicast() && netip.PrefixFrom(ip, int(prefix)).Contains(addr) {
			return addr
		}
	}
	return netip.Addr{}
}

func networkFor(a *windows.IpAdapterAddresses, adapter windows.GUID, p connectedProfile) network {
	name := windows.UTF16PtrToString(a.FriendlyName)
	if p.name != "" && p.name != name {
		name += " / " + p.name
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, name)
	n := network{Name: name, ID: networkID(adapter, p.id)}
	var temporary, static []router.Route
	for u := a.FirstUnicastAddress; u != nil; u = u.Next {
		ip := adapterIP(u.Address)
		if !ip.IsGlobalUnicast() || u.DadState != windows.IpDadStatePreferred {
			continue
		}
		index := int(a.IfIndex)
		if ip.Is6() {
			if !router.Public(ip) {
				continue
			}
			index = int(a.Ipv6IfIndex)
		}
		if index == 0 {
			continue
		}
		r := router.Route{Local: ip, Index: index, Gateway: gateway(a, ip, index, u.OnLinkPrefixLength)}
		switch {
		case ip.Is4() && u.PrefixOrigin == windows.IpPrefixOriginDhcp:
			n.V4 = append(n.V4, r)
		case ip.Is4():
			static = append(static, r)
		case u.Flags&2 != 0 || u.SuffixOrigin == windows.IpSuffixOriginRandom:
			temporary = append(temporary, r)
		default:
			n.V6 = append(n.V6, r)
		}
	}
	n.V6 = append(n.V6, temporary...)
	n.V4 = append(n.V4, static...)
	sort.SliceStable(n.V4, func(i, j int) bool { return n.V4[i].Gateway.IsValid() && !n.V4[j].Gateway.IsValid() })
	return n
}

func networks() ([]network, error) {
	profiles := connectedProfiles()
	var size uint32 = 15000
	for {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err == windows.ERROR_NO_DATA {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		var internet, routed, manual []network
		for a := first; a != nil; a = a.Next {
			if a.OperStatus != windows.IfOperStatusUp || a.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK {
				continue
			}
			id, _ := windows.GUIDFromString(windows.BytePtrToString(a.AdapterName))
			p := profiles[id]
			n := networkFor(a, id, p)
			if len(n.V4)+len(n.V6) == 0 {
				continue
			}
			switch {
			case p.internet:
				internet = append(internet, n)
			case a.FirstGatewayAddress != nil:
				routed = append(routed, n)
			default:
				manual = append(manual, n)
			}
		}
		runtime.KeepAlive(buf)
		return append(append(internet, routed...), manual...), nil
	}
}
