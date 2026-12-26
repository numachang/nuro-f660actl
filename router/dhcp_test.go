package router

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"
)

// All addresses below are made up: 192.0.2.0/24 is reserved for examples and
// 02:... MAC addresses are locally administered.

func js(s string) string {
	return strings.NewReplacer(".", `\x2e`, ":", `\x3a`, "'", `\'`).Replace(s)
}

func field(name, value string) string {
	return fmt.Sprintf("<INPUT type='hidden' name=%s   ID=%s value=''>\n<script language=javascript>Transfer_meaning('%s','%s');</script>\n", name, name, name, js(value))
}

// bindRouter keeps a list of bindings like the real router does.
type bindRouter struct {
	list    [][2]string
	refuse  bool // answer changes with an error
	ignore  bool // answer changes with success but do nothing
	changes int
	lan     map[string]string
	max     int    // the list is full at this size, when not 0
	damage  string // a LAN setting that breaks when the pool changes
}

func (b *bindRouter) bindings(status string) string {
	var s strings.Builder
	s.WriteString("<FORM NAME=fSubmit ID=fSubmit METHOD='POST' action=>\n")
	for _, n := range []string{"ViewName", "HostCfgViewName", "IPAddr", "MACAddr", "IF_ACTION", "IF_INDEX", "IF_INSTNUM"} {
		s.WriteString(field(n, ""))
	}
	s.WriteString(field("IF_ERRORSTR", status) + field("IF_ERRORPARAM", status))
	for i, x := range b.list {
		n := strconv.Itoa(i)
		s.WriteString(field("IPAddr"+n, x[0]) + field("MACAddr"+n, x[1]))
	}
	s.WriteString("</FORM>\n<script>Transfer_meaning('IF_INSTNUM','" + strconv.Itoa(len(b.list)) + "');\nvar session_token = \"42\";</script>")
	return s.String()
}

// lanDefaults has a value for every setting on the DHCP page.
func lanDefaults() map[string]string {
	m := map[string]string{}
	for _, name := range lanSettings {
		m[name] = "keep-" + name
	}
	for k, v := range map[string]string{
		"BasicIPAddr": "192.0.2.1", "SubMask": "255.255.255.0", "SubnetMask": "255.255.255.0", "IPRouters": "192.0.2.1",
		"MinAddress": "192.0.2.30", "MaxAddress": "192.0.2.199", "ServerEnable": "1", "LeaseTime": "86400",
		"SecEnable": "0", "SecIPAddr": "0.0.0.0", "SecNetMask": "0.0.0.0", "DnsServerSource": "1", "ISPDnsServerSource": "1",
	} {
		m[k] = v
	}
	return m
}

func (b *bindRouter) dhcp() string {
	if b.lan == nil {
		b.lan = lanDefaults()
	}
	var s strings.Builder
	s.WriteString("<FORM NAME=fSubmit ID=fSubmit METHOD='POST' action=>\n")
	for _, name := range lanSettings {
		s.WriteString(field(name, b.lan[name]))
	}
	for _, n := range []string{"IF_ACTION", "IF_INDEX", "IP_Protocol", "IP_URL_IP"} {
		s.WriteString(field(n, ""))
	}
	s.WriteString(field("IPAddr0", "192.0.2.44") + field("MACAddr0", "02:00:00:00:00:44") +
		field("HostName0", "it's a phone") + field("ExpiredTime0", "3600") + field("PhyPortName0", "LAN1") +
		field("IPAddr1", "") + field("MACAddr1", "") + // an empty row, as the real page can have
		field("IF_INSTNUM", "2"))
	s.WriteString("</FORM>\n<script>var session_token = \"42\";</script>")
	return s.String()
}

func (b *bindRouter) setLAN(r *http.Request) {
	if r.PostFormValue("IF_ACTION") != "apply" || r.PostFormValue("_SESSION_TOKEN") != "42" || r.PostFormValue("IP_Protocol") != "IPv4" {
		return
	}
	for _, name := range lanSettings {
		if v := r.PostFormValue(name); v != "NULL" {
			b.lan[name] = v
		}
	}
	if b.damage != "" {
		b.lan[b.damage] = "changed"
	}
}

