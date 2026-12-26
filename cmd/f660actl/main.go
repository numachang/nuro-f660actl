// Command f660actl is an unofficial command-line tool for the ZTE ZXHN F660A.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/zalando/go-keyring"
	"golang.org/x/term"

	"github.com/numachang/nuro-f660actl/router"
)

const keyringService = "f660actl"

const usage = `f660actl: unofficial command-line tool for the ZTE ZXHN F660A router

usage: f660actl [options] <command>

commands:
  login         check the user name and password, then save them in the OS credential store
  logout        remove the saved user name and password
  status [--ip]
                show the router's versions and the state of its optical link, internet
                connection and Wi-Fi; --ip: also your home's public IPv4 address
  leases [--new]
                list the devices that got an address from the router; --new: only
                devices that are not on your list
  bindings      list the fixed DHCP addresses and the address each device really has
  bind <ip> <mac> [--apply]
                always give <ip> to the device <mac>; without --apply, only check
  unbind <ip> [--apply]
                remove a fixed address; without --apply, only check
  rebind <ip> <new-ip> [--apply]
                move a fixed address; without --apply, only check
  pool          show the range of addresses that the router hands out
  pool <first> <last> [--apply]
                change that range; without --apply, only check
  reserve <first> <last> [--apply]
                keep free addresses for later "bind"; without --apply, only check
  unreserve <first> <last> [--apply]
                give reserved addresses back; without --apply, only check
  dns           show which DNS servers devices are told to use
  dns router [--apply]
                tell them to use only the router, so that names of devices at home
                work; without --apply, only check
  dns service [--apply]
                tell them to use the servers on the router's DNS service page;
                without --apply, only check
  ports         list the ports that devices opened to the internet through UPnP
  ports clean [--apply]
                close ports of devices that are gone, and duplicates; without
                --apply, only check
  upnp          show whether devices may open ports through UPnP
  upnp on|off [--apply]
                change that; without --apply, only check
  log [--level <level>]
                print the log that the router has kept, or only its messages that
                are at least that serious
  log on [level] [--apply]
                start keeping a log; without --apply, only check
                levels: emergency, alert, critical, error, warning, notice, info, debug
  log off [--apply]
                stop keeping a log; without --apply, only check
  backups       list the settings that were saved before each change
  restore <backup> [--apply]
                go back to saved settings; without --apply, only check
  page <name>   print the HTML of one settings page (may contain private data)

options:
  --url         router address (default http://192.168.1.1)
  --json        print status, leases, bindings, dns, ports and the log as JSON
  --devices     your list of devices, with a MAC address and a name for each
                (default: docs/.local/devices.md, or devices.md in the f660actl
                folder of your settings; or set F660ACTL_DEVICES)
`

