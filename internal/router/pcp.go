package router

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"
)

// Both RFC 6887 and RFC 6886 target the gateway's UDP port 5351.
// A connected socket filters replies by source address and port. Binding the
// client IP matters because both protocols use it as the mapping's target.
type udpGateway struct {
	local netip.Addr
	peer  netip.AddrPort
}

func (g udpGateway) query(ctx context.Context, packet []byte, matches func([]byte) bool) ([]byte, error) {
	if !g.local.IsValid() || g.local.IsUnspecified() || g.local.Is4In6() ||
		!g.peer.IsValid() || g.peer.Addr().IsUnspecified() || g.peer.Addr().IsMulticast() ||
		g.local.BitLen() != g.peer.Addr().BitLen() {
		return nil, errors.New("missing or incompatible gateway")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	dial := net.Dialer{LocalAddr: net.UDPAddrFromAddrPort(netip.AddrPortFrom(g.local, 0))}
	conn, err := dial.DialContext(ctx, "udp", g.peer.String())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	end, _ := ctx.Deadline()
	delay := 3 * time.Second // PCP's initial retransmission interval
	if packet[0] == 0 {      // NAT-PMP
		delay = 250 * time.Millisecond
	}
	var response [1101]byte
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		until := time.Now().Add(delay)
		if until.After(end) {
			until = end
		}
		if err := conn.SetDeadline(until); err != nil {
			return nil, err
		}
		if _, err := conn.Write(packet); err != nil {
			return nil, err
		}
		for {
			n, err := conn.Read(response[:])
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if e, ok := err.(net.Error); ok && e.Timeout() && until.Before(end) {
					break
				}
				return nil, err
			}
			if matches(response[:n]) {
				return response[:n], nil
			}
		}
		delay *= 2
	}
}

// PCP requests a temporary TCP MAP lease using the selected local address.
func PCP(ctx context.Context, r Route) (*Lease, error) {
	return (udpGateway{r.Local, netip.AddrPortFrom(r.Gateway, 5351)}).pcp(ctx)
}

func (g udpGateway) pcp(ctx context.Context) (*Lease, error) {
	if !g.local.IsValid() {
		return nil, errors.New("missing PCP client address")
	}
	// RFC 6887 §11. A random, per-mapping 96-bit nonce must be reused on
	// all renewals and deletion. IPv4 fields use IPv4-mapped IPv6 form.
	var packet [60]byte
	packet[0], packet[1], packet[36] = 2, 1, 6
	client := g.local.As16()
	copy(packet[8:24], client[:])
	rand.Read(packet[24:36])
	binary.BigEndian.PutUint16(packet[40:42], Port)
	binary.BigEndian.PutUint16(packet[42:44], Port)
	if g.local.Is4() {
		packet[54], packet[55] = 0xff, 0xff
	}
	match := func(b []byte) bool {
		// Version negotiation precedes the MAP length checks. NAT-PMP
		// gateways can send only the old protocol's 8-byte common header.
		if len(b) >= 4 && b[1] == 129 && b[3] == 1 {
			return true
		}
		if len(b) < 24 || len(b) > 1100 || len(b)%4 != 0 || b[1] != 129 || b[0] != 2 {
			return false
		}
		if len(b) < 60 {
			return b[3] != 0
		}
		return bytes.Equal(b[24:36], packet[24:36]) && b[36] == 6 && binary.BigEndian.Uint16(b[40:42]) == Port
	}
	mapPort := func(ctx context.Context, seconds uint32) (netip.AddrPort, uint32, error) {
		binary.BigEndian.PutUint32(packet[4:8], seconds)
		reply, err := g.query(ctx, packet[:], match)
		if err != nil {
			return netip.AddrPort{}, 0, err
		}
		if reply[3] == 1 {
			return netip.AddrPort{}, 0, errors.New("PCP version unsupported")
		}
		if reply[3] == 12 { // ADDRESS_MISMATCH
			return netip.AddrPort{}, 0, ErrUpstreamNAT
		}
		if reply[3] != 0 {
			return netip.AddrPort{}, 0, fmt.Errorf("PCP MAP refused (code %d)", reply[3])
		}
		// Suggest the actual endpoint on subsequent calls, including after
		// the server loses mapping state. It may have reassigned the port.
		copy(packet[42:60], reply[42:60])
		ip := netip.AddrFrom16([16]byte(reply[44:60])).Unmap()
		return netip.AddrPortFrom(ip, binary.BigEndian.Uint16(reply[42:44])), binary.BigEndian.Uint32(reply[4:8]), nil
	}
	return g.acquire(ctx, mapPort)
}

// The owner serializes renewals and cleanup. A reassigned endpoint invalidates
// the printed URL and certificate. Retire it instead of silently changing links.
func (g udpGateway) acquire(ctx context.Context, mapPort func(context.Context, uint32) (netip.AddrPort, uint32, error)) (*Lease, error) {
	lease := new(Lease)
	active := false
	lease.Remove = func(ctx context.Context) error {
		if !active {
			return nil
		}
		_, seconds, err := mapPort(ctx, 0)
		if err != nil {
			return err
		}
		if seconds != 0 {
			// RFC 6887 §15 allows recent TCP traffic to delay removal.
			return fmt.Errorf("gateway retained the mapping for %s", time.Duration(seconds)*time.Second)
		}
		active = false
		return nil
	}
	lease.Renew = func(ctx context.Context) (time.Duration, error) {
		if lease.External.IsValid() && !active {
			return 0, ErrEndpointChanged
		}
		endpoint, seconds, err := mapPort(ctx, uint32(Lifetime/time.Second))
		if err != nil {
			return 0, err
		}
		if seconds == ^uint32(0) {
			// RFC 6887 §11.3 permits reporting an existing static mapping.
			// Never take ownership of or attempt to remove one.
			active = false
			return 0, errors.New("gateway reports a static mapping")
		}
		if seconds == 0 {
			return 0, errors.New("gateway granted no lease")
		}
		active = true
		switch {
		case time.Duration(seconds)*time.Second > 2*time.Hour:
			err = errors.New("router granted a lease longer than two hours")
		case lease.External.IsValid() && lease.External != endpoint:
			err = ErrEndpointChanged
		case endpoint.Port() == 0 || endpoint.Addr().BitLen() != g.local.BitLen():
			err = errors.New("gateway returned an invalid endpoint")
		case !Public(endpoint.Addr()):
			err = ErrUpstreamNAT
		}
		if err != nil {
			return 0, errors.Join(err, lease.Remove(ctx))
		}
		if !lease.External.IsValid() {
			lease.External = endpoint
		}
		return time.Duration(seconds) * time.Second, nil
	}
	var err error
	lease.Lifetime, err = lease.Renew(ctx)
	if err != nil {
		if active {
			return &Lease{Remove: lease.Remove}, err
		}
		return nil, err
	}
	return lease, nil
}