func (b *bindRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("nextpage") == leasesPage {
		if r.Method == http.MethodPost {
			b.changes++
			b.setLAN(r)
		}
		fmt.Fprint(w, b.dhcp())
		return
	}
	if r.Method != http.MethodPost {
		fmt.Fprint(w, b.bindings("SUCC"))
		return
	}
	b.changes++
	if b.refuse || r.PostFormValue("_SESSION_TOKEN") != "42" {
		fmt.Fprint(w, b.bindings("FAIL"))
		return
	}
	if !b.ignore {
		switch r.PostFormValue("IF_ACTION") {
		case "new":
			if b.max > 0 && len(b.list) >= b.max {
				break // says SUCC, but adds nothing
			}
			b.list = append(b.list, [2]string{r.PostFormValue("IPAddr"), r.PostFormValue("MACAddr")})
		case "apply":
			i, _ := strconv.Atoi(r.PostFormValue("IF_INDEX"))
			b.list[i] = [2]string{r.PostFormValue("IPAddr"), r.PostFormValue("MACAddr")}
		case "delete":
			i, _ := strconv.Atoi(r.PostFormValue("IF_INDEX"))
			b.list = append(b.list[:i:i], b.list[i+1:]...)
		}
	}
	fmt.Fprint(w, b.bindings("SUCC"))
}

