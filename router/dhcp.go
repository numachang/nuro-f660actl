package router

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"time"
)

const (
	bindingsPage = "net_dhcp_static_t.gch"
	leasesPage   = "net_dhcp_dynamic_t.gch"
)

// MaxBindings is how many fixed addresses the router accepts. The router does
// not say so anywhere; it refused the 11th entry.
const MaxBindings = 10

// Binding is a fixed DHCP address: the router always gives IP to MAC.
type Binding struct {
	IP  netip.Addr `json:"ip"`
	MAC string     `json:"mac"`
}

// Lease is an address that the router has handed out.
type Lease struct {
	IP        netip.Addr    `json:"ip"`
	MAC       string        `json:"mac"`
	HostName  string        `json:"host_name"`
	Port      string        `json:"port"`
	ExpiresIn time.Duration `json:"expires_in_ns"`
}

// DHCP is the state of the router's IPv4 DHCP server.
type DHCP struct {
	Router    netip.Prefix `json:"router"` // the router's own address and network
	PoolStart netip.Addr   `json:"pool_start"`
	PoolEnd   netip.Addr   `json:"pool_end"`
	Leases    []Lease      `json:"leases"`
}

// InPool tells whether the router may hand out ip on its own.
func (d *DHCP) InPool(ip netip.Addr) bool {
	return ip.Compare(d.PoolStart) >= 0 && ip.Compare(d.PoolEnd) <= 0
}

// LeaseOf finds the lease of the device mac.
func (d *DHCP) LeaseOf(mac string) (Lease, bool) {
	i := slices.IndexFunc(d.Leases, func(l Lease) bool { return l.MAC == mac })
	if i < 0 {
		return Lease{}, false
	}
	return d.Leases[i], true
}

// DHCP reads the address pool and the current leases.
func (c *Client) DHCP(ctx context.Context) (*DHCP, error) {
	page, err := c.Page(ctx, leasesPage)
	if err != nil {
		return nil, err
	}
	return parseDHCP(page)
}

// Bindings reads the fixed addresses.
func (c *Client) Bindings(ctx context.Context) ([]Binding, error) {
	page, err := c.Page(ctx, bindingsPage)
	if err != nil {
		return nil, err
	}
	return parseBindings(page)
}

// NewBinding checks an address pair.
func NewBinding(ip, mac string) (Binding, error) {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() {
		return Binding{}, fmt.Errorf("%q is not an IPv4 address", ip)
	}
	hw, err := net.ParseMAC(mac)
	if err != nil || len(hw) != 6 {
		return Binding{}, fmt.Errorf("%q is not a MAC address", mac)
	}
	if hw[0]&1 == 1 || bytes.Equal(hw, make([]byte, 6)) {
		return Binding{}, fmt.Errorf("%s is not the address of a single device", hw)
	}
	return Binding{IP: addr, MAC: hw.String()}, nil
}

// CheckBind reports why b must not be added, or nil if it can be.
func CheckBind(b Binding, current []Binding, dhcp *DHCP) error {
	for _, x := range current {
		switch {
		case x == b:
			return fmt.Errorf("%s is already bound to %s", b.IP, b.MAC)
		case x.IP == b.IP && x.Reserved():
			// free for a real device
		case x.IP == b.IP:
			return fmt.Errorf("%s is already bound to another device, %s", b.IP, x.MAC)
		case x.MAC == b.MAC:
			return fmt.Errorf("%s is already bound to another address, %s", b.MAC, x.IP)
		}
	}
	if len(current) >= MaxBindings && indexOf(current, b.IP) < 0 {
		return fmt.Errorf("the router's list is full (%d entries); use a reserved address, or remove an entry first", len(current))
	}
	network := dhcp.Router.Masked()
	if !network.Contains(b.IP) || b.IP == network.Addr() || b.IP == broadcast(network) {
		return fmt.Errorf("%s is not a usable address in the router's network %s", b.IP, network)
	}
	if b.IP == dhcp.Router.Addr() {
		return fmt.Errorf("%s is the router itself", b.IP)
	}
	for _, l := range dhcp.Leases {
		if l.IP == b.IP && l.MAC != b.MAC {
			return fmt.Errorf("%s is in use by another device, %s", b.IP, l.MAC)
		}
	}
	return nil
}

