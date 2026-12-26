package main

import "testing"

func TestParseBackupName(t *testing.T) {
	kind, at, ok := parseBackupName("pool-20260102-030405.678.json")
	if !ok || kind != "pool" || at.Format("2006-01-02 15:04:05.000") != "2026-01-02 03:04:05.678" {
		t.Fatalf("got %q, %v, %v", kind, at, ok)
	}
	for _, bad := range []string{"", "pool.json", "pool-20260102.json", "pool-20260102-030405.678.txt", "../x.json"} {
		if _, _, ok := parseBackupName(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}
