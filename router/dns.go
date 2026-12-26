package router

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
)

const dhcp6Page = "net_v6_dhcp_dynamic_t.gch"

var dhcp6Settings = []string{
	"ViewName", "LandViewName", "ServerEnable", "DnsRefreshTime", "Prefer", "ConflictAddrHoldingTime", "DomainName",
	"ETHIfNum", "USBIfNum", "WLANIfNum", "Enable", "BasicIPAddr", "SubMask", "AddressingType", "IPv6Addr", "IPv6PrefLen",
	"IPv6DNSConfigType",
}

// DNSMode says which DNS servers the router tells devices to use.
type DNSMode string

const (
	// DNSRouter is the router itself, which knows the names of the devices at
	// home. For IPv6 the router then names no server at all, so devices ask it
	// over IPv4.
	DNSRouter      DNSMode = "router"
	DNSService     DNSMode = "service"     // the servers on the router's DNS service page
	DNSPassthrough DNSMode = "passthrough" // the provider's servers
	DNSManual      DNSMode = "manual"      // servers typed in on the DHCP page
)

// DNS is what the router tells devices about DNS.
type DNS struct {
	IPv4    DNSMode      `json:"ipv4"`
	IPv6    DNSMode      `json:"ipv6"`
	Manual  []netip.Addr `json:"manual,omitempty"` // only with DNSManual
	Service []netip.Addr `json:"service"`          // the servers behind DNSService
}

// DNS reads which DNS servers devices are told to use.
func (c *Client) DNS(ctx context.Context) (*DNS, error) {
	page4, err := c.Page(ctx, leasesPage)
	if err != nil {
		return nil, err
	}
	page6, err := c.Page(ctx, dhcp6Page)
	if err != nil {
		return nil, err
	}
	return parseDNS(pageValues(page4), pageValues(page6))
}

func parseDNS(v4, v6 map[string]string) (*DNS, error) {
	d := &DNS{}
	switch v4["DnsServerSource"] + "/" + v4["ISPDnsServerSource"] {
	case "1/0", "1/1":
		d.IPv4 = DNSService
	case "1/2":
		d.IPv4 = DNSPassthrough
	default:
		if v4["DnsServerSource"] != "0" {
			return nil, errors.New("the page has no DNS setting for IPv4; the firmware may differ")
		}
		d.IPv4 = DNSManual
		if d.Manual = addrs(v4, "DNSServer"); len(d.Manual) == 1 && d.Manual[0].String() == v4["BasicIPAddr"] {
			d.IPv4, d.Manual = DNSRouter, nil
		}
	}
	switch v6["IPv6DNSConfigType"] {
	case "0", "1":
		d.IPv6 = DNSService
	case "2":
		d.IPv6 = DNSRouter
	case "3":
		d.IPv6 = DNSPassthrough
	default:
		return nil, errors.New("the page has no DNS setting for IPv6; the firmware may differ")
	}
	d.Service = append(addrs(v6, "SerIPAddress"), addrs(v6, "SerIPv6Address")...)
	return d, nil
}

func addrs(v map[string]string, name string) []netip.Addr {
	var out []netip.Addr
	for i := range 5 {
		if ip, err := netip.ParseAddr(v[fmt.Sprint(name, i+1)]); err == nil && !ip.IsUnspecified() {
			out = append(out, ip)
		}
	}
	return out
}

// SetDNS changes which DNS servers the router tells devices to use, first for
// IPv4 and then for IPv6. want.Service is not changed. Devices notice when
// they renew their address.
func (c *Client) SetDNS(ctx context.Context, want *DNS) error {
	type6, ok := map[DNSMode]string{DNSService: "1", DNSRouter: "2", DNSPassthrough: "3"}[want.IPv6]
	if !ok {
		return fmt.Errorf("%q does not work for IPv6", want.IPv6)
	}
	now, err := c.DNS(ctx) // also makes sure that both pages are as expected
	if err != nil {
		return err
	}
	if now.IPv4 != want.IPv4 || want.IPv4 == DNSManual {
		if err := c.setLAN(ctx, func(d *DHCP, v map[string]string) error { return dns4(v, want, d.Router.Addr()) }); err != nil {
			return fmt.Errorf("IPv4: %w", err)
		}
	}
	if now.IPv6 != want.IPv6 {
		if err := c.setDNS6(ctx, type6); err != nil {
			return fmt.Errorf("IPv6 failed, IPv4 is already set: %w", err)
		}
	}
	return nil
}

func dns4(v map[string]string, want *DNS, self netip.Addr) error {
	servers := want.Manual
	switch want.IPv4 {
	case DNSService:
		v["DnsServerSource"], v["ISPDnsServerSource"] = "1", "1"
		return nil
	case DNSPassthrough:
		v["DnsServerSource"], v["ISPDnsServerSource"] = "1", "2"
		return nil
	case DNSRouter:
		servers = []netip.Addr{self}
	case DNSManual:
	default:
		return fmt.Errorf("%q does not work for IPv4", want.IPv4)
	}
	if len(servers) < 1 || len(servers) > 3 {
		return fmt.Errorf("the router takes 1 to 3 DNS servers, not %d", len(servers))
	}
	v["DnsServerSource"] = "0"
	for i := range 3 {
		s := "0.0.0.0"
		if i < len(servers) {
			if s = servers[i].String(); !servers[i].Is4() {
				return fmt.Errorf("%s is not an IPv4 address", s)
			}
		}
		v[fmt.Sprint("DNSServer", i+1)] = s
	}
	return nil
}

func (c *Client) setDNS6(ctx context.Context, value string) error {
	page, err := c.Page(ctx, dhcp6Page)
	if err != nil {
		return err
	}
	want, form := pageValues(page), map[string]string{}
	want["IPv6DNSConfigType"] = value
	for _, name := range dhcp6Settings {
		form[name] = "NULL"
	}
	for _, name := range []string{"IPv6Addr", "IPv6PrefLen", "ServerEnable", "DnsRefreshTime", "IPv6DNSConfigType"} {
		if want[name] == "" {
			return fmt.Errorf("the page has no value for %s; the firmware may differ", name)
		}
		form[name] = want[name]
	}
	addApply(form, c.base.Hostname())
	_, sendErr := c.submit(ctx, dhcp6Page, page, form)
	if errors.Is(sendErr, ErrNotLoggedIn) {
		return sendErr
	}
	page, err = c.Page(ctx, dhcp6Page)
	if err != nil {
		return errors.Join(sendErr, fmt.Errorf("sent, but reading the result failed: %w", err))
	}
	got := pageValues(page)
	for _, name := range dhcp6Settings {
		if got[name] != want[name] {
			return errors.Join(sendErr, fmt.Errorf("sent, but %s is %q and not %q", name, got[name], want[name]))
		}
	}
	return nil
}