type credentials struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "f660actl:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("f660actl", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	url := fs.String("url", router.DefaultURL, "router address")
	asJSON := fs.Bool("json", false, "print JSON")
	apply := fs.Bool("apply", false, "change the router")
	onlyNew := fs.Bool("new", false, "only devices that are not on your list")
	withIP := fs.Bool("ip", false, "also show the public IPv4 address")
	level := fs.String("level", "", "least serious level to print")
	list := fs.String("devices", "", "your list of devices")
	pos, err := parseAnywhere(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	if len(pos) == 0 {
		fs.Usage()
		return errors.New("no command given")
	}
	cmd, rest := pos[0], pos[1:]
	if *apply && !slices.Contains([]string{"bind", "unbind", "rebind", "pool", "reserve", "unreserve", "log", "upnp", "dns", "ports", "restore"}, cmd) {
		return fmt.Errorf("--apply does not go with %q", cmd)
	}
	if *onlyNew && cmd != "leases" {
		return fmt.Errorf("--new does not go with %q", cmd)
	}
	if *withIP && cmd != "status" {
		return fmt.Errorf("--ip does not go with %q", cmd)
	}
	if *level != "" && (cmd != "log" || len(rest) > 0) {
		return errors.New(`--level goes only with "log"`)
	}
	var known devices
	if slices.Contains([]string{"leases", "bindings", "ports"}, cmd) {
		if known, err = loadDevices(*list); err != nil {
			return err
		}
		if *onlyNew && known == nil {
			return errors.New("--new needs a list of your devices; see --devices")
		}
	}
	switch {
	case cmd == "login" && len(rest) == 0:
		return login(ctx, *url)
	case cmd == "logout" && len(rest) == 0:
		return keyring.Delete(keyringService, *url)
	case cmd == "leases" && len(rest) == 0:
		return withRouter(ctx, *url, func(c *router.Client) error { return leases(ctx, c, known, *onlyNew, *asJSON) })
	case cmd == "bindings" && len(rest) == 0:
		return withRouter(ctx, *url, func(c *router.Client) error { return bindings(ctx, c, known, *asJSON) })
	case cmd == "bind" && len(rest) == 2:
		b, err := router.NewBinding(rest[0], rest[1])
		if err != nil {
			return err
		}
		return withRouter(ctx, *url, func(c *router.Client) error { return bind(ctx, c, b, *apply) })
	case cmd == "unbind" && len(rest) == 1:
		ip, err := netip.ParseAddr(rest[0])
		if err != nil {
			return err
		}
		return withRouter(ctx, *url, func(c *router.Client) error { return unbind(ctx, c, ip, *apply) })
	case cmd == "rebind" && len(rest) == 2:
		old, err := netip.ParseAddr(rest[0])
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(rest[1])
		if err != nil {
			return err
		}
		return withRouter(ctx, *url, func(c *router.Client) error { return rebind(ctx, c, old, ip, *apply) })
	case cmd == "pool" && len(rest) == 0 && !*apply:
		return withRouter(ctx, *url, func(c *router.Client) error { return showPool(ctx, c) })
	case (cmd == "pool" || cmd == "reserve" || cmd == "unreserve") && len(rest) == 2:
		first, err := netip.ParseAddr(rest[0])
		if err != nil {
			return err
		}
		last, err := netip.ParseAddr(rest[1])
		if err != nil {
			return err
		}
		f := map[string]func(context.Context, *router.Client, netip.Addr, netip.Addr, bool) error{
			"pool": setPool, "reserve": reserve, "unreserve": unreserve,
		}[cmd]
		return withRouter(ctx, *url, func(c *router.Client) error { return f(ctx, c, first, last, *apply) })
	case cmd == "ports" && len(rest) == 0 && !*apply:
		return withRouter(ctx, *url, func(c *router.Client) error { return ports(ctx, c, known, *asJSON) })
	case cmd == "ports" && len(rest) == 1 && rest[0] == "clean":
		return withRouter(ctx, *url, func(c *router.Client) error { return cleanPorts(ctx, c, *apply) })
	case cmd == "status" && len(rest) == 0:
		return withRouter(ctx, *url, func(c *router.Client) error { return showStatus(ctx, c, *withIP, *asJSON) })
	case cmd == "dns" && len(rest) == 0 && !*apply:
		return withRouter(ctx, *url, func(c *router.Client) error { return showDNS(ctx, c, *asJSON) })
	case cmd == "dns" && len(rest) == 1 && (rest[0] == "router" || rest[0] == "service"):
		mode := router.DNSMode(rest[0])
		return withRouter(ctx, *url, func(c *router.Client) error {
			return setDNS(ctx, c, &router.DNS{IPv4: mode, IPv6: mode}, *apply)
		})
	case cmd == "backups" && len(rest) == 0:
		return listBackups()
	case cmd == "restore" && len(rest) == 1:
		kind, data, err := readBackup(rest[0])
		if err != nil {
			return err
		}
		return withRouter(ctx, *url, func(c *router.Client) error { return restore(ctx, c, kind, data, *apply) })
	case cmd == "upnp" && len(rest) == 0 && !*apply:
		return withRouter(ctx, *url, func(c *router.Client) error {
			on, err := c.UPnP(ctx)
			if err == nil {
				fmt.Println(onOff(on))
			}
			return err
		})
	case cmd == "upnp" && len(rest) == 1 && (rest[0] == "on" || rest[0] == "off"):
		return withRouter(ctx, *url, func(c *router.Client) error { return setUPnP(ctx, c, rest[0] == "on", *apply) })
	case cmd == "log" && len(rest) == 0 && !*apply:
		return withRouter(ctx, *url, func(c *router.Client) error { return showLog(ctx, c, *level, *asJSON) })
	case cmd == "log" && (len(rest) == 1 && (rest[0] == "on" || rest[0] == "off") || len(rest) == 2 && rest[0] == "on"):
		level := ""
		if len(rest) == 2 {
			if level = rest[1]; !slices.Contains(router.LogLevels, level) {
				return fmt.Errorf("unknown log level %q; use one of %s", level, strings.Join(router.LogLevels, ", "))
			}
		}
		return withRouter(ctx, *url, func(c *router.Client) error { return setLog(ctx, c, rest[0] == "on", level, *apply) })
	case cmd == "page" && len(rest) == 1:
		return withRouter(ctx, *url, func(c *router.Client) error {
			page, err := c.Page(ctx, rest[0])
			if err != nil {
				return err
			}
			_, err = io.WriteString(os.Stdout, page)
			return err
		})
	default:
		fs.Usage()
		return errors.New("unknown command or wrong number of arguments")
	}
}

