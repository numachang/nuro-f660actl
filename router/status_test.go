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
	if got, want := fmt.Sprint(*s), "{F660A V1 V2 true -21.5 2.5 40.5}"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if _, err := parseStatus(device, "<html>"); err == nil {
		t.Fatal("accepted a page without the link state")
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
