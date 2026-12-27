package router

import (
	"context"
	"errors"
	"html"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

const (
	devicePage = "status_dev_info_t.gch"
	opticsPage = "pon_status_link_info_t.gch"
	wanPage    = "IPv46_status_wan_if_t.gch"
)

// radioPages has one page for each Wi-Fi band.
var radioPages = []string{"net_wlanm_conf1_t.gch", "net_wlanm_conf2_t.gch"}

// TestedSoftware is the firmware that this package was tested with.
const TestedSoftware = "V1.0.10P14N6"

var (
	deviceCellRE = regexp.MustCompile(`<td id="Frm_(ModelName|HardwareVer|SoftwareVer)"[^>]*>([^<]*)</td>`)
	linkStateRE  = regexp.MustCompile(`var LoidState\s*=\s*"(\d+)"`)
	opticsRE     = regexp.MustCompile(`setFont\("Fnt_(RxPower|TxPower|Temp)",\s*parseFloat\s*\((-?\d+)\)/(\d+)\)`)
	wanRowRE     = regexp.MustCompile(`<td class="tdleft">([^<]*)</td>\s*<td class="tdright">([^<]*)</td>`)
)

// Status is the state of the router, its optical link, its connections to the
// internet and its Wi-Fi. It leaves out the serial numbers on purpose.
type Status struct {
	Model       string       `json:"model"`
	Hardware    string       `json:"hardware"`
	Software    string       `json:"software"`
	LinkUp      bool         `json:"link_up"` // the provider has accepted the optical link
	RxPower     float64      `json:"rx_power_dbm"`
	TxPower     float64      `json:"tx_power_dbm"`
	Temperature float64      `json:"temperature_c"` // of the optical module
	Internet    []Connection `json:"internet"`      // empty when the router lists none
	WiFi        []Radio      `json:"wifi"`
}

// Connection is one connection to the internet.
type Connection struct {
	Name        string     `json:"name"`
	IPv4        *Link      `json:"ipv4,omitempty"` // nil when the router does not mention it
	IPv6        *Link      `json:"ipv6,omitempty"`
	IPv4Address netip.Addr `json:"ipv4_address,omitzero"` // private: it leads to this home
}

// Link is the IPv4 or the IPv6 side of a connection.
type Link struct {
	Up     bool `json:"up"`
	Online int  `json:"online_seconds"`
}

// Radio is the router's Wi-Fi on one band.
type Radio struct {
	Band string `json:"band"` // as the router writes it, such as "2.4G"
	On   bool   `json:"on"`
}

// Status reads the router's versions and the state of its optical link, internet
// connections and Wi-Fi.
func (c *Client) Status(ctx context.Context) (*Status, error) {
	device, err := c.Page(ctx, devicePage)
	if err != nil {
		return nil, err
	}
	optics, err := c.Page(ctx, opticsPage)
	if err != nil {
		return nil, err
	}
	s, err := parseStatus(device, optics)
	if err != nil {
		return nil, err
	}
	wan, err := c.Page(ctx, wanPage)
	if err != nil {
		return nil, err
	}
	if s.Internet, err = parseInternet(wan); err != nil {
		return nil, err
	}
	for _, name := range radioPages {
		page, err := c.Page(ctx, name)
		if err != nil {
			return nil, err
		}
		radio, err := parseRadio(page)
		if err != nil {
			return nil, err
		}
		s.WiFi = append(s.WiFi, radio)
	}
	return s, nil
}

// parseInternet reads a page that has only texts in Japanese to go by.
func parseInternet(page string) ([]Connection, error) {
	// The help text is there even when there is no connection to show. That
	// must not be an error: it is when the status is needed most.
	if !strings.Contains(page, "WAN接続の基本情報") {
		return nil, errors.New("the page has no internet connection state; the firmware may differ")
	}
	out := []Connection{}
	for _, m := range wanRowRE.FindAllStringSubmatch(page, -1) {
		label, value := strings.TrimSpace(m[1]), strings.TrimSpace(html.UnescapeString(m[2]))
		if label == "接続名" {
			out = append(out, Connection{Name: value})
		}
		if len(out) == 0 {
			continue
		}
		c := &out[len(out)-1]
		switch label {
		case "IPv4アドレス": // address/netmask
			address, _, _ := strings.Cut(value, "/")
			if ip, err := netip.ParseAddr(address); err == nil && !ip.IsUnspecified() {
				c.IPv4Address = ip
			}
		case "IPv4接続ステータス":
			c.IPv4 = &Link{Up: value == "接続中"}
		case "IPv6接続ステータス":
			c.IPv6 = &Link{Up: value == "接続中"}
		case "IPv4のオンライン時間":
			setOnline(c.IPv4, value)
		case "IPv6のオンライン時間":
			setOnline(c.IPv6, value)
		}
	}
	for _, c := range out {
		if c.IPv4 == nil && c.IPv6 == nil {
			return nil, errors.New("an internet connection has no state; the firmware may differ")
		}
	}
	return out, nil
}

func setOnline(l *Link, value string) {
	if n, err := strconv.Atoi(strings.TrimSuffix(value, "秒")); err == nil && l != nil && l.Up {
		l.Online = n
	}
}

// parseRadio reads RadioStatus, the switch for the whole band. The setting
// called Enable is only for one network name and can be 1 while the radio is off.
func parseRadio(page string) (Radio, error) {
	v := pageValues(page)
	if v["Band"] == "" || (v["RadioStatus"] != "0" && v["RadioStatus"] != "1") {
		return Radio{}, errors.New("the page has no Wi-Fi state; the firmware may differ")
	}
	return Radio{Band: v["Band"], On: v["RadioStatus"] == "1"}, nil
}

func parseStatus(device, optics string) (*Status, error) {
	s := &Status{}
	for _, m := range deviceCellRE.FindAllStringSubmatch(device, -1) {
		value := strings.TrimSpace(html.UnescapeString(m[2]))
		switch m[1] {
		case "ModelName":
			s.Model = value
		case "HardwareVer":
			s.Hardware = value
		case "SoftwareVer":
			s.Software = value
		}
	}
	state, numbers := linkStateRE.FindStringSubmatch(optics), opticsRE.FindAllStringSubmatch(optics, -1)
	if s.Model == "" || s.Software == "" || state == nil || len(numbers) != 3 {
		return nil, errors.New("the page has no router status; the firmware may differ")
	}
	s.LinkUp = state[1] == "1"
	for _, m := range numbers {
		n, err1 := strconv.ParseFloat(m[2], 64)
		by, err2 := strconv.ParseFloat(m[3], 64)
		if err1 != nil || err2 != nil || by == 0 {
			return nil, errors.New("the optical link's numbers are not readable")
		}
		switch m[1] {
		case "RxPower":
			s.RxPower = n / by
		case "TxPower":
			s.TxPower = n / by
		case "Temp":
			s.Temperature = n / by
		}
	}
	return s, nil
}
