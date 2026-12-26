package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/numachang/nuro-f660actl/router"
)

const backupTime = "20060102-150405.000"

func backupDir() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "f660actl", "backup"), err
}

// parseBackupName splits "pool-20060102-150405.000.json".
func parseBackupName(name string) (kind string, at time.Time, ok bool) {
	kind, rest, ok := strings.Cut(strings.TrimSuffix(name, ".json"), "-")
	if !ok || !strings.HasSuffix(name, ".json") {
		return "", at, false
	}
	at, err := time.ParseInLocation(backupTime, rest, time.Local)
	return kind, at, err == nil
}

func listBackups() error {
	dir, err := backupDir()
	if err != nil {
		return err
	}
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) || err == nil && len(files) == 0 {
		fmt.Println("no backups yet")
		return nil
	} else if err != nil {
		return err
	}
	slices.SortFunc(files, func(a, b os.DirEntry) int { // newest first
		_, x, _ := parseBackupName(a.Name())
		_, y, _ := parseBackupName(b.Name())
		return y.Compare(x)
	})
	for _, f := range files {
		if kind, at, ok := parseBackupName(f.Name()); ok {
			note := ""
			if kind == "ports" {
				note = "  (cannot be restored; apps open their ports again)"
			}
			fmt.Printf("%s  %-8s  %s%s\n", at.Format("2006-01-02 15:04:05"), kind, f.Name(), note)
		}
	}
	fmt.Println("\nin", dir)
	return nil
}

// readBackup finds a backup by its name or path and checks its kind.
func readBackup(name string) (kind string, data []byte, err error) {
	kind, _, ok := parseBackupName(filepath.Base(name))
	if !ok {
		return "", nil, fmt.Errorf("%q is not the name of a backup; see \"f660actl backups\"", name)
	}
	if filepath.Base(name) == name {
		dir, err := backupDir()
		if err != nil {
			return "", nil, err
		}
		name = filepath.Join(dir, name)
	}
	data, err = os.ReadFile(name)
	return kind, data, err
}

func restore(ctx context.Context, c *router.Client, kind string, data []byte, apply bool) error {
	decode := func(v any) error {
		if err := json.Unmarshal(data, v); err != nil {
			return fmt.Errorf("the backup is damaged: %w", err)
		}
		return nil
	}
	switch kind {
	case "bindings":
		var want []router.Binding
		if err := decode(&want); err != nil {
			return err
		}
		return restoreBindings(ctx, c, want, apply)
	case "pool":
		var want router.DHCP
		if err := decode(&want); err != nil {
			return err
		}
		return setPool(ctx, c, want.PoolStart, want.PoolEnd, apply)
	case "log":
		var want router.Log
		if err := decode(&want); err != nil {
			return err
		}
		return setLog(ctx, c, want.Enabled, want.Level, apply)
	case "dns":
		var want router.DNS
		if err := decode(&want); err != nil {
			return err
		}
		return setDNS(ctx, c, &want, apply)
	}
	return fmt.Errorf("a backup of %q cannot be restored", kind)
}

func restoreBindings(ctx context.Context, c *router.Client, want []router.Binding, apply bool) error {
	current, err := c.Bindings(ctx)
	if err != nil {
		return err
	}
	dhcp, err := c.DHCP(ctx)
	if err != nil {
		return err
	}
	remove, add, err := router.PlanRestore(want, current, dhcp)
	if err != nil {
		return fmt.Errorf("the backup does not fit any more: %w", err)
	}
	for _, x := range []struct {
		sign string
		list []router.Binding
	}{{"remove", remove}, {"add   ", add}} {
		for _, b := range x.list {
			what := b.MAC
			if b.Reserved() {
				what = "(reserved)"
			}
			fmt.Println(x.sign, b.IP, what)
		}
	}
	if len(remove)+len(add) == 0 {
		fmt.Println("nothing to change")
		return nil
	}
	if !apply {
		fmt.Println("nothing changed; add --apply to do it")
		return nil
	}
	if err := backup("bindings", current); err != nil {
		return err
	}
	if err := c.RestoreBindings(ctx, want); err != nil {
		return err
	}
	fmt.Println("changed")
	return nil
}
