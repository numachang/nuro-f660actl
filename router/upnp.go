package router

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

const (
	upnpPage  = "app_upnp_conf_t.gch"
	portsPage = "app_portmap_conf_t.gch"
)

// MaxPorts is how many UPnP port mappings the router can hold.
const MaxPorts = 64

var upnpSettings = []string{"EnableUPnPIGD", "WanName", "LanName", "ADPeriod", "TTL"}

// Port is a port that a device at home opened to the internet through UPnP.
type Port struct {
	External    int        `json:"external"`
	Protocol    string     `json:"protocol"`
	Client      netip.Addr `json:"client"`
	Internal    int        `json:"internal"`
	Description string     `json:"description"`
}

// Ports lists the ports that devices opened through UPnP.
func (c *Client) Ports(ctx context.Context) ([]Port, error) {
	page, err := c.Page(ctx, portsPage)
	if err != nil {
		return nil, err
	}
	return parsePorts(page)
}

func parsePorts(page string) ([]Port, error) {
	v := pageValues(page)
	n, err := count(v)
	if err != nil {
		return nil, err
	}
	out := make([]Port, 0, n)
	for i := range n {
		s := strconv.Itoa(i)
		p := Port{Protocol: strings.ToUpper(v["Protocol"+s]), Description: v["Description"+s]}
		var errs [3]error
		p.External, errs[0] = strconv.Atoi(v["ExternalPort"+s])
		p.Internal, errs[1] = strconv.Atoi(v["InternalPort"+s])
		p.Client, errs[2] = netip.ParseAddr(v["InternalClient"+s])
		if err := errors.Join(errs[:]...); err != nil {
			return nil, fmt.Errorf("port mapping %d: %w", i, err)
		}
		out = append(out, p)
	}
	return out, nil
}

// UPnP reports whether devices may open ports on their own.
func (c *Client) UPnP(ctx context.Context) (bool, error) {
	page, err := c.Page(ctx, upnpPage)
	if err != nil {
		return false, err
	}
	return parseUPnP(pageValues(page))
}

func parseUPnP(v map[string]string) (bool, error) {
	if v["EnableUPnPIGD"] != "0" && v["EnableUPnPIGD"] != "1" {
		return false, errors.New("the page has no UPnP setting; the firmware may differ")
	}
	return v["EnableUPnPIGD"] == "1", nil
}

// SetUPnP turns UPnP on or off and leaves its other settings alone.
func (c *Client) SetUPnP(ctx context.Context, on bool) error {
	page, err := c.Page(ctx, upnpPage)
	if err != nil {
		return err
	}
	before := pageValues(page)
	if _, err := parseUPnP(before); err != nil {
		return err
	}
	before["EnableUPnPIGD"] = "0"
	if on {
		before["EnableUPnPIGD"] = "1"
	}
	form := map[string]string{"IF_ACTION": "apply"}
	for _, name := range upnpSettings {
		form[name] = before[name]
	}
	form["LanName"] = "NULL" // the router's page never sends it either
	_, sendErr := c.submit(ctx, upnpPage, page, form)
	if errors.Is(sendErr, ErrNotLoggedIn) {
		return sendErr
	}
	page, err = c.Page(ctx, upnpPage)
	if err != nil {
		return errors.Join(sendErr, fmt.Errorf("sent, but reading the result failed: %w", err))
	}
	after := pageValues(page)
	for _, name := range upnpSettings {
		if after[name] != before[name] {
			return errors.Join(sendErr, fmt.Errorf("sent, but %s is %q and not %q", name, after[name], before[name]))
		}
	}
	return sendErr
}

// StalePort is a port mapping that is probably not needed any more.
type StalePort struct {
	Port
	Reason string `json:"reason"`
}

// StalePorts finds mappings to addresses that no device has now, and older
// mappings that lead to the same place as a later one.
func StalePorts(list []Port, dhcp *DHCP) []StalePort {
	type target struct {
		client      netip.Addr
		port        int
		protocol    string
		description string
	}
	last := map[target]int{}
	for i, p := range list {
		last[target{p.Client, p.Internal, p.Protocol, p.Description}] = i
	}
	var out []StalePort
	for i, p := range list {
		inUse := slices.ContainsFunc(dhcp.Leases, func(l Lease) bool { return l.IP == p.Client })
		switch {
		case !inUse:
			out = append(out, StalePort{p, "no device has this address now"})
		case last[target{p.Client, p.Internal, p.Protocol, p.Description}] != i:
			out = append(out, StalePort{p, "a later mapping does the same"})
		}
	}
	return out
}

// ClosePort removes one mapping. The app that opened it may open it again.
func (c *Client) ClosePort(ctx context.Context, p Port) error {
	page, err := c.Page(ctx, portsPage)
	if err != nil {
		return err
	}
	list, err := parsePorts(page)
	if err != nil {
		return err
	}
	i := slices.Index(list, p)
	if i < 0 {
		return nil // gone already
	}
	if _, err := c.submit(ctx, portsPage, page, map[string]string{"IF_ACTION": "delete", "IF_INDEX": strconv.Itoa(i)}); err != nil {
		return err
	}
	if list, err = c.Ports(ctx); err != nil {
		return fmt.Errorf("sent, but reading the result failed: %w", err)
	}
	if slices.Contains(list, p) {
		return fmt.Errorf("the router did not remove %s port %d", p.Protocol, p.External)
	}
	return nil
}