// Bind adds a fixed address and reads the list back to confirm it.
// If the address was reserved, the device takes the reservation's place.
func (c *Client) Bind(ctx context.Context, b Binding) error {
	dhcp, err := c.DHCP(ctx)
	if err != nil {
		return err
	}
	page, err := c.Page(ctx, bindingsPage)
	if err != nil {
		return err
	}
	before, err := parseBindings(page)
	if err != nil {
		return err
	}
	if err := CheckBind(b, before, dhcp); err != nil {
		return err
	}
	i := indexOf(before, b.IP) // a reservation gives way to the device
	if _, err := c.put(ctx, page, i, b); err != nil {
		return err
	}
	if i >= 0 {
		before[i] = b
		return c.confirm(ctx, before)
	}
	return c.confirm(ctx, append(before, b))
}

// Unbind removes the fixed address ip and reads the list back to confirm it.
func (c *Client) Unbind(ctx context.Context, ip netip.Addr) error {
	page, err := c.Page(ctx, bindingsPage)
	if err != nil {
		return err
	}
	before, err := parseBindings(page)
	if err != nil {
		return err
	}
	i := indexOf(before, ip)
	if i < 0 {
		return fmt.Errorf("%s has no fixed address entry", ip)
	}
	if _, err := c.remove(ctx, page, i); err != nil {
		return err
	}
	return c.confirm(ctx, slices.Delete(before, i, i+1))
}

// Rebind changes the address of the binding for old to ip, in one step.
func (c *Client) Rebind(ctx context.Context, old, ip netip.Addr) error {
	dhcp, err := c.DHCP(ctx)
	if err != nil {
		return err
	}
	page, err := c.Page(ctx, bindingsPage)
	if err != nil {
		return err
	}
	list, err := parseBindings(page)
	if err != nil {
		return err
	}
	_, b, err := CheckRebind(old, ip, list, dhcp)
	if err != nil {
		return err
	}
	if i := indexOf(list, ip); i >= 0 { // a reservation gives way to the device
		if page, err = c.remove(ctx, page, i); err != nil {
			return err
		}
		if list, err = parseBindings(page); err != nil {
			return err
		}
	}
	i := indexOf(list, old)
	if i < 0 {
		return fmt.Errorf("the entry for %s disappeared during the change", old)
	}
	if _, err := c.put(ctx, page, i, b); err != nil {
		return err
	}
	list[i] = b
	return c.confirm(ctx, list)
}

// CheckRebind finds the binding for old and checks that it can move to ip.
// It returns the position in the list and the new binding.
func CheckRebind(old, ip netip.Addr, current []Binding, dhcp *DHCP) (int, Binding, error) {
	i := indexOf(current, old)
	if i < 0 || current[i].Reserved() {
		return 0, Binding{}, fmt.Errorf("%s has no fixed address entry", old)
	}
	b := Binding{IP: ip, MAC: current[i].MAC}
	if old == ip {
		return 0, Binding{}, fmt.Errorf("%s is already bound to %s", ip, b.MAC)
	}
	return i, b, CheckBind(b, slices.Delete(slices.Clone(current), i, i+1), dhcp)
}

// submit sends the page's form and returns the page that comes back.
func (c *Client) submit(ctx context.Context, name, page string, set map[string]string) (string, error) {
	form, err := submitForm(page)
	if err != nil {
		return "", err
	}
	for k, v := range set {
		if !form.Has(k) {
			return "", fmt.Errorf("the form has no field %s; the firmware may differ", k)
		}
		form.Set(k, v)
	}
	answer, err := c.do(ctx, http.MethodPost, pagePath(name), form)
	if err != nil {
		return "", err
	}
	if isLoginPage(answer) {
		return "", ErrNotLoggedIn
	}
	return answer, pageError(answer)
}

