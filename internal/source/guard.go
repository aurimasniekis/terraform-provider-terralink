package source

import (
	"fmt"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"time"
)

// redirectGuard stops a schema source on a public address from redirecting
// the fetch to a non-public one (loopback, private, link-local such as
// cloud metadata endpoints, CGNAT, unspecified). It checks the address
// actually dialled, so DNS rebinding cannot bypass it. Sources configured
// directly on internal addresses are unaffected: only redirects are
// restricted, and only when the origin was public.
//
// Behind an HTTP proxy the dialled address is the proxy's, so the guard
// cannot tell where requests go; the proxy's own policy applies.
type redirectGuard struct {
	mu           sync.Mutex
	redirected   bool
	originSeen   bool
	originPublic bool
}

// isPublic classifies addresses; a variable so tests can treat loopback
// listeners as public.
var isPublic = func(a netip.Addr) bool {
	a = a.Unmap()
	switch {
	case !a.IsValid(), a.IsLoopback(), a.IsPrivate(), a.IsLinkLocalUnicast(), a.IsLinkLocalMulticast(),
		a.IsInterfaceLocalMulticast(), a.IsMulticast(), a.IsUnspecified():
		return false
	case a.Is4() && cgnat.Contains(a):
		return false
	}
	return true
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func (g *redirectGuard) markRedirect() {
	g.mu.Lock()
	g.redirected = true
	g.mu.Unlock()
}

func (g *redirectGuard) control(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("unexpected dial address %q", address)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.redirected {
		if !g.originSeen {
			g.originSeen, g.originPublic = true, isPublic(addr)
		}
		return nil
	}
	if g.originPublic && !isPublic(addr) {
		return fmt.Errorf("refusing a redirect from a public schema source to the non-public address %s", addr)
	}
	return nil
}

func (g *redirectGuard) dialer() *net.Dialer {
	return &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: g.control}
}
