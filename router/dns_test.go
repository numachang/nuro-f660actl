package router

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

// dnsRouter adds the IPv6 page to bindRouter.
type dnsRouter struct {
	bindRouter
	v6      map[string]string
	ignore6 bool
}

func (d *dnsRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("nextpage") != dhcp6Page {
		d.bindRouter.ServeHTTP(w, r)
		return
	}
	if r.Method == http.MethodPost && r.PostFormValue("IF_ACTION") == "apply" && r.PostFormValue("_SESSION_TOKEN") == "42" && !d.ignore6 {
		for _, name := range dhcp6Settings {
			if v := r.PostFormValue(name); v != "NULL" {
				d.v6[name] = v
			}
		}
	}
	fmt.Fprint(w, "<FORM NAME=fSubmit ID=fSubmit METHOD='POST' action=>\n")
	for name, v := range d.v6 {
		fmt.Fprint(w, field(name, v))
	}
	fmt.Fprint(w, field("IF_ACTION", ""), field("IP_Protocol", ""), field("IP_URL_IP", ""), "</FORM>\n<script>var session_token = \"42\";</script>")
}

func newDNSRouter(t *testing.T) (*dnsRouter, *Client) {
	t.Helper()
	d := &dnsRouter{v6: map[string]string{}}
	d.lan = lanDefaults()
	d.lan["DNSServer1"], d.lan["DNSServer2"], d.lan["DNSServer3"] = "192.0.2.1", "0.0.0.0", "0.0.0.0"
	for _, name := range dhcp6Settings {
		d.v6[name] = "keep-" + name
	}
	d.v6["IPv6DNSConfigType"] = "1"
	d.v6["SerIPAddress1"], d.v6["SerIPAddress2"], d.v6["SerIPv6Address1"], d.v6["SerIPv6Address2"] = "198.51.100.9", "0.0.0.0", "2001:db8::9", "::"
	s := httptest.NewServer(d)
	t.Cleanup(s.Close)
	c, err := New(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	return d, c
}

func TestDNS(t *testing.T) {
	ctx := context.Background()
	d, c := newDNSRouter(t)
	lan, v6 := maps.Clone(d.lan), maps.Clone(d.v6)
	first, err := c.DNS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(*first), "{service service [] [198.51.100.9 2001:db8::9]}"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	manual := []netip.Addr{netip.MustParseAddr("198.51.100.2"), netip.MustParseAddr("198.51.100.5")}
	for _, want := range []*DNS{
		{IPv4: DNSRouter, IPv6: DNSRouter},
		{IPv4: DNSPassthrough, IPv6: DNSPassthrough},
		{IPv4: DNSManual, IPv6: DNSRouter, Manual: manual},
		{IPv4: DNSManual, IPv6: DNSRouter, Manual: manual[:1]},
		first,
	} {
		if err := c.SetDNS(ctx, want); err != nil {
			t.Fatalf("%v: %v", want, err)
		}
		got, err := c.DNS(ctx)
		if err != nil || got.IPv4 != want.IPv4 || got.IPv6 != want.IPv6 || !slices.Equal(got.Manual, want.Manual) {
			t.Fatalf("got %+v, %v, want %+v", got, err, want)
		}
	}
	// Going back leaves every other setting as it was.
	for _, x := range [][2]map[string]string{{lan, d.lan}, {v6, d.v6}} {
		for name, want := range x[0] {
			if got := x[1][name]; !strings.HasPrefix(name, "DNSServer") && got != want {
				t.Errorf("%s: got %q, want %q", name, got, want)
			}
		}
	}
}

func TestSetDNSFailures(t *testing.T) {
	ctx := context.Background()
	d, c := newDNSRouter(t)
	for _, bad := range []*DNS{{}, {IPv4: DNSRouter, IPv6: DNSManual}, {IPv4: DNSManual, IPv6: DNSRouter}} {
		if err := c.SetDNS(ctx, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if d.changes != 0 {
		t.Fatalf("sent %d changes for bad settings", d.changes)
	}
	d.ignore6 = true
	if err := c.SetDNS(ctx, &DNS{IPv4: DNSRouter, IPv6: DNSRouter}); err == nil || !strings.Contains(err.Error(), "IPv4 is already set") {
		t.Fatalf("got %v", err)
	}
}
