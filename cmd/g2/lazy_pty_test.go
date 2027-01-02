//go:build linux

package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLazyPTYHelper(t *testing.T) {
	if os.Getenv("G2_MAINTENANCE_PTY_HELPER") != "1" {
		return
	}
	tterm := &maintenanceTerminal{in: os.Stdin, out: os.Stdout}
	mounts := func() (map[string]lazyMount, error) { return map[string]lazyMount{}, nil }
	d := lazyDiscovery{query: func(program string, args ...string) (string, error) {
		switch program {
		case "portageq":
			if args[0] == "envvar" {
				return "/\n", nil
			}
			return "[gentoo]\nlocation=/var/db/repos/gentoo\nsync-type=rsync\nsync-uri=rsync://fixture\nauto-sync=yes\n", nil
		case "emerge":
			return "world\n", nil
		case "eselect":
			switch strings.Join(args, " ") {
			case "modules list":
				return "Available modules:\n  profile Manage profiles\n", nil
			case "profile help":
				return "Usage: eselect profile action\n  list List profiles\n  set <target> Select profile\n", nil
			case "profile list":
				return "Available profiles:\n  [1] example/current *\n  [2] example/desktop\n", nil
			}
		case "equery":
			return lazyFixtureUse, nil
		}
		return "", fmt.Errorf("unexpected discovery")
	}, mounts: mounts, readFile: func(p string) ([]byte, error) { return nil, fs.ErrNotExist }, readDir: os.ReadDir}
	r := lazyRunner{root: false, out: os.Stdout, mounts: mounts, run: func(program string, args []string) int {
		return foregroundMaintenanceCommand(os.Stdin, os.Stdout, os.Stderr, program, args)
	}}
	if err := runLazyUI(tterm, r, d, func(string) int { return 99 }); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}
func TestLazyPTYDaily(t *testing.T) {
	root := maintenanceFakeCommands(t, "success")
	p := openMaintenancePTYFor(t, root, "TestLazyPTYHelper")
	p.wait(t, 0, "Sync + merge")
	if _, err := os.Stat(filepath.Join(root, "calls")); !os.IsNotExist(err) {
		t.Fatal("opening wizard ran command")
	}
	m := p.mark()
	p.send(t, "1")
	p.wait(t, m, "emerge -avuDNU --with-bdeps=y @world --keep-going=y")
	if _, err := os.Stat(filepath.Join(root, "calls")); !os.IsNotExist(err) {
		t.Fatal("preview ran command")
	}
	m = p.mark()
	p.send(t, "r")
	p.wait(t, m, "SYNC_RUNNING")
	p.wait(t, m, "FOREGROUND_ASK")
	p.send(t, "y\n")
	p.wait(t, m, "Press Enter to return to g2 lazy.")
	m = p.mark()
	p.send(t, "\n")
	p.wait(t, m, "Sync + merge")
	p.send(t, "q")
	p.exit(t, 0)
	b, err := os.ReadFile(filepath.Join(root, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"emerge <--sync>", "emerge <-avuDNU> <--with-bdeps=y> <@world> <--keep-going=y>", "answer <y>"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %q: %s", want, b)
		}
	}
}

func TestLazyPTYEselect(t *testing.T) {
	root := maintenanceFakeCommands(t, "success")
	script := "#!/bin/sh\nset -eu\nprintf 'eselect' >> \"$MAINT_FAKE_LOG\"; printf ' <%s>' \"$@\" >> \"$MAINT_FAKE_LOG\"; printf '\\n' >> \"$MAINT_FAKE_LOG\"\necho PROFILE_CHANGED\n"
	if err := os.WriteFile(filepath.Join(root, "eselect"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	p := openMaintenancePTYFor(t, root, "TestLazyPTYHelper")
	p.wait(t, 0, "Sync + merge")
	m := p.mark()
	p.send(t, "6")
	p.wait(t, m, "Installed eselect modules")
	m = p.mark()
	p.send(t, "\r")
	p.wait(t, m, "Module profile")
	m = p.mark()
	p.send(t, "j\r")
	p.wait(t, m, "example/desktop")
	m = p.mark()
	p.send(t, "j\r")
	p.wait(t, m, "sudo -- eselect profile set 2")
	if _, e := os.Stat(filepath.Join(root, "calls")); !os.IsNotExist(e) {
		t.Fatal("preview changed state")
	}
	m = p.mark()
	p.send(t, "r")
	p.wait(t, m, "PROFILE_CHANGED")
	p.wait(t, m, "Press Enter to return to g2 lazy.")
	m = p.mark()
	p.send(t, "\n")
	p.wait(t, m, "Module profile")
	m = p.mark()
	p.send(t, "\x1b")
	p.wait(t, m, "Installed eselect modules")
	m = p.mark()
	p.send(t, "\x1b")
	p.wait(t, m, "Sync + merge")
	p.send(t, "q")
	p.exit(t, 0)
	b, e := os.ReadFile(filepath.Join(root, "calls"))
	if e != nil || !strings.Contains(string(b), "eselect <profile> <set> <2>") {
		t.Fatalf("%s %v", b, e)
	}
}