func bindClient(t *testing.T, b *bindRouter) *Client {
	t.Helper()
	s := httptest.NewServer(b)
	t.Cleanup(s.Close)
	c, err := New(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func start() *bindRouter {
	return &bindRouter{list: [][2]string{{"192.0.2.2", "02:00:00:00:00:02"}, {"192.0.2.3", "02:00:00:00:00:03"}, {"192.0.2.4", "02:00:00:00:00:04"}}}
}

func TestBindThenUnbind(t *testing.T) {
	r, ctx := start(), context.Background()
	c := bindClient(t, r)
	b, err := NewBinding("192.0.2.44", "02-00-00-00-00-44")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Bind(ctx, b); err != nil {
		t.Fatal(err)
	}
	if got := r.list[3]; got != [2]string{"192.0.2.44", "02:00:00:00:00:44"} {
		t.Fatalf("router stored %v", got)
	}
	// Remove one from the middle: the right entry must go.
	if err := c.Unbind(ctx, netip.MustParseAddr("192.0.2.3")); err != nil {
		t.Fatal(err)
	}
	list, err := c.Bindings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(list), "[{192.0.2.2 02:00:00:00:00:02} {192.0.2.4 02:00:00:00:00:04} {192.0.2.44 02:00:00:00:00:44}]"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestBindConflictsSendNothing(t *testing.T) {
	for name, x := range map[string][3]string{
		"already done":      {"192.0.2.2", "02:00:00:00:00:02", "already bound to 02:00:00:00:00:02"},
		"address taken":     {"192.0.2.2", "02:00:00:00:00:99", "another device"},
		"device taken":      {"192.0.2.99", "02:00:00:00:00:02", "another address"},
		"leased to another": {"192.0.2.44", "02:00:00:00:00:99", "in use by another device"},
		"router itself":     {"192.0.2.1", "02:00:00:00:00:99", "router itself"},
		"other network":     {"198.51.100.5", "02:00:00:00:00:99", "not a usable address"},
		"broadcast":         {"192.0.2.255", "02:00:00:00:00:99", "not a usable address"},
	} {
		t.Run(name, func(t *testing.T) {
			r := start()
			b, err := NewBinding(x[0], x[1])
			if err != nil {
				t.Fatal(err)
			}
			err = bindClient(t, r).Bind(context.Background(), b)
			if err == nil || !strings.Contains(err.Error(), x[2]) {
				t.Fatalf("got %v, want an error with %q", err, x[2])
			}
			if r.changes != 0 {
				t.Fatal("a change was sent to the router")
			}
		})
	}
}

func TestBindReportsFailure(t *testing.T) {
	b, _ := NewBinding("192.0.2.50", "02:00:00:00:00:50")
	r := start()
	r.refuse = true
	if err := bindClient(t, r).Bind(context.Background(), b); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("refused change: got %v", err)
	}
	r = start()
	r.ignore = true
	if err := bindClient(t, r).Bind(context.Background(), b); err == nil || !strings.Contains(err.Error(), "not as expected") {
		t.Errorf("ignored change: got %v", err)
	}
}

func TestUnbindUnknown(t *testing.T) {
	r := start()
	if err := bindClient(t, r).Unbind(context.Background(), netip.MustParseAddr("192.0.2.9")); err == nil || r.changes != 0 {
		t.Fatalf("got %v, %d changes", err, r.changes)
	}
}

func TestDHCP(t *testing.T) {
	d, err := bindClient(t, start()).DHCP(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if d.Router.String() != "192.0.2.1/24" || d.PoolStart.String() != "192.0.2.30" || d.PoolEnd.String() != "192.0.2.199" {
		t.Errorf("got %+v", d)
	}
	want := Lease{netip.MustParseAddr("192.0.2.44"), "02:00:00:00:00:44", "it's a phone", "LAN1", time.Hour}
	if len(d.Leases) != 1 || d.Leases[0] != want {
		t.Errorf("got %+v, want %+v", d.Leases, want)
	}
}

func TestNewBindingRejects(t *testing.T) {
	for _, x := range [][2]string{
		{"192.0.2.300", "02:00:00:00:00:01"}, {"2001:db8::1", "02:00:00:00:00:01"}, {"192.0.2.5", "02:00"},
		{"192.0.2.5", "00:00:00:00:00:00"}, {"192.0.2.5", "ff:ff:ff:ff:ff:ff"}, {"192.0.2.5", "01:00:5e:00:00:01"},
	} {
		if _, err := NewBinding(x[0], x[1]); err == nil {
			t.Errorf("accepted %v", x)
		}
	}
}

func TestRebind(t *testing.T) {
	ip, ctx := netip.MustParseAddr, context.Background()
	r := start()
	if err := bindClient(t, r).Rebind(ctx, ip("192.0.2.3"), ip("192.0.2.60")); err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(r.list), "[[192.0.2.2 02:00:00:00:00:02] [192.0.2.60 02:00:00:00:00:03] [192.0.2.4 02:00:00:00:00:04]]"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	for _, x := range [][2]string{{"192.0.2.9", "192.0.2.61"}, {"192.0.2.2", "192.0.2.4"}, {"192.0.2.2", "192.0.2.2"}, {"192.0.2.2", "192.0.2.44"}} {
		r := start()
		if err := bindClient(t, r).Rebind(ctx, ip(x[0]), ip(x[1])); err == nil || r.changes != 0 {
			t.Errorf("%v: got %v, %d changes", x, err, r.changes)
		}
	}
}

func TestSetPoolKeepsOtherSettings(t *testing.T) {
	r := start()
	if err := bindClient(t, r).SetPool(context.Background(), netip.MustParseAddr("192.0.2.2"), netip.MustParseAddr("192.0.2.199")); err != nil {
		t.Fatal(err)
	}
	want := lanDefaults()
	want["MinAddress"] = "192.0.2.2"
	for name, v := range want {
		if r.lan[name] != v {
			t.Errorf("%s is %q, want %q", name, r.lan[name], v)
		}
	}
}

func TestSetPoolNoticesDamage(t *testing.T) {
	r := start()
	r.damage = "LeaseTime"
	err := bindClient(t, r).SetPool(context.Background(), netip.MustParseAddr("192.0.2.2"), netip.MustParseAddr("192.0.2.199"))
	if err == nil || !strings.Contains(err.Error(), "LeaseTime") {
		t.Fatalf("got %v, want an error about LeaseTime", err)
	}
}

func TestSetPoolRejects(t *testing.T) {
	for name, x := range map[string][2]string{
		"same as now": {"192.0.2.30", "192.0.2.199"}, "backwards": {"192.0.2.99", "192.0.2.50"}, "holds the router": {"192.0.2.1", "192.0.2.50"},
		"other network": {"198.51.100.2", "198.51.100.9"}, "broadcast": {"192.0.2.2", "192.0.2.255"},
	} {
		r := start()
		err := bindClient(t, r).SetPool(context.Background(), netip.MustParseAddr(x[0]), netip.MustParseAddr(x[1]))
		if err == nil || r.changes != 0 {
			t.Errorf("%s: got %v, %d changes", name, err, r.changes)
		}
	}
}

func TestReserve(t *testing.T) {
	ip, ctx := netip.MustParseAddr, context.Background()
	r := start() // has .2 .3 .4 bound and .44 leased
	c := bindClient(t, r)
	r.dhcp()
	r.lan["MinAddress"] = "192.0.2.2"

	if n, err := c.Reserve(ctx, ip("192.0.2.2"), ip("192.0.2.8")); err != nil || n != 4 {
		t.Fatalf("got %d, %v, want 4", n, err)
	}
	// Doing it again finds nothing left to do; leases are never taken.
	if n, err := c.Reserve(ctx, ip("192.0.2.2"), ip("192.0.2.8")); err != nil || n != 0 {
		t.Fatalf("second time: got %d, %v", n, err)
	}
	if n, err := c.Reserve(ctx, ip("192.0.2.44"), ip("192.0.2.44")); err != nil || n != 0 {
		t.Fatalf("leased address: got %d, %v", n, err)
	}

	// A real device takes the place of a reservation, by bind and by rebind.
	b, _ := NewBinding("192.0.2.6", "02:00:00:00:00:66")
	if err := c.Bind(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := c.Rebind(ctx, ip("192.0.2.3"), ip("192.0.2.7")); err != nil {
		t.Fatal(err)
	}
	if err := c.Rebind(ctx, ip("192.0.2.5"), ip("192.0.2.9")); err == nil {
		t.Error("moved a reservation as if it were a device")
	}

	// Giving back removes only reservations.
	if n, err := c.Unreserve(ctx, ip("192.0.2.2"), ip("192.0.2.254")); err != nil || n != 2 {
		t.Fatalf("unreserve: got %d, %v, want 2", n, err)
	}
	list, err := c.Bindings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(list), "[{192.0.2.2 02:00:00:00:00:02} {192.0.2.7 02:00:00:00:00:03} {192.0.2.4 02:00:00:00:00:04} {192.0.2.6 02:00:00:00:00:66}]"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestReserveStopsWhenFull(t *testing.T) {
	r := start()
	r.max = 5
	n, err := bindClient(t, r).Reserve(context.Background(), netip.MustParseAddr("192.0.2.30"), netip.MustParseAddr("192.0.2.40"))
	if n != 2 || err == nil || !strings.Contains(err.Error(), "full at 5") {
		t.Fatalf("got %d, %v", n, err)
	}
	if r.changes != 3 {
		t.Fatalf("sent %d changes, want 3: it must stop at the first failure", r.changes)
	}
}

func TestReserveOutsidePool(t *testing.T) {
	r := start()
	if _, err := bindClient(t, r).Reserve(context.Background(), netip.MustParseAddr("192.0.2.2"), netip.MustParseAddr("192.0.2.40")); err == nil || r.changes != 0 {
		t.Fatalf("got %v, %d changes", err, r.changes)
	}
}

func TestListLimit(t *testing.T) {
	ip, ctx := netip.MustParseAddr, context.Background()
	r := start()
	c := bindClient(t, r)
	if n, err := c.Reserve(ctx, ip("192.0.2.60"), ip("192.0.2.99")); err != nil || n != MaxBindings-3 {
		t.Fatalf("reserve: got %d, %v, want %d", n, err, MaxBindings-3)
	}
	sent := r.changes
	b, _ := NewBinding("192.0.2.120", "02:00:00:00:00:99")
	if err := c.Bind(ctx, b); err == nil || !strings.Contains(err.Error(), "full") || r.changes != sent {
		t.Fatalf("bind on a full list: got %v, %d changes", err, r.changes-sent)
	}
	b.IP = ip("192.0.2.60")
	if err := c.Bind(ctx, b); err != nil {
		t.Fatalf("bind on a reserved address: %v", err)
	}
	if err := c.Rebind(ctx, ip("192.0.2.60"), ip("192.0.2.120")); err != nil {
		t.Fatalf("rebind on a full list: %v", err)
	}
}