// put adds b, or replaces the binding at index when index is not -1.
func (c *Client) put(ctx context.Context, page string, index int, b Binding) (string, error) {
	action := "new"
	if index >= 0 {
		action = "apply"
	}
	return c.submit(ctx, bindingsPage, page, map[string]string{
		"IF_ACTION": action, "IF_INDEX": strconv.Itoa(index),
		"ViewName": "NULL", "HostCfgViewName": "NULL",
		"IPAddr": b.IP.String(), "MACAddr": b.MAC,
	})
}

func (c *Client) remove(ctx context.Context, page string, index int) (string, error) {
	return c.submit(ctx, bindingsPage, page, map[string]string{"IF_ACTION": "delete", "IF_INDEX": strconv.Itoa(index)})
}

func indexOf(list []Binding, ip netip.Addr) int {
	return slices.IndexFunc(list, func(b Binding) bool { return b.IP == ip })
}

// confirm checks that the router now holds exactly the wanted bindings.
func (c *Client) confirm(ctx context.Context, want []Binding) error {
	got, err := c.Bindings(ctx)
	if err != nil {
		return fmt.Errorf("sent, but reading the result failed: %w", err)
	}
	if b, ok := difference(want, got); !ok {
		return fmt.Errorf("sent, but the router's list is not as expected (check %s %s)", b.IP, b.MAC)
	}
	return nil
}

// difference compares two lists without looking at their order. It returns
// one entry that is not in both.
func difference(want, got []Binding) (Binding, bool) {
	left := map[Binding]int{}
	for _, b := range want {
		left[b]++
	}
	for _, b := range got {
		left[b]--
	}
	for b, n := range left {
		if n != 0 {
			return b, false
		}
	}
	return Binding{}, true
}

func parseBindings(page string) ([]Binding, error) {
	v := pageValues(page)
	n, err := count(v)
	if err != nil {
		return nil, err
	}
	out := make([]Binding, 0, n)
	for i := range n {
		s := strconv.Itoa(i)
		b, err := NewBinding(v["IPAddr"+s], v["MACAddr"+s])
		if err != nil {
			return nil, fmt.Errorf("binding %d: %w", i, err)
		}
		out = append(out, b)
	}
	return out, nil
}

func parseDHCP(page string) (*DHCP, error) {
	v := pageValues(page)
	n, err := count(v)
	if err != nil {
		return nil, err
	}
	d := &DHCP{Leases: make([]Lease, 0, n)}
	addr, err := netip.ParseAddr(v["BasicIPAddr"])
	if err != nil {
		return nil, fmt.Errorf("router address: %w", err)
	}
	bits, size := net.IPMask(net.ParseIP(v["SubMask"]).To4()).Size()
	if size != 32 {
		return nil, fmt.Errorf("router netmask %q is not valid", v["SubMask"])
	}
	d.Router = netip.PrefixFrom(addr, bits)
	if d.PoolStart, err = netip.ParseAddr(v["MinAddress"]); err != nil {
		return nil, fmt.Errorf("pool start: %w", err)
	}
	if d.PoolEnd, err = netip.ParseAddr(v["MaxAddress"]); err != nil {
		return nil, fmt.Errorf("pool end: %w", err)
	}
	for i := range n {
		s := strconv.Itoa(i)
		if v["IPAddr"+s] == "" { // the router's own page skips these too
			continue
		}
		b, err := NewBinding(v["IPAddr"+s], v["MACAddr"+s])
		if err != nil {
			return nil, fmt.Errorf("lease %d: %w", i, err)
		}
		seconds, _ := strconv.Atoi(v["ExpiredTime"+s]) // not a number for a lease without an end
		d.Leases = append(d.Leases, Lease{
			IP: b.IP, MAC: b.MAC, HostName: v["HostName"+s], Port: v["PhyPortName"+s],
			ExpiresIn: time.Duration(seconds) * time.Second,
		})
	}
	return d, nil
}

func count(v map[string]string) (int, error) {
	n, err := strconv.Atoi(v["IF_INSTNUM"])
	if err != nil || n < 0 || n > 1024 {
		return 0, errors.New("the page has no item count; the firmware may differ")
	}
	return n, nil
}

func broadcast(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	for i := p.Bits(); i < 32; i++ {
		b[i/8] |= 0x80 >> (i % 8)
	}
	return netip.AddrFrom4(b)
}
