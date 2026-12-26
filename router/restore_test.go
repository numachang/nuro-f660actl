package router

import (
	"context"
	"fmt"
	"testing"
)

func mustBindings(t *testing.T, pairs ...string) []Binding {
	t.Helper()
	var out []Binding
	for i := 0; i < len(pairs); i += 2 {
		b, err := NewBinding(pairs[i], pairs[i+1])
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, b)
	}
	return out
}

func TestRestoreBindings(t *testing.T) {
	ctx := context.Background()
	r := start()
	c := bindClient(t, r)
	before, err := c.Bindings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// One entry stays, one device moves, one address goes to another device.
	want := mustBindings(t, before[0].IP.String(), before[0].MAC, "192.0.2.77", before[1].MAC, before[2].IP.String(), "02:00:00:00:00:77")
	if err := c.RestoreBindings(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := c.RestoreBindings(ctx, before); err != nil {
		t.Fatalf("back again: %v", err)
	}
	sent := r.changes
	if err := c.RestoreBindings(ctx, before); err != nil || r.changes != sent {
		t.Fatalf("nothing to do: got %v, sent %d changes", err, r.changes-sent)
	}
}

func TestRestoreBindingsChecksFirst(t *testing.T) {
	for name, want := range map[string][]Binding{
		"twice the same device": mustBindings(t, "192.0.2.70", "02:00:00:00:00:70", "192.0.2.71", "02:00:00:00:00:70"),
		"another network":       mustBindings(t, "198.51.100.2", "02:00:00:00:00:70"),
		"in use by another":     mustBindings(t, "192.0.2.44", "02:00:00:00:00:70"),
		"damaged":               {{}},
	} {
		r := start()
		if err := bindClient(t, r).RestoreBindings(context.Background(), want); err == nil || r.changes != 0 {
			t.Errorf("%s: got %v, sent %d changes", name, err, r.changes)
		}
	}
}

func TestRestoreBindingsStops(t *testing.T) {
	r := start()
	r.ignore = true
	if err := bindClient(t, r).RestoreBindings(context.Background(), nil); err == nil || r.changes != 1 {
		t.Fatalf("got %v, sent %d changes, want an error after 1", err, r.changes)
	}
	if got := fmt.Sprint(len(r.list)); got != "3" {
		t.Fatalf("%s entries left", got)
	}
}
