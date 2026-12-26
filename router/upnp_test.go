package router

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"testing"
)

type upnpRouter struct {
	set    map[string]string
	ignore bool
}

func (u *upnpRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("nextpage") == portsPage {
		fmt.Fprint(w, field("IF_INSTNUM", "1"), field("ExternalPort0", "40000"), field("InternalPort0", "22000"),
			field("InternalClient0", "192.0.2.7"), field("Protocol0", "udp"), field("Description0", "it's mine"))
		return
	}
	if r.Method == http.MethodPost && r.PostFormValue("IF_ACTION") == "apply" && r.PostFormValue("_SESSION_TOKEN") == "42" && !u.ignore {
		for name := range u.set {
			if v := r.PostFormValue(name); v != "NULL" {
				u.set[name] = v
			}
		}
	}
	fmt.Fprint(w, "<FORM NAME=fSubmit ID=fSubmit METHOD='POST' action=>\n")
	for name, v := range u.set {
		fmt.Fprint(w, field(name, v))
	}
	fmt.Fprint(w, field("IF_ACTION", ""), field("IF_ERRORSTR", "SUCC"), "</FORM>\n<script>var session_token = \"42\";</script>")
}

func TestUPnP(t *testing.T) {
	ctx := context.Background()
	u := &upnpRouter{set: map[string]string{"EnableUPnPIGD": "1", "WanName": "IGD.WD1", "LanName": "IGD.LD1", "ADPeriod": "30", "TTL": "4"}}
	s := httptest.NewServer(u)
	defer s.Close()
	c, err := New(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	ports, err := c.Ports(ctx)
	if got, want := fmt.Sprint(ports), "[{40000 UDP 192.0.2.7 22000 it's mine}]"; err != nil || got != want {
		t.Fatalf("got %s, %v, want %s", got, err, want)
	}
	for _, on := range []bool{false, true} {
		if err := c.SetUPnP(ctx, on); err != nil {
			t.Fatal(err)
		}
		if got, err := c.UPnP(ctx); err != nil || got != on {
			t.Fatalf("got %v, %v, want %v", got, err, on)
		}
	}
	if got, want := fmt.Sprint(u.set), "map[ADPeriod:30 EnableUPnPIGD:1 LanName:IGD.LD1 TTL:4 WanName:IGD.WD1]"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	u.ignore = true
	if err := c.SetUPnP(ctx, false); err == nil {
		t.Fatal("reported success although nothing changed")
	}
}

type portRouter struct {
	list   []Port
	ignore bool
}

func (p *portRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && r.PostFormValue("IF_ACTION") == "delete" && r.PostFormValue("_SESSION_TOKEN") == "42" && !p.ignore {
		i, _ := strconv.Atoi(r.PostFormValue("IF_INDEX"))
		p.list = slices.Delete(p.list, i, i+1)
	}
	fmt.Fprint(w, "<FORM NAME=fSubmit ID=fSubmit METHOD='POST' action=>\n", field("IF_ACTION", ""), field("IF_INDEX", "-1"), field("IF_INSTNUM", strconv.Itoa(len(p.list))))
	for i, x := range p.list {
		n := strconv.Itoa(i)
		fmt.Fprint(w, field("ExternalPort"+n, strconv.Itoa(x.External)), field("InternalPort"+n, strconv.Itoa(x.Internal)),
			field("InternalClient"+n, x.Client.String()), field("Protocol"+n, x.Protocol), field("Description"+n, x.Description))
	}
	fmt.Fprint(w, "</FORM>\n<script>var session_token = \"42\";</script>")
}

func TestStalePorts(t *testing.T) {
	ip := netip.MustParseAddr
	list := []Port{
		{40001, "UDP", ip("192.0.2.7"), 41641, "vpn"},
		{40002, "UDP", ip("192.0.2.9"), 41641, "vpn"}, // nobody has .9
		{40003, "UDP", ip("192.0.2.7"), 41641, "vpn"},
		{40004, "TCP", ip("192.0.2.7"), 41641, "vpn"}, // another protocol
		{40005, "UDP", ip("192.0.2.7"), 41641, "vpn"}, // the latest of three
	}
	r := &portRouter{list: slices.Clone(list)}
	s := httptest.NewServer(r)
	defer s.Close()
	c, err := New(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	stale := StalePorts(list, &DHCP{Leases: []Lease{{IP: ip("192.0.2.7")}}})
	for _, p := range stale {
		if err := c.ClosePort(ctx, p.Port); err != nil {
			t.Fatal(err)
		}
	}
	if len(stale) != 3 || !slices.Equal(r.list, []Port{list[3], list[4]}) {
		t.Fatalf("closed %v, left %v", stale, r.list)
	}
	if err := c.ClosePort(ctx, list[0]); err != nil {
		t.Fatalf("closing a port that is gone: %v", err)
	}
	r.ignore = true
	if err := c.ClosePort(ctx, list[3]); err == nil {
		t.Fatal("reported success although the port is still open")
	}
}
