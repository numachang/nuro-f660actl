package router

import (
	"context"
	"errors"
	"html"
	"regexp"
	"strconv"
	"strings"
)

const (
	devicePage = "status_dev_info_t.gch"
	opticsPage = "pon_status_link_info_t.gch"
)

// TestedSoftware is the firmware that this package was tested with.
const TestedSoftware = "V1.0.10P14N6"

var (
	deviceCellRE = regexp.MustCompile(`<td id="Frm_(ModelName|HardwareVer|SoftwareVer)"[^>]*>([^<]*)</td>`)
	linkStateRE  = regexp.MustCompile(`var LoidState\s*=\s*"(\d+)"`)
	opticsRE     = regexp.MustCompile(`setFont\("Fnt_(RxPower|TxPower|Temp)",\s*parseFloat\s*\((-?\d+)\)/(\d+)\)`)
)

// Status is the state of the router and its optical link. It leaves out the
// serial numbers on purpose.
type Status struct {
	Model       string  `json:"model"`
	Hardware    string  `json:"hardware"`
	Software    string  `json:"software"`
	LinkUp      bool    `json:"link_up"` // the provider has accepted the optical link
	RxPower     float64 `json:"rx_power_dbm"`
	TxPower     float64 `json:"tx_power_dbm"`
	Temperature float64 `json:"temperature_c"` // of the optical module
}

// Status reads the router's versions and the state of its optical link.
func (c *Client) Status(ctx context.Context) (*Status, error) {
	device, err := c.Page(ctx, devicePage)
	if err != nil {
		return nil, err
	}
	optics, err := c.Page(ctx, opticsPage)
	if err != nil {
		return nil, err
	}
	return parseStatus(device, optics)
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