// parseAnywhere lets options come before or after the command.
func parseAnywhere(fs *flag.FlagSet, args []string) (pos []string, err error) {
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos, args = append(pos, fs.Arg(0)), fs.Args()[1:]
	}
}

func withRouter(ctx context.Context, url string, f func(*router.Client) error) error {
	c, err := connect(ctx, url)
	if err != nil {
		return err
	}
	defer c.Logout(context.WithoutCancel(ctx))
	return f(c)
}

// namedLease is a lease together with what the user's list says.
type namedLease struct {
	router.Lease
	Name string `json:"name"`
	New  *bool  `json:"new,omitempty"` // missing when there is no list
}

func leases(ctx context.Context, c *router.Client, known devices, onlyNew, asJSON bool) error {
	d, err := c.DHCP(ctx)
	if err != nil {
		return err
	}
	slices.SortFunc(d.Leases, func(a, b router.Lease) int { return a.IP.Compare(b.IP) })
	list, fresh := []namedLease{}, 0
	for _, l := range d.Leases {
		n := namedLease{Lease: l, Name: known.name(l)}
		if known != nil {
			isNew := known.isNew(l.MAC)
			n.New = &isNew
			if isNew {
				fresh++
			}
		}
		if !onlyNew || *n.New {
			list = append(list, n)
		}
	}
	if asJSON {
		return printJSON(struct {
			*router.DHCP
			Leases []namedLease `json:"leases"`
		}{d, list})
	}
	fmt.Printf("router %s, pool %s - %s\n\n", d.Router, d.PoolStart, d.PoolEnd)
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "IP\tMAC\tNAME\tPORT\tEXPIRES IN\t")
	for _, l := range list {
		mark := ""
		if l.New != nil && *l.New {
			if mark = "NEW"; randomMAC(l.MAC) {
				mark = "NEW, or a known one with a new random MAC"
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", l.IP, l.MAC, l.Name, printable(l.Port), l.ExpiresIn, mark)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if known != nil {
		fmt.Printf("\n%d devices, %d not on your list\n", len(d.Leases), fresh)
	}
	return nil
}

func bindings(ctx context.Context, c *router.Client, known devices, asJSON bool) error {
	list, err := c.Bindings(ctx)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(list)
	}
	dhcp, err := c.DHCP(ctx)
	if err != nil {
		return err
	}
	slices.SortFunc(list, func(a, b router.Binding) int { return a.IP.Compare(b.IP) })
	fmt.Printf("pool %s - %s\n\n", dhcp.PoolStart, dhcp.PoolEnd)
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "FIXED IP\tMAC\tNAME\tIN POOL\tNOW")
	var reserved []netip.Addr
	for _, b := range list {
		if b.Reserved() {
			reserved = append(reserved, b.IP)
			continue
		}
		name, now := known.name(router.Lease{MAC: b.MAC}), "no lease"
		if l, ok := dhcp.LeaseOf(b.MAC); ok {
			name, now = known.name(l), "ok"
			if l.IP != b.IP {
				now = "has " + l.IP.String() + " instead"
			}
		}
		in := "no"
		if dhcp.InPool(b.IP) {
			in = "yes"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", b.IP, b.MAC, name, in, now)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if len(reserved) > 0 {
		fmt.Printf("\nreserved, %d free for \"bind\": %s\n", len(reserved), ranges(reserved))
	}
	return nil
}

