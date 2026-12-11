package notify

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"
	"time"
)

var (
	cgnat       = netip.MustParsePrefix("100.64.0.0/10")
	metadataIPs = []netip.Addr{
		netip.MustParseAddr("100.100.100.200"), // Alibaba Cloud
		netip.MustParseAddr("192.0.0.192"),     // Oracle Cloud
		netip.MustParseAddr("fd00:ec2::254"),   // AWS IPv6
	}
	reserved = netip.MustParsePrefix("240.0.0.0/4")
	thisNet  = netip.MustParsePrefix("0.0.0.0/8")
)

// forbidden explains why ip may not be dialed, or returns "". Loopback,
// link-local (which holds the 169.254.169.254 metadata service), multicast,
// unspecified and reserved addresses are always refused. Private ranges are
// refused unless allowPrivate, which an admin sets per channel on purpose.
func forbidden(ip net.IP, allowPrivate bool) string {
	return forbiddenWith(ip, allowPrivate, false)
}

func forbiddenWith(ip net.IP, allowPrivate, allowLoopback bool) string {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return "invalid address"
	}
	a = a.Unmap()
	switch {
	case a.IsLoopback():
		if allowLoopback {
			return ""
		}
		return "loopback"
	case a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast():
		return "link-local or cloud metadata"
	case a.IsUnspecified() || a.IsMulticast() || thisNet.Contains(a) || reserved.Contains(a):
		return "unspecified, multicast or reserved"
	}
	for _, m := range metadataIPs {
		if a == m {
			return "cloud metadata"
		}
	}
	if !allowPrivate && (a.IsPrivate() || cgnat.Contains(a)) {
		return "private network; enable \"Allow private network\" on the channel if this is intended"
	}
	return ""
}

var errBlocked = errors.New("destination not allowed")

// dialer returns a net.Dialer that checks every address it is about to connect
// to, after DNS resolution, so a name that resolves to a forbidden address (or
// changes its answer between checks) cannot reach it, and neither can a redirect.
func dialer(allowPrivate, allowLoopback bool) *net.Dialer {
	return &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return errBlocked
			}
			if reason := forbiddenWith(net.ParseIP(host), allowPrivate, allowLoopback); reason != "" {
				return fmt.Errorf("%w: %s", errBlocked, reason)
			}
			return nil
		},
	}
}

func dialContext(allowPrivate, allowLoopback bool) func(context.Context, string, string) (net.Conn, error) {
	return dialer(allowPrivate, allowLoopback).DialContext
}
