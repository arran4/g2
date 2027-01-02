//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLazyWorldPTYHelper(t *testing.T) {
	if os.Getenv("G2_MAINTENANCE_PTY_HELPER") != "1" {
		return
	}
	file := filepath.Join(filepath.Dir(os.Getenv("MAINT_FAKE_LOG")), "fixture-world")
	lines, err := readWorldFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := runWorldTUI(file, lines); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}
func TestLazyWorldPTY(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "fixture-world")
	old := "cat-portage/other\nsys-apps/portage\nsys-apps/portage-utils\n"
	if err := os.WriteFile(file, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	p := openMaintenancePTYFor(t, root, "TestLazyWorldPTYHelper")
	p.wait(t, 0, "G2 world")
	m := p.mark()
	p.send(t, "/")
	p.wait(t, m, "Filter: _")
	m = p.mark()
	p.send(t, "portage")
	p.wait(t, m, "Filter: portage_")
	m = p.mark()
	p.send(t, "\r")
	p.wait(t, m, "F clears")
	m = p.mark()
	p.send(t, " ")
	p.wait(t, m, "> # sys-apps/portage")
	b, e := os.ReadFile(file)
	if e != nil || string(b) != old {
		t.Fatal("edited before save")
	}
	p.send(t, "s")
	p.exit(t, 0)
	b, e = os.ReadFile(file)
	if e != nil || string(b) != "cat-portage/other\n# sys-apps/portage\nsys-apps/portage-utils\n" {
		t.Fatalf("saved wrong line or reordered: %q %v", b, e)
	}
}
