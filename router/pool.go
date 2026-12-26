package router

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
)

// The DHCP page sends the whole LAN setup in one form, the router's own
// address included. These are all of its settings.
var lanSettings = []string{
	"ViewName", "LANDViewName", "Configurable", "ServerEnable", "RelayEnable", "PoolName", "MinAddress", "MaxAddress",
	"ReservedAddresses", "SubnetMask", "DNSServer1", "DNSServer2", "DNSServer3", "DomainName", "IPRouters", "LeaseTime",
	"UseAllocatedWAN", "AssociatedConnection", "PassthroughLease", "PassthroughCSP_MACAddress", "AllowedCSP_MACAddresses",
	"DHCPConditionalServing", "DnsServerSource", "ISPDnsServerSource",
	"ETHIfNum", "USBIfNum", "WLANIfNum", "Enable", "BasicIPAddr", "SubMask", "AddressingType",
	"SecEnable", "SecIPAddr", "SecNetMask",
}

// CheckPool reports why start - end must not become the address pool.
func CheckPool(start, end netip.Addr, dhcp *DHCP) error {
	network := dhcp.Router.Masked()
	for _, ip := range []netip.Addr{start, end} {
		if !network.Contains(ip) || ip == network.Addr() || ip == broadcast(network) {
			return fmt.Errorf("%s is not a usable address in the router's network %s", ip, network)
		}
	}
	if end.Less(start) {
		return fmt.Errorf("the pool cannot end (%s) before it starts (%s)", end, start)
	}
	if r := dhcp.Router.Addr(); !r.Less(start) && !end.Less(r) {
		return fmt.Errorf("the pool must not contain the router itself, %s", r)
	}
	if start == dhcp.PoolStart && end == dhcp.PoolEnd {
		return errors.New("the pool is already set to that")
	}
	return nil
}

// SetPool changes which addresses the router hands out on its own. It sends
// every other setting back unchanged and then compares all of them.
func (c *Client) SetPool(ctx context.Context, start, end netip.Addr) error {
	return c.setLAN(ctx, func(dhcp *DHCP, v map[string]string) error {
		if err := CheckPool(start, end, dhcp); err != nil {
			return err
		}
		v["MinAddress"], v["MaxAddress"] = start.String(), end.String()
		return nil
	})
}

// setLAN lets change edit the settings of the DHCP page, sends them, and
// checks that the router now has exactly those.
func (c *Client) setLAN(ctx context.Context, change func(*DHCP, map[string]string) error) error {
	page, err := c.Page(ctx, leasesPage)
	if err != nil {
		return err
	}
	dhcp, err := parseDHCP(page)
	if err != nil {
		return err
	}
	want := pageValues(page)
	if err := change(dhcp, want); err != nil {
		return err
	}
	form, err := lanForm(want, c.base.Hostname())
	if err != nil {
		return err
	}
	_, sendErr := c.submit(ctx, leasesPage, page, form)
	if errors.Is(sendErr, ErrNotLoggedIn) {
		return sendErr
	}

	// The router's error text on this page is unreliable, as its own script
	// notes, so the settings read back afterwards decide.
	page, err = c.Page(ctx, leasesPage)
	if err != nil {
		return errors.Join(sendErr, fmt.Errorf("sent, but reading the result failed: %w", err))
	}
	got := pageValues(page)
	for _, name := range lanSettings {
		if name == "ISPDnsServerSource" && want["DnsServerSource"] == "0" {
			continue // has no effect then, and is not sent
		}
		if noAddr(got[name]) != noAddr(want[name]) {
			return errors.Join(sendErr, fmt.Errorf("sent, but %s is %q and not %q", name, got[name], want[name]))
		}
	}
	return nil
}

// noAddr treats the router's two ways to write "no address" as the same.
func noAddr(s string) string {
	if s == "0.0.0.0" {
		return ""
	}
	return s
}

// lanForm does the same as pageSetValue in the router's page: settings that
// are not on the visible form are sent as NULL, which leaves them alone.
func lanForm(want map[string]string, host string) (map[string]string, error) {
	if want["ServerEnable"] != "1" {
		return nil, errors.New("the router's DHCP server is off")
	}
	form := map[string]string{}
	for _, name := range lanSettings {
		form[name] = "NULL"
	}
	keep := []string{"ServerEnable", "MinAddress", "MaxAddress", "BasicIPAddr", "SubMask", "LeaseTime", "IPRouters", "SecEnable", "SecIPAddr", "SecNetMask", "DnsServerSource"}
	if want["DnsServerSource"] == "1" {
		keep = append(keep, "ISPDnsServerSource")
	} else {
		keep = append(keep, "DNSServer1")
		form["DNSServer2"], form["DNSServer3"] = noAddr(want["DNSServer2"]), noAddr(want["DNSServer3"])
	}
	for _, name := range keep {
		if want[name] == "" {
			return nil, fmt.Errorf("the page has no value for %s; the firmware may differ", name)
		}
		form[name] = want[name]
	}
	form["SubnetMask"] = want["SubMask"]
	addApply(form, host)
	return form, nil
}

// addApply adds what the address pages send along with every change.
func addApply(form map[string]string, host string) {
	form["IF_ACTION"] = "apply"
	form["IP_Protocol"], form["IP_URL_IP"] = "IPv6", host // the page calls anything else IPv6
	if ip, err := netip.ParseAddr(host); err == nil && ip.Is4() {
		form["IP_Protocol"] = "IPv4"
	}
}
