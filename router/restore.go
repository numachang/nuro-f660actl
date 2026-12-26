package router

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// PlanRestore lists what must change so that the router's fixed addresses
// become want. It checks every step before anything is sent.
func PlanRestore(want, current []Binding, dhcp *DHCP) (remove, add []Binding, err error) {
	var list []Binding
	for _, b := range current {
		if slices.Contains(want, b) {
			list = append(list, b)
		} else {
			remove = append(remove, b)
		}
	}
	for _, b := range want {
		if slices.Contains(current, b) {
			continue
		}
		if b, err = NewBinding(b.IP.String(), b.MAC); err != nil {
			return nil, nil, err
		}
		if err := CheckBind(b, list, dhcp); err != nil {
			return nil, nil, err
		}
		list, add = append(list, b), append(add, b)
	}
	return remove, add, nil
}

// RestoreBindings makes want the router's fixed addresses. It stops at the
// first step that does not work as expected.
func (c *Client) RestoreBindings(ctx context.Context, want []Binding) error {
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
	remove, add, err := PlanRestore(want, list, dhcp)
	if err != nil {
		return err
	}
	check := func(b Binding) error {
		now, err := parseBindings(page)
		if err != nil {
			return err
		}
		if _, ok := difference(list, now); !ok {
			return fmt.Errorf("%s: the router's list is not as expected; stopped", b.IP)
		}
		list = now
		return nil
	}
	for _, b := range remove {
		i := slices.Index(list, b)
		if i < 0 {
			return errors.New("the router's list changed in the meantime; stopped")
		}
		if page, err = c.remove(ctx, page, i); err != nil {
			return fmt.Errorf("%s: %w", b.IP, err)
		}
		list = slices.Delete(list, i, i+1)
		if err := check(b); err != nil {
			return err
		}
	}
	for _, b := range add {
		if page, err = c.put(ctx, page, -1, b); err != nil {
			return fmt.Errorf("%s: %w", b.IP, err)
		}
		list = append(list, b)
		if err := check(b); err != nil {
			return err
		}
	}
	return c.confirm(ctx, want)
}
