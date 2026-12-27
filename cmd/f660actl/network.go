package main

import (
	"context"
	"fmt"
	"net/netip"
	"reflect"
	"strings"

	"github.com/numachang/nuro-f660actl/router"
)

func showStatus(ctx context.Context, c *router.Client, withIP, asJSON bool) error {
	s, err := c.Status(ctx)
	if err != nil {
		return err
	}
	if !withIP {
		for i := range s.Internet {
			s.Internet[i].IPv4Address = netip.Addr{}
		}
	}
	if asJSON {
		return printJSON(s)
	}
	tested := "tested with this tool"
	if s.Software != router.TestedSoftware {
		tested = "NOT tested with this tool, only " + router.TestedSoftware + " is"
	}
	link := "up"
	if !s.LinkUp {
		link = "DOWN"
	}
	fmt.Printf("model         %s, hardware %s\n", printable(s.Model), printable(s.Hardware))
	fmt.Printf("software      %s (%s)\n", printable(s.Software), tested)
	fmt.Printf("optical link  %s, receives %.1f dBm, sends %.1f dBm, %.0f °C\n", link, s.RxPower, s.TxPower, s.Temperature)
	if len(s.Internet) == 0 {
		fmt.Println("internet      DOWN, the router lists no connection")
	}
	for _, c := range s.Internet {
		var sides []string
		if c.IPv4 != nil {
			sides = append(sides, "IPv4 "+linkState(*c.IPv4))
		}
		if c.IPv6 != nil {
			sides = append(sides, "IPv6 "+linkState(*c.IPv6))
		}
		fmt.Printf("internet      %s\n", strings.Join(sides, ", "))
		if c.IPv4Address.IsValid() {
			fmt.Printf("IPv4 address  %s\n", c.IPv4Address)
		}
	}
	radios := make([]string, len(s.WiFi))
	for i, r := range s.WiFi {
		radios[i] = printable(r.Band) + " " + onOff(r.On)
	}
	fmt.Printf("Wi-Fi         %s\n", strings.Join(radios, ", "))
	return nil
}

func linkState(l router.Link) string {
	if !l.Up {
		return "DOWN"
	}
	minutes := l.Online / 60
	switch days, hours := minutes/(24*60), minutes/60%24; {
	case days > 0:
		return fmt.Sprintf("up for %dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("up for %dh %dm", hours, minutes%60)
	default:
		return fmt.Sprintf("up for %dm", minutes)
	}
}

func showDNS(ctx context.Context, c *router.Client, asJSON bool) error {
	d, err := c.DNS(ctx)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(d)
	}
	fmt.Println("devices are told to use:")
	printDNS("  ", d)
	fmt.Println("\nthe DNS service page has:", join(d.Service))
	return nil
}

func printDNS(indent string, d *router.DNS) {
	fmt.Printf("%sIPv4  %s\n%sIPv6  %s\n", indent, dnsMode(d.IPv4, d), indent, dns6Mode(d))
}

func dns6Mode(d *router.DNS) string {
	if d.IPv6 == router.DNSRouter {
		return "router (no server of its own, so devices use the one for IPv4)"
	}
	return dnsMode(d.IPv6, d)
}

func dnsMode(m router.DNSMode, d *router.DNS) string {
	switch m {
	case router.DNSRouter:
		return "router (this router only; it knows the names of devices at home)"
	case router.DNSService:
		return "service (the servers on the DNS service page)"
	case router.DNSPassthrough:
		return "passthrough (the provider's servers)"
	}
	return string(m) + " (" + join(d.Manual) + ")"
}

func join(ips []netip.Addr) string {
	s := make([]string, len(ips))
	for i, ip := range ips {
		s[i] = ip.String()
	}
	return strings.Join(s, ", ")
}

func setDNS(ctx context.Context, c *router.Client, want *router.DNS, apply bool) error {
	now, err := c.DNS(ctx)
	if err != nil {
		return err
	}
	fmt.Println("now:")
	printDNS("  ", now)
	fmt.Println("new:")
	printDNS("  ", want)
	if now.IPv4 == want.IPv4 && now.IPv6 == want.IPv6 && reflect.DeepEqual(now.Manual, want.Manual) {
		fmt.Println("nothing to change")
		return nil
	}
	if !apply {
		fmt.Println("nothing changed; add --apply to do it")
		fmt.Println("this affects every device at home, when it reconnects or renews its address (some only after a restart)")
		return nil
	}
	if err := backup("dns", now); err != nil {
		return err
	}
	if err := c.SetDNS(ctx, want); err != nil {
		return err
	}
	fmt.Println("changed")
	return nil
}

func cleanPorts(ctx context.Context, c *router.Client, apply bool) error {
	list, err := c.Ports(ctx)
	if err != nil {
		return err
	}
	dhcp, err := c.DHCP(ctx)
	if err != nil {
		return err
	}
	stale := router.StalePorts(list, dhcp)
	if len(stale) == 0 {
		fmt.Printf("nothing to clean, %d of %d used\n", len(list), router.MaxPorts)
		return nil
	}
	for _, p := range stale {
		fmt.Printf("%s port %d to %s:%d %s: %s\n", printable(p.Protocol), p.External, p.Client, p.Internal, printable(p.Description), p.Reason)
	}
	if !apply {
		fmt.Printf("would close %d of %d; add --apply to do it\n", len(stale), len(list))
		fmt.Println("a device with an address set by hand, not by DHCP, is not in the router's list; check before you go on")
		return nil
	}
	if err := backup("ports", list); err != nil {
		return err
	}
	for i, p := range stale {
		if err := c.ClosePort(ctx, p.Port); err != nil {
			return fmt.Errorf("closed %d of %d, then: %w", i, len(stale), err)
		}
	}
	fmt.Printf("closed %d\n", len(stale))
	return nil
}
