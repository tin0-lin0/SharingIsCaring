// Package router requests TCP mappings from a selected gateway.
package router

import (
	"context"
	"errors"
	"net/netip"
	"time"
)

const Port uint16 = 38471
const Lifetime = 10 * time.Minute

var ErrUpstreamNAT = errors.New("router reports a non-public address (possible double NAT or carrier-grade NAT)")
var ErrEndpointChanged = errors.New("gateway mapping changed, restart sharing to obtain a new link")
var ErrPermanentOnly = errors.New("UPnP 725: router only accepts permanent port mappings")
var ErrCleanup = errors.New("could not verify router cleanup. Check the router's TCP 38471 mapping")

// Route pairs an interface address with its same-family default gateway.
// Link-local IPv6 gateways carry the interface zone.
type Route struct {
	Local, Gateway netip.Addr
	Index          int
}

// On a failed acquisition a non-nil Lease exposes only Remove, for a fresh
// cleanup attempt after the caller rechecks the network identity.
// Lease methods are serialized by the owner. Renew must not silently change
// the public endpoint used in the share link and certificate.
type Lease struct {
	External  netip.AddrPort
	Permanent bool // No expiry. Renew verifies the existing rule without recreating it.
	Lifetime  time.Duration
	Renew     func(context.Context) (time.Duration, error)
	Remove    func(context.Context) error
}

var nonPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("3fff::/20"),
}

func Public(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is4In6() || ip.Zone() != "" {
		return false
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, block := range nonPublic {
		if block.Contains(ip) {
			return false
		}
	}
	return true
}