// ranges writes sorted addresses as "192.0.2.4 - 192.0.2.11, 192.0.2.15".
func ranges(ips []netip.Addr) string {
	var out []string
	for i := 0; i < len(ips); {
		j := i
		for j+1 < len(ips) && ips[j+1] == ips[j].Next() {
			j++
		}
		if i == j {
			out = append(out, ips[i].String())
		} else {
			out = append(out, ips[i].String()+" - "+ips[j].String())
		}
		i = j + 1
	}
	return strings.Join(out, ", ")
}

func reserve(ctx context.Context, c *router.Client, first, last netip.Addr, apply bool) error {
	current, err := c.Bindings(ctx)
	if err != nil {
		return err
	}
	dhcp, err := c.DHCP(ctx)
	if err != nil {
		return err
	}
	add, inUse, err := router.PlanReserve(first, last, current, dhcp)
	if err != nil {
		return err
	}
	for _, l := range inUse {
		fmt.Printf("skip: %s is in use by %s (%s)\n", l.IP, printable(l.HostName), l.MAC)
	}
	if len(add) == 0 {
		fmt.Printf("nothing to reserve: no free address there, or the router's %d entries are used up\n", router.MaxBindings)
		return nil
	}
	ips := make([]netip.Addr, len(add))
	for i, b := range add {
		ips[i] = b.IP
	}
	if !apply {
		fmt.Printf("would reserve %d addresses: %s; add --apply to do it\n", len(ips), ranges(ips))
		fmt.Printf("(the router holds %d entries at most, reservations included)\n", router.MaxBindings)
		return nil
	}
	if err := backup("bindings", current); err != nil {
		return err
	}
	n, err := c.Reserve(ctx, first, last)
	fmt.Printf("reserved %d of %d addresses\n", n, len(ips))
	return err
}

func unreserve(ctx context.Context, c *router.Client, first, last netip.Addr, apply bool) error {
	current, err := c.Bindings(ctx)
	if err != nil {
		return err
	}
	var ips []netip.Addr
	for _, b := range current {
		if b.Reserved() && !b.IP.Less(first) && !last.Less(b.IP) {
			ips = append(ips, b.IP)
		}
	}
	slices.SortFunc(ips, netip.Addr.Compare)
	if len(ips) == 0 {
		return errors.New("nothing is reserved there")
	}
	if !apply {
		fmt.Printf("would give back %d addresses: %s; add --apply to do it\n", len(ips), ranges(ips))
		return nil
	}
	if err := backup("bindings", current); err != nil {
		return err
	}
	n, err := c.Unreserve(ctx, first, last)
	fmt.Printf("gave back %d of %d addresses\n", n, len(ips))
	return err
}

func bind(ctx context.Context, c *router.Client, b router.Binding, apply bool) error {
	current, err := c.Bindings(ctx)
	if err != nil {
		return err
	}
	dhcp, err := c.DHCP(ctx)
	if err != nil {
		return err
	}
	if err := router.CheckBind(b, current, dhcp); err != nil {
		return err
	}
	if !apply {
		fmt.Printf("would bind %s to %s; add --apply to do it\n", b.IP, b.MAC)
		return nil
	}
	if err := backup("bindings", current); err != nil {
		return err
	}
	if err := c.Bind(ctx, b); err != nil {
		return err
	}
	fmt.Printf("bound %s to %s\n", b.IP, b.MAC)
	return nil
}

