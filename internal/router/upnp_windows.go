package router

import (
	"net"

	"golang.org/x/sys/windows"
)

// SSDP retries must stay on the approved LAN, including on multi-homed
// machines. The sender needs an egress interface, not group membership.
func selectMulticastInterface(sock *net.UDPConn, r Route) error {
	raw, err := sock.SyscallConn()
	if err != nil {
		return err
	}
	var sockErr error
	err = raw.Control(func(fd uintptr) {
		h := windows.Handle(fd)
		if r.Local.Is4() {
			sockErr = windows.SetsockoptInet4Addr(h, windows.IPPROTO_IP, windows.IP_MULTICAST_IF, r.Local.As4())
			if sockErr == nil {
				sockErr = windows.SetsockoptInt(h, windows.IPPROTO_IP, windows.IP_MULTICAST_TTL, 1)
			}
		} else {
			sockErr = windows.SetsockoptInt(h, windows.IPPROTO_IPV6, windows.IPV6_MULTICAST_IF, r.Index)
			if sockErr == nil {
				sockErr = windows.SetsockoptInt(h, windows.IPPROTO_IPV6, windows.IPV6_MULTICAST_HOPS, 1)
			}
		}
	})
	if err != nil {
		return err
	}
	return sockErr
}
