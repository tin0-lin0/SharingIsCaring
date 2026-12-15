package router

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
)

// PMP implements RFC 6886. It is IPv4-only and has no mapping nonce. Scope
// every request to the bound source address, TCP, and this one internal port.
func PMP(ctx context.Context, r Route) (*Lease, error) {
	return (udpGateway{r.Local, netip.AddrPortFrom(r.Gateway, 5351)}).pmp(ctx)
}

func (g udpGateway) pmp(ctx context.Context) (*Lease, error) {
	if !g.local.Is4() {
		return nil, errors.New("NAT-PMP requires IPv4")
	}
	var external netip.Addr
	suggested := Port
	return g.acquire(ctx, func(ctx context.Context, seconds uint32) (netip.AddrPort, uint32, error) {
		if seconds > 0 {
			// NAT-PMP reports the WAN address separately. Check it before
			// opening a port, and re-check on renewal in case of renumbering.
			address, err := g.pmpQuery(ctx, []byte{0, 0})
			if err != nil {
				return netip.AddrPort{}, 0, err
			}
			ip := netip.AddrFrom4([4]byte(address[8:12]))
			if external.IsValid() && ip != external {
				return netip.AddrPort{}, 0, ErrEndpointChanged
			}
			if !Public(ip) {
				return netip.AddrPort{}, 0, ErrUpstreamNAT
			}
			external = ip
		}
		var request [12]byte
		request[1] = 2 // TCP
		binary.BigEndian.PutUint16(request[4:6], Port)
		// Per §3.4, deletion sets only the suggested external port and
		// lifetime to zero. Zeroing the internal port would delete all leases.
		if seconds > 0 {
			binary.BigEndian.PutUint16(request[6:8], suggested)
		}
		binary.BigEndian.PutUint32(request[8:], seconds)
		reply, err := g.pmpQuery(ctx, request[:])
		if err != nil {
			return netip.AddrPort{}, 0, err
		}
		suggested = binary.BigEndian.Uint16(reply[10:12])
		return netip.AddrPortFrom(external, suggested), binary.BigEndian.Uint32(reply[12:16]), nil
	})
}

func (g udpGateway) pmpQuery(ctx context.Context, request []byte) ([]byte, error) {
	reply, err := g.query(ctx, request, func(b []byte) bool {
		if len(b) < 8 || b[0] != 0 || b[1] != 128|request[1] {
			return false
		}
		if binary.BigEndian.Uint16(b[2:4]) != 0 {
			return true
		}
		if request[1] == 0 {
			return len(b) == 12
		}
		return len(b) == 16 && binary.BigEndian.Uint16(b[8:10]) == Port
	})
	if err != nil {
		return nil, err
	}
	if code := binary.BigEndian.Uint16(reply[2:4]); code != 0 {
		return nil, fmt.Errorf("NAT-PMP request refused (code %d)", code)
	}
	return reply, nil
}
