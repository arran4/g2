//go:build linux

package main

import (
	"fmt"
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
			return "[gentoo]\nlocation=/var/db/repos/gentoo\nsync-type=rsync\nsync-uri=rsync://fixture\nauto-sync=yes\n", nil
		case "emerge":
			return "world\n", nil
		}
		return "", fmt.Errorf("unexpected discovery")
	}, mounts: mounts}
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
