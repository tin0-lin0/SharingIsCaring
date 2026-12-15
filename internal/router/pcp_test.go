package router

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

// Only bind and send packets to an ephemeral loopback port. Public addresses
// in these tests exist exclusively as data in simulated gateway responses.
func simulatedUDP(t *testing.T, host string, count int, respond func(int, []byte) [][]byte) udpGateway {
	t.Helper()
	ip := netip.MustParseAddr(host)
	if !ip.IsLoopback() {
		t.Fatal("gateway must be loopback")
	}
	conn, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 0)))
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan int, 1)
	go func() {
		var n int
		defer func() { finished <- n }()
		for {
			var buf [1200]byte
			size, from, err := conn.ReadFromUDPAddrPort(buf[:])
			if err != nil {
				return
			}
			n++
			if from.Addr() != ip || n > count {
				t.Errorf("unexpected UDP request %d from %s", n, from)
				return
			}
			for _, reply := range respond(n, buf[:size]) {
				if _, err := conn.WriteToUDPAddrPort(reply, from); err != nil {
					return
				}
			}
		}
	}()
	t.Cleanup(func() {
		conn.Close()
		if got := <-finished; got != count {
			t.Errorf("got %d datagrams, expected %d", got, count)
		}
	})
	return udpGateway{ip, conn.LocalAddr().(*net.UDPAddr).AddrPort()}
}

func pcpResponse(request []byte, external netip.Addr, port uint16, seconds uint32) []byte {
	b := bytes.Clone(request)
	b[1] = 129
	binary.BigEndian.PutUint32(b[4:8], seconds)
	clear(b[8:24])
	binary.BigEndian.PutUint16(b[42:44], port)
	a := external.As16()
	copy(b[44:], a[:])
	return b
}

func TestPCPLease(t *testing.T) {
	for _, pair := range [][2]string{{"127.0.0.1", "8.8.8.8"}, {"::1", "2606:4700:4700::1111"}} {
		t.Run(pair[0], func(t *testing.T) {
			local := netip.MustParseAddr(pair[0])
			outside := netip.MustParseAddr(pair[1])
			var nonce [12]byte
			g := simulatedUDP(t, pair[0], 3, func(n int, b []byte) [][]byte {
				if len(b) != 60 || b[0] != 2 || b[1] != 1 || b[36] != 6 || binary.BigEndian.Uint16(b[40:42]) != Port || [16]byte(b[8:24]) != local.As16() {
					t.Errorf("unexpected PCP request %x", b)
					return nil
				}
				if n == 1 {
					nonce = [12]byte(b[24:36])
					if nonce == [12]byte{} || binary.BigEndian.Uint16(b[42:44]) != Port {
						t.Error("bad initial nonce or suggested port")
					}
					suggested := netip.AddrFrom16([16]byte(b[44:60])).Unmap()
					if !suggested.IsUnspecified() || suggested.BitLen() != local.BitLen() {
						t.Errorf("bad initial address %s", suggested)
					}
				} else if [12]byte(b[24:36]) != nonce || [16]byte(b[44:60]) != outside.As16() || binary.BigEndian.Uint16(b[42:44]) != 50000 {
					t.Error("failed to reuse PCP nonce or endpoint")
				}
				if n == 3 {
					if binary.BigEndian.Uint32(b[4:8]) != 0 {
						t.Error("expected delete")
					}
					return [][]byte{pcpResponse(b, outside, 50000, 0)}
				}
				if binary.BigEndian.Uint32(b[4:8]) != uint32(Lifetime/time.Second) {
					t.Error("unexpected requested duration")
				}
				valid := pcpResponse(b, outside, 50000, uint32(n*90))
				badNonce := bytes.Clone(valid)
				badNonce[24] ^= 1
				badNonce[42] ^= 1
				badPort := bytes.Clone(valid)
				badPort[40] ^= 1
				badPort[42] ^= 1
				return [][]byte{{2, 129}, badNonce, badPort, valid}
			})
			lease, err := g.pcp(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if lease.Lifetime != 90*time.Second || lease.External != netip.AddrPortFrom(outside, 50000) {
				t.Fatal("ignored negotiated values")
			}
			if got, err := lease.Renew(t.Context()); err != nil || got != 180*time.Second {
				t.Fatal(got, err)
			}
			if err := lease.Remove(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := lease.Remove(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPCPFailures(t *testing.T) {
	for _, mode := range []string{"NAT-PMP downgrade", "static", "denied", "zero lifetime", "double NAT", "changed port", "excessive lifetime"} {
		t.Run(mode, func(t *testing.T) {
			want := 1
			if mode == "double NAT" || mode == "excessive lifetime" {
				want = 2
			}
			if mode == "changed port" {
				want = 3
			}
			g := simulatedUDP(t, "127.0.0.1", want, func(n int, b []byte) [][]byte {
				ext := netip.MustParseAddr("8.8.4.4")
				if mode == "double NAT" {
					ext = netip.MustParseAddr("100.64.0.1")
				}
				if n == want && n > 1 {
					if binary.BigEndian.Uint32(b[4:8]) != 0 {
						t.Error("missing deletion")
					}
					return [][]byte{pcpResponse(b, ext, 0, 0)}
				}
				reply := pcpResponse(b, ext, Port, 600)
				switch mode {
				case "NAT-PMP downgrade":
					reply = []byte{0, 129, 0, 1, 0, 0, 0, 0}
				case "static":
					binary.BigEndian.PutUint32(reply[4:8], ^uint32(0))
				case "denied":
					reply[3] = 2
				case "zero lifetime":
					binary.BigEndian.PutUint32(reply[4:8], 0)
				case "excessive lifetime":
					binary.BigEndian.PutUint32(reply[4:8], 7201)
				case "changed port":
					if n == 2 {
						reply[43] ^= 1
					}
				}
				return [][]byte{reply}
			})
			lease, err := g.pcp(t.Context())
			if mode == "changed port" {
				if err != nil {
					t.Fatal(err)
				}
				_, err = lease.Renew(t.Context())
				if !errors.Is(err, ErrEndpointChanged) {
					t.Fatal(err)
				}
			} else if err == nil || lease != nil {
				t.Fatal("unexpected lease")
			}
			if mode == "double NAT" && !errors.Is(err, ErrUpstreamNAT) {
				t.Fatal(err)
			}
		})
	}
}

func TestPCPInterrupt(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	g := simulatedUDP(t, "127.0.0.1", 1, func(int, []byte) [][]byte { cancel(); return nil })
	if _, err := g.pcp(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
