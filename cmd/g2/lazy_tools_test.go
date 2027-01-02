package main

import (
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
)

const lazyFixtureUse = " * Found these USE flags for app-misc/example-1:\n U I\n + - foo : First description\n             wrapped continuation\n M M bar : Masked\n F F baz : Forced\n - + quux : Another flag\n"

func TestLazyUseParse(t *testing.T) {
	f := lazyParseUse(lazyFixtureUse)
	if len(f) != 4 || f[2].name != "foo" || f[2].effective != "+" || !strings.Contains(f[2].description, "wrapped continuation") {
		t.Fatalf("%+v", f)
	}
	original := []byte(lazyUseHeader + "app-misc/other separate\napp-misc/example -quux\n")
	data, e := lazyParseUseData(original)
	if e != nil {
		t.Fatal(e)
	}
	data["app-misc/example"]["foo"] = "+"
	if got := string(lazyUseBytes(data)); got != lazyUseHeader+"app-misc/example -quux foo\napp-misc/other separate\n" {
		t.Fatal(got)
	}
	if _, e := lazyParseUseData([]byte("app-misc/foo x\n")); e == nil {
		t.Fatal("unmanaged file accepted")
	}
	if _, e := lazyParseUseData([]byte(lazyUseHeader + "app-misc/foo x -x\n")); e == nil {
		t.Fatal("duplicate flag accepted")
	}
}
func TestLazyUseUI(t *testing.T) {
	original := []byte(lazyUseHeader + "app-misc/example -quux\n")
	d := lazyDiscovery{query: func(p string, a ...string) (string, error) {
		if p == "portageq" {
			return "/\n", nil
		}
		if p == "equery" {
			return lazyFixtureUse, nil
		}
		return "", errors.New("unexpected")
	}, readFile: func(string) ([]byte, error) { return original, nil }}
	u := lazyUI{screen: "options", self: "/usr/bin/g2", discovery: d}
	u.openUse("app-misc/example")
	if _, e := u.currentPlan(); e == nil {
		t.Fatal("no change created command")
	}
	for _, r := range u.groups()[0].rows {
		switch r.label {
		case "bar", "baz":
			if r.toggleFn != nil {
				t.Fatal("locked flag editable")
			}
		case "foo":
			r.toggleFn()
		}
	}
	p, e := u.currentPlan()
	if e != nil {
		t.Fatal(e)
	}
	_, args := maintenanceCommand(p.merge[0], false)
	want := []string{"--", "/usr/bin/g2", "lazy-use-apply", lazyUseHash(original), "app-misc/example", "-quux", "foo"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("%q want %q", args, want)
	}
	if e := u.reverifyTool(p); e != nil {
		t.Fatal(e)
	}
	original = []byte(lazyUseHeader + "app-misc/example quux\n")
	if e := u.reverifyTool(p); e == nil {
		t.Fatal("stale file accepted")
	}
}
func TestLazyUseUnsupportedRoot(t *testing.T) {
	d := lazyDiscovery{query: func(string, ...string) (string, error) { return "/different", nil }, readFile: func(string) ([]byte, error) { t.Fatal("nonstandard root read"); return nil, fs.ErrNotExist }}
	if _, _, e := lazyReadUse(d); e == nil {
		t.Fatal("nonstandard root accepted")
	}
}
func TestLazyEselectDiscovery(t *testing.T) {
	mods := lazyEselectModules("Available modules:\n  profile  Manage profile\n  news  Read news\n  [3] editor Select editor\n")
	if !reflect.DeepEqual(mods, []string{"profile", "news", "editor"}) {
		t.Fatalf("%q", mods)
	}
	help := "Usage: eselect profile action\n  list  Display profiles\n  set <target> Set profile\n"
	list := "Available profiles:\n  [1] default/linux/amd64 *\n  [2] default/linux/amd64/desktop\n"
	d := lazyDiscovery{query: func(p string, args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "modules list":
			return "Available modules:\n  profile Manage profile\n", nil
		case "profile help":
			return help, nil
		case "profile list":
			return list, nil
		}
		return "", errors.New("unknown")
	}}
	u := lazyUI{screen: "home", discovery: d}
	u.openEselect()
	u.openModule("profile")
	for _, r := range u.groups()[0].rows {
		if r.label == "read" || r.label == "show" {
			t.Fatal("unsupported action exposed")
		}
	}
	u.selectEselect("set")
	u.groups()[0].rows[1].selectFn()
	p, e := u.currentPlan()
	if e != nil {
		t.Fatal(e)
	}
	cmd, args := maintenanceCommand(p.merge[0], false)
	if cmd != "sudo" || !reflect.DeepEqual(args, []string{"--", "eselect", "profile", "set", "2"}) {
		t.Fatalf("%s %q", cmd, args)
	}
	if e := u.reverifyTool(p); e != nil {
		t.Fatal(e)
	}
	list = "Available profiles:\n [2] other\n"
	if e := u.reverifyTool(p); e == nil {
		t.Fatal("stale module choice accepted")
	}
}
