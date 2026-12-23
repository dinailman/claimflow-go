// Package ratelimit limits how often one client may do something.
package ratelimit

import (
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"time"
)

// SetRetryAfter tells a refused client how long to wait, in whole seconds rounded up, so
// that a client that waits that long is let in.
func SetRetryAfter(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
}

// ClientKey identifies who sent a request, for counting against a limit.
//
// proxyHeader names a header in which the proxy in front of the service puts the client's
// address, replacing anything the client sent. X-Forwarded-For does not qualify: proxies
// append to it, so a client can write its own entries. Leave proxyHeader empty when no
// proxy is in front, because then a client could set any header itself.
//
// Without exactly one readable address in the header, the key is the connection's own
// address. Behind a proxy that puts such requests under one shared limit, which is
// stricter, never looser.
func ClientKey(r *http.Request, proxyHeader string) string {
	if proxyHeader != "" {
		if values := r.Header.Values(proxyHeader); len(values) == 1 {
			if addr, err := netip.ParseAddr(values[0]); err == nil {
				return network(addr)
			}
		}
	}
	if conn, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		return network(conn.Addr())
	}
	return r.RemoteAddr
}

// network groups IPv6 addresses by /64, because one customer is given at least that many
// and could otherwise use a new address for every request.
func network(addr netip.Addr) string {
	addr = addr.Unmap().WithZone("")
	if addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr, 64).Masked().String()
}
