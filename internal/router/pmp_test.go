package router

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/netip"
	"testing"
	"time"
)

func TestNATPMPLease(t *testing.T) {
	g := simulatedUDP(t, "127.0.0.1", 5, func(n int, b []byte) [][]byte {
		if n == 1 || n == 3 {
			if !bytes.Equal(b, []byte{0, 0}) {
				t.Errorf("expected address lookup, got %x", b)
			}
			return [][]byte{{0, 128, 0, 0, 0, 0, 0, 1, 8, 8, 8, 8}}
		}
		if len(b) != 12 || b[0] != 0 || b[1] != 2 || binary.BigEndian.Uint16(b[4:6]) != Port {
			t.Errorf("unexpected request %x", b)
			return nil
		}
		reply := make([]byte, 16)
		reply[1] = 130
		binary.BigEndian.PutUint16(reply[8:10], Port)
		if n == 5 {
			if !bytes.Equal(b[6:], make([]byte, 6)) {
				t.Errorf("unsafe delete %x", b)
			}
			return [][]byte{reply}
		}
		expected := Port
		if n == 4 {
			expected = 50001
		}
		if binary.BigEndian.Uint16(b[6:8]) != expected || binary.BigEndian.Uint32(b[8:]) != uint32(Lifetime/time.Second) {
			t.Errorf("unexpected requested endpoint or lifetime %x", b)
		}
		binary.BigEndian.PutUint16(reply[10:12], 50001)
		binary.BigEndian.PutUint32(reply[12:], uint32(100*n))
		bad := bytes.Clone(reply)
		bad[8] ^= 1
		bad[10] ^= 1
		return [][]byte{{0, 130}, bad, reply}
	})
	lease, err := g.pmp(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if lease.External != netip.MustParseAddrPort("8.8.8.8:50001") || lease.Lifetime != 200*time.Second {
		t.Fatal("wrong external endpoint or lifetime")
	}
	if d, err := lease.Renew(t.Context()); err != nil || d != 400*time.Second {
		t.Fatal(d, err)
	}
	if err := lease.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestNATPMPFailures(t *testing.T) {
	if _, err := PMP(t.Context(), Route{Local: netip.IPv6Loopback()}); err == nil {
		t.Fatal("accepted IPv6")
	}
	for _, mode := range []string{"double NAT", "denied", "renumbered"} {
		t.Run(mode, func(t *testing.T) {
			want := 1
			if mode == "denied" {
				want = 2
			}
			if mode == "renumbered" {
				want = 4
			}
			g := simulatedUDP(t, "127.0.0.1", want, func(n int, b []byte) [][]byte {
				switch n {
				case 1:
					if mode == "double NAT" {
						return [][]byte{{0, 128, 0, 0, 0, 0, 0, 0, 192, 168, 0, 1}}
					}
					return [][]byte{{0, 128, 0, 0, 0, 0, 0, 0, 8, 8, 8, 8}}
				case 2:
					if mode == "denied" {
						return [][]byte{{0, 130, 0, 2, 0, 0, 0, 0}}
					}
					return [][]byte{append([]byte{0, 130, 0, 0, 0, 0, 0, 0}, b[4:]...)}
				case 3:
					return [][]byte{{0, 128, 0, 0, 0, 0, 0, 0, 8, 8, 4, 4}}
				default:
					if binary.BigEndian.Uint32(b[8:]) != 0 {
						t.Error("expected mapping cleanup")
					}
					return [][]byte{append([]byte{0, 130, 0, 0, 0, 0, 0, 0}, b[4:]...)}
				}
			})
			lease, err := g.pmp(t.Context())
			if mode == "renumbered" {
				if err != nil {
					t.Fatal(err)
				}
				if _, err := lease.Renew(t.Context()); !errors.Is(err, ErrEndpointChanged) {
					t.Fatal(err)
				}
				if err := lease.Remove(t.Context()); err != nil {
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
