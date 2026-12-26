package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/numachang/nuro-f660actl/router"
)

// devices maps MAC addresses to the names that the user gave them. An empty
// name means that the device is known but has no name. It is nil when there
// is no list.
type devices map[string]string

// loadDevices reads the user's list: path, or else F660ACTL_DEVICES, or else
// the first of the usual places that exists.
func loadDevices(path string) (devices, error) {
	if path == "" {
		path = os.Getenv("F660ACTL_DEVICES")
	}
	places := []string{path}
	if path == "" {
		places = []string{filepath.Join("docs", ".local", "devices.md")}
		if dir, err := os.UserConfigDir(); err == nil {
			places = append(places, filepath.Join(dir, "f660actl", "devices.md"))
		}
	}
	for _, place := range places {
		text, err := os.ReadFile(place)
		if path == "" && errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, fmt.Errorf("device list: %w", err)
		}
		d := parseDevices(string(text))
		if len(d) == 0 {
			return nil, fmt.Errorf("device list %s has no MAC addresses", place)
		}
		return d, nil
	}
	return nil, nil
}

// nameColumns are the headings of a table column with names, best first.
var nameColumns = []string{"name", "名前", "用途", "機器"}

// parseDevices reads Markdown tables that have a MAC column and a column from
// nameColumns, and lines of the form "02:00:00:00:00:01 name".
func parseDevices(text string) devices {
	d := devices{}
	add := func(mac, name string) {
		hw, err := net.ParseMAC(strings.Trim(strings.TrimSpace(mac), "`"))
		if err != nil {
			return
		}
		if name = strings.TrimSpace(name); name != "" || d[hw.String()] == "" {
			d[hw.String()] = name
		}
	}
	macCol, nameCol := -1, -1
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			macCol = -1
			if mac, name, _ := strings.Cut(line, " "); !strings.HasPrefix(line, "#") {
				add(mac, name)
			}
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if i := slices.IndexFunc(cells, func(s string) bool { return strings.EqualFold(s, "MAC") }); i >= 0 {
			macCol, nameCol = i, -1
			for _, heading := range nameColumns {
				if nameCol < 0 {
					nameCol = slices.IndexFunc(cells, func(s string) bool { return strings.EqualFold(s, heading) })
				}
			}
			continue
		}
		if macCol >= 0 && macCol < len(cells) {
			name := ""
			if nameCol >= 0 && nameCol < len(cells) {
				name = cells[nameCol]
			}
			add(cells[macCol], name)
		}
	}
	return d
}

func (d devices) isNew(mac string) bool {
	_, ok := d[mac]
	return d != nil && !ok
}

// name is the user's name for a device, or else the one it reports itself.
func (d devices) name(l router.Lease) string {
	if n := d[l.MAC]; n != "" {
		return printable(n)
	}
	return printable(l.HostName)
}

// randomMAC tells whether a device made its MAC address up, as phones do. It
// can change, so such a device can look new although it is not.
func randomMAC(mac string) bool {
	hw, err := net.ParseMAC(mac)
	return err == nil && hw[0]&2 != 0
}
