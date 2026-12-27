package main

import (
	"net/netip"
	"testing"

	"github.com/numachang/nuro-f660actl/router"
)

func TestRanges(t *testing.T) {
	var ips []netip.Addr
	for _, s := range []string{"192.0.2.4", "192.0.2.5", "192.0.2.6", "192.0.2.9", "192.0.2.20", "192.0.2.21"} {
		ips = append(ips, netip.MustParseAddr(s))
	}
	if got, want := ranges(ips), "192.0.2.4 - 192.0.2.6, 192.0.2.9, 192.0.2.20 - 192.0.2.21"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLinkState(t *testing.T) {
	for l, want := range map[router.Link]string{
		{}: "DOWN", {Up: true}: "up for 0m", {Up: true, Online: 3599}: "up for 59m",
		{Up: true, Online: 3660}: "up for 1h 1m", {Up: true, Online: 90061}: "up for 1d 1h",
	} {
		if got := linkState(l); got != want {
			t.Errorf("%+v: got %q, want %q", l, got, want)
		}
	}
}

func TestPrintable(t *testing.T) {
	if got, want := printable("書斎\x1b[31m"), "書斎?[31m"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
