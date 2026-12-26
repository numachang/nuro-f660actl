package router

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
)

// The router only honours fixed addresses inside its address pool, and it has
// no setting to keep part of the pool free. A reservation is a fixed address
// for a device that does not exist, so the router gives it to nobody.

// Reservation returns the placeholder for ip. Its MAC address is locally
// administered, so no real device is made with it.
func Reservation(ip netip.Addr) Binding {
	a := ip.As4()
	return Binding{IP: ip, MAC: fmt.Sprintf("02:f6:60:%02x:%02x:%02x", a[1], a[2], a[3])}
}

// Reserved tells whether b is a placeholder made by Reservation.
func (b Binding) Reserved() bool { return b.IP.Is4() && b == Reservation(b.IP) }

// PlanReserve lists what is missing to reserve first - last, and the leases
// that are in the way. Addresses that already have an entry are left alone.
// It stops at MaxBindings, so the plan can cover only the start of the range.
func PlanReserve(first, last netip.Addr, current []Binding, dhcp *DHCP) (add []Binding, inUse []Lease, err error) {
	if last.Less(first) {
		return nil, nil, fmt.Errorf("the range cannot end (%s) before it starts (%s)", last, first)
	}
	if !first.Is4() || !last.Is4() || !dhcp.InPool(first) || !dhcp.InPool(last) {
		return nil, nil, fmt.Errorf("the range must be inside the pool %s - %s", dhcp.PoolStart, dhcp.PoolEnd)
	}
	for ip := first; !last.Less(ip); ip = ip.Next() {
		if indexOf(current, ip) >= 0 || ip == dhcp.Router.Addr() {
			continue
		}
		if i := slices.IndexFunc(dhcp.Leases, func(l Lease) bool { return l.IP == ip }); i >= 0 {
			inUse = append(inUse, dhcp.Leases[i])
			continue
		}
		if len(current)+len(add) < MaxBindings {
			add = append(add, Reservation(ip))
		}
	}
	return add, inUse, nil
}

// Reserve keeps the free addresses of first - last from being handed out.
// It returns how many it added, which is also valid when it fails halfway,
// for example because the router's list is full.
func (c *Client) Reserve(ctx context.Context, first, last netip.Addr) (added int, err error) {
	dhcp, err := c.DHCP(ctx)
	if err != nil {
		return 0, err
	}
	page, err := c.Page(ctx, bindingsPage)
	if err != nil {
		return 0, err
	}
	list, err := parseBindings(page)
	if err != nil {
		return 0, err
	}
	add, _, err := PlanReserve(first, last, list, dhcp)
	if err != nil {
		return 0, err
	}
	for _, b := range add {
		if page, err = c.put(ctx, page, -1, b); err != nil {
			return added, fmt.Errorf("%s: %w", b.IP, err)
		}
		now, err := parseBindings(page)
		if err != nil {
			return added, err
		}
		if len(now) != len(list)+1 {
			return added, fmt.Errorf("%s: the router did not add it; its list may be full at %d entries", b.IP, len(now))
		}
		list = append(list, b)
		added++
	}
	return added, c.confirm(ctx, list)
}

// Unreserve removes the reservations in first - last and no other entries.
func (c *Client) Unreserve(ctx context.Context, first, last netip.Addr) (removed int, err error) {
	page, err := c.Page(ctx, bindingsPage)
	if err != nil {
		return 0, err
	}
	for {
		list, err := parseBindings(page)
		if err != nil {
			return removed, err
		}
		i := slices.IndexFunc(list, func(b Binding) bool { return b.Reserved() && !b.IP.Less(first) && !last.Less(b.IP) })
		if i < 0 {
			return removed, nil
		}
		if page, err = c.remove(ctx, page, i); err != nil {
			return removed, fmt.Errorf("%s: %w", list[i].IP, err)
		}
		now, err := parseBindings(page)
		if err != nil {
			return removed, err
		}
		if _, ok := difference(slices.Delete(list, i, i+1), now); !ok {
			return removed, errors.New("the router's list is not as expected; stopped")
		}
		removed++
	}
}