func unbind(ctx context.Context, c *router.Client, ip netip.Addr, apply bool) error {
	current, err := c.Bindings(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(current, func(b router.Binding) bool { return b.IP == ip })
	if i < 0 {
		return fmt.Errorf("%s has no fixed address entry", ip)
	}
	if !apply {
		fmt.Printf("would remove %s (%s); add --apply to do it\n", ip, current[i].MAC)
		return nil
	}
	if err := backup("bindings", current); err != nil {
		return err
	}
	if err := c.Unbind(ctx, ip); err != nil {
		return err
	}
	fmt.Printf("removed %s (%s)\n", ip, current[i].MAC)
	return nil
}

func rebind(ctx context.Context, c *router.Client, old, ip netip.Addr, apply bool) error {
	current, err := c.Bindings(ctx)
	if err != nil {
		return err
	}
	dhcp, err := c.DHCP(ctx)
	if err != nil {
		return err
	}
	_, b, err := router.CheckRebind(old, ip, current, dhcp)
	if err != nil {
		return err
	}
	if !apply {
		fmt.Printf("would move %s from %s to %s; add --apply to do it\n", b.MAC, old, ip)
		return nil
	}
	if err := backup("bindings", current); err != nil {
		return err
	}
	if err := c.Rebind(ctx, old, ip); err != nil {
		return err
	}
	fmt.Printf("moved %s from %s to %s\n", b.MAC, old, ip)
	return nil
}

func showPool(ctx context.Context, c *router.Client) error {
	d, err := c.DHCP(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("%s - %s (router %s, %d leases)\n", d.PoolStart, d.PoolEnd, d.Router, len(d.Leases))
	return nil
}

func setPool(ctx context.Context, c *router.Client, first, last netip.Addr, apply bool) error {
	d, err := c.DHCP(ctx)
	if err != nil {
		return err
	}
	if err := router.CheckPool(first, last, d); err != nil {
		return err
	}
	fmt.Printf("now: %s - %s\nnew: %s - %s\n", d.PoolStart, d.PoolEnd, first, last)
	for _, l := range d.Leases {
		if l.IP.Less(first) || last.Less(l.IP) {
			fmt.Printf("note: %s (%s) is in use and would be outside the new range\n", l.IP, printable(l.HostName))
		}
	}
	if !apply {
		fmt.Println("nothing changed; add --apply to do it")
		return nil
	}
	if err := backup("pool", d); err != nil {
		return err
	}
	if err := c.SetPool(ctx, first, last); err != nil {
		return err
	}
	fmt.Println("changed")
	return nil
}

// showLog keeps the state on stderr, so that stdout has nothing but the log.
func showLog(ctx context.Context, c *router.Client, level string, asJSON bool) error {
	l, err := c.Log(ctx)
	if err != nil {
		return err
	}
	if level != "" {
		if l.Lines, err = l.AtLeast(level); err != nil {
			return err
		}
	}
	if asJSON {
		return printJSON(l)
	}
	for _, line := range l.Lines {
		fmt.Println(printable(strings.ReplaceAll(line, "\t", " ")))
	}
	fmt.Fprintf(os.Stderr, "log is %s, %d lines\n", logState(l.Enabled, l.Level), len(l.Lines))
	if !l.Enabled {
		fmt.Fprintln(os.Stderr, `to start it: f660actl log on info --apply`)
	}
	return nil
}

func setLog(ctx context.Context, c *router.Client, on bool, level string, apply bool) error {
	l, err := c.Log(ctx)
	if err != nil {
		return err
	}
	if level == "" {
		level = l.Level
	}
	fmt.Printf("now: %s\nnew: %s\n", logState(l.Enabled, l.Level), logState(on, level))
	if on == l.Enabled && level == l.Level {
		fmt.Println("nothing to change")
		return nil
	}
	if !apply {
		fmt.Println("nothing changed; add --apply to do it")
		return nil
	}
	if err := backup("log", l); err != nil {
		return err
	}
	if err := c.SetLog(ctx, on, level); err != nil {
		return err
	}
	fmt.Println("changed")
	return nil
}

func logState(on bool, level string) string { return onOff(on) + ", level " + level }

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func ports(ctx context.Context, c *router.Client, known devices, asJSON bool) error {
	list, err := c.Ports(ctx)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(list)
	}
	dhcp, err := c.DHCP(ctx)
	if err != nil {
		return err
	}
	slices.SortStableFunc(list, func(a, b router.Port) int { return a.Client.Compare(b.Client) })
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "DEVICE\tNAME\tPORT\tOPEN AS\tPROTOCOL\tDESCRIPTION")
	for _, p := range list {
		name := "(gone)"
		if i := slices.IndexFunc(dhcp.Leases, func(l router.Lease) bool { return l.IP == p.Client }); i >= 0 {
			name = known.name(dhcp.Leases[i])
		}
		fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%s\t%s\n", p.Client, name, p.Internal, p.External, printable(p.Protocol), printable(p.Description))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Printf("\n%d of %d used\n", len(list), router.MaxPorts)
	return nil
}

func setUPnP(ctx context.Context, c *router.Client, on, apply bool) error {
	now, err := c.UPnP(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("now: %s\nnew: %s\n", onOff(now), onOff(on))
	if on == now {
		fmt.Println("nothing to change")
		return nil
	}
	if !apply {
		fmt.Println("nothing changed; add --apply to do it")
		return nil
	}
	list, err := c.Ports(ctx)
	if err != nil {
		return err
	}
	if err := backup("ports", list); err != nil {
		return err
	}
	if err := c.SetUPnP(ctx, on); err != nil {
		return err
	}
	fmt.Println("changed")
	return nil
}

// backup keeps the settings as they were before a change.
func backup(kind string, state any) error {
	dir, err := backupDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	name := filepath.Join(dir, kind+"-"+time.Now().Format(backupTime)+".json")
	if err := os.WriteFile(name, data, 0o600); err != nil {
		return fmt.Errorf("backup before the change: %w", err)
	}
	fmt.Fprintln(os.Stderr, "saved the current settings to", name)
	return nil
}

func printJSON(v any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

// printable keeps a device from sending control codes to the terminal
// through the name it reports.
func printable(s string) string {
	if s == "" {
		return "-"
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, s)
}

func login(ctx context.Context, url string) error {
	fmt.Fprint(os.Stderr, "User name [admin]: ")
	user, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return err
	}
	if user = strings.TrimSpace(user); user == "" {
		user = "admin"
	}
	fmt.Fprint(os.Stderr, "Password (not shown): ")
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	c, err := router.New(url)
	if err != nil {
		return err
	}
	if err := c.Login(ctx, user, string(password)); err != nil {
		return err
	}
	defer c.Logout(context.WithoutCancel(ctx))
	secret, err := json.Marshal(credentials{user, string(password)})
	if err != nil {
		return err
	}
	if err := keyring.Set(keyringService, url, string(secret)); err != nil {
		return fmt.Errorf("login worked, but saving it failed: %w", err)
	}
	fmt.Fprintln(os.Stderr, "Login worked. Saved in the OS credential store.")
	return nil
}

func connect(ctx context.Context, url string) (*router.Client, error) {
	secret, err := keyring.Get(keyringService, url)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil, errors.New(`no saved login; run "f660actl login" first`)
	} else if err != nil {
		return nil, err
	}
	var cred credentials
	if err := json.Unmarshal([]byte(secret), &cred); err != nil {
		return nil, fmt.Errorf("saved login is damaged: %w", err)
	}
	c, err := router.New(url)
	if err != nil {
		return nil, err
	}
	return c, c.Login(ctx, cred.User, cred.Password)
}
