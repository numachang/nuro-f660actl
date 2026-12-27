package router

import (
	"fmt"
	"slices"
	"testing"
)

func TestParseStatus(t *testing.T) {
	device := `<td id="Frm_ModelName" name="Frm_ModelName" class="tdright">&#70;&#54;&#54;&#48;&#65;</td>
<td id="Frm_SerialNumber" name="Frm_SerialNumber" class="tdright">SECRET</td>
<td id="Frm_HardwareVer" name="Frm_HardwareVer" class="tdright">&#86;&#49;</td>
<td id="Frm_SoftwareVer" name="Frm_SoftwareVer" class="tdright">&#86;&#50;&#32;</td>`
	optics := `var LoidState = "1";
setFont("Fnt_RxPower", parseFloat (-215000)/10000);
	setFont("Fnt_TxPower", parseFloat (25000)/10000);
	setFont("Fnt_Volt",         parseFloat (3300)/1000);
	setFont("Fnt_Temp",       parseFloat (40500)/1000);       `
	s, err := parseStatus(device, optics)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(*s), "{F660A V1 V2 true -21.5 2.5 40.5 [] []}"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if _, err := parseStatus(device, "<html>"); err == nil {
		t.Fatal("accepted a page without the link state")
	}
}

func TestParseInternet(t *testing.T) {
	const help = "<td>WAN接続の基本情報を表示する</td>"
	row := func(label, value string) string {
		return fmt.Sprintf("<tr class=\"blue_1\">\n\n<td class=\"tdleft\">%s</td>\n\n<td class=\"tdright\">%s</td>\n</tr>\n", label, value)
	}
	got, err := parseInternet(help + row("モード", "IP") + row("接続名", "&#119;&#97;&#110;") +
		row("IPv4アドレス", "192.0.2.9/255.255.255.0") + row("IPv4接続ステータス", "接続中") + row("IPv4のオンライン時間", "90061秒") +
		row("IPv6接続ステータス", "切断") + row("IPv6のオンライン時間", "5秒") +
		row("接続名", "second") + row("IPv4アドレス", "0.0.0.0/0.0.0.0") + row("IPv4接続ステータス", ""))
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if c := got[0]; c.Name != "wan" || c.IPv4Address.String() != "192.0.2.9" || *c.IPv4 != (Link{true, 90061}) || *c.IPv6 != (Link{}) {
		t.Errorf("first: got %+v, %+v, %+v", c, *c.IPv4, *c.IPv6)
	}
	if c := got[1]; c.IPv4Address.IsValid() || *c.IPv4 != (Link{}) || c.IPv6 != nil {
		t.Errorf("second: got %+v", c)
	}
	if got, err := parseInternet(help); err != nil || got == nil || len(got) != 0 {
		t.Errorf("no connection: got %v, %v", got, err)
	}
	for _, bad := range []string{"<html>", help + row("接続名", "wan")} {
		if _, err := parseInternet(bad); err == nil {
			t.Error("accepted a page without the connection state")
		}
	}
}

func TestParseRadio(t *testing.T) {
	// The router writes empty defaults first.
	page := func(band, status string) string {
		return field("RadioStatus", "") + field("Band", "") + field("Enable", "1") + field("RadioStatus", status) + field("Band", band)
	}
	for status, on := range map[string]bool{"0": false, "1": true} {
		got, err := parseRadio(page("2.4G", status))
		if want := (Radio{Band: "2.4G", On: on}); err != nil || got != want {
			t.Errorf("RadioStatus %s: got %+v, %v", status, got, err)
		}
	}
	for _, bad := range []string{"<html>", page("5G", ""), page("", "1")} {
		if _, err := parseRadio(bad); err == nil {
			t.Error("accepted a page without the Wi-Fi state")
		}
	}
}

func TestLogAtLeast(t *testing.T) {
	l := &Log{Lines: []string{"Model:X;", "2026-01-01T00:00:00Z [Error] a", "2026-01-01T00:00:01Z [Informational] b", "2026-01-01T00:00:02Z [Warning] c [Error] d"}}
	for level, want := range map[string][]int{"error": {1}, "warning": {1, 3}, "debug": {1, 2, 3}, "alert": {}} {
		got, err := l.AtLeast(level)
		if err != nil || len(got) != len(want) {
			t.Fatalf("%s: got %q, %v", level, got, err)
		}
		for i, n := range want {
			if got[i] != l.Lines[n] {
				t.Errorf("%s: got %q", level, got[i])
			}
		}
	}
	if _, err := l.AtLeast("loud"); err == nil || !slices.Contains(LogLevels, "info") {
		t.Fatal("accepted an unknown level")
	}
}
