package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/numachang/nuro-f660actl/router"
)

const sampleList = `# Devices

| IP | 機器 | MAC |
| --- | --- | --- |
| 192.0.2.2 | NAS (main) | ` + "`02:00:00:00:00:02`" + ` |
| 192.0.2.3 | （空き） |  |

| IP | ルーターでの名前 | MAC | MAC の種類 | 用途 |
| --- | --- | --- | --- | --- |
| 192.0.2.2 | nas | 02:00:00:00:00:02 | 固有 |  |
| 192.0.2.8 | host | 02-00-00-00-00-08 | 固有 | Printer |
| 192.0.2.9 | other | 02:00:00:00:00:09 | 固有 |  |

02:00:00:00:00:0A Old laptop
# 02:00:00:00:00:0b a comment
`

func TestParseDevices(t *testing.T) {
	d := parseDevices(sampleList)
	want := "map[02:00:00:00:00:02:NAS (main) 02:00:00:00:00:08:Printer 02:00:00:00:00:09: 02:00:00:00:00:0a:Old laptop]"
	if got := fmt.Sprint(d); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if d.isNew("02:00:00:00:00:09") || !d.isNew("02:00:00:00:00:0b") || devices(nil).isNew("02:00:00:00:00:0b") {
		t.Fatal("isNew is wrong")
	}
	if got := d.name(router.Lease{MAC: "02:00:00:00:00:09", HostName: "other"}); got != "other" {
		t.Fatalf("got %q", got)
	}
}

func TestLoadDevices(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, name := range []string{"AppData", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(name, dir)
	}
	t.Setenv("F660ACTL_DEVICES", "")
	if d, err := loadDevices(""); d != nil || err != nil {
		t.Fatalf("no list: got %v, %v", d, err)
	}
	if _, err := loadDevices("missing.md"); err == nil {
		t.Fatal("a list that was asked for is missing, but there was no error")
	}
	file := filepath.Join(dir, "list.txt")
	if err := os.WriteFile(file, []byte("02:00:00:00:00:01 A\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("F660ACTL_DEVICES", file)
	if d, err := loadDevices(""); err != nil || d["02:00:00:00:00:01"] != "A" {
		t.Fatalf("got %v, %v", d, err)
	}
}
