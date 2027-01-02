package main

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func lazyFixtureInventory() lazyInventory {
	return lazyInventory{sets: []string{"@world", "@selected", "@module-rebuild", "@custom"}, repos: map[string]lazyRepo{"gentoo": {name: "gentoo", location: "/repos/gentoo", syncable: true, auto: true}, "local": {name: "local", location: "/repos/local"}, "other": {name: "other", location: "/repos/other", syncable: true}}, mounts: map[string]lazyMount{"/boot": {target: "/boot", source: "LABEL=boot"}, "/efi": {target: "/efi", source: "LABEL=efi", identity: "preexisting"}}}
}
func TestLazyPlanProfiles(t *testing.T) {
	h := lazyFixtureInventory()
	for _, tc := range []struct {
		kind   string
		target string
		want   []string
	}{{"daily", "@world", []string{"sudo -- emerge --sync", "sudo -- emerge -avuDNU --with-bdeps=y @world --keep-going=y"}}, {"update", "@module-rebuild", []string{"sudo -- emerge -avuDNU --with-bdeps=y @module-rebuild --keep-going=y"}}, {"install", "sys-apps/portage", []string{"sudo -- emerge -av sys-apps/portage"}}} {
		s := lazyDefaults(tc.kind)
		s.targets = []string{tc.target}
		p, err := lazyBuildPlan(s, h)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(p.display(false), tc.want) {
			t.Fatalf("%s: %v", tc.kind, p.display(false))
		}
	}
	s := lazyDefaults("install")
	s.targets = []string{"sys-apps/portage", "app-misc/example"}
	s.unmask = "continue"
	s.oneshot = true
	s.depth = "3"
	p, err := lazyBuildPlan(s, h)
	if err != nil {
		t.Fatal(err)
	}
	want := "sudo -- emerge -av --deep=3 --oneshot --autounmask=y --autounmask-write=y --autounmask-continue=y sys-apps/portage app-misc/example"
	if got := p.display(false); !reflect.DeepEqual(got, []string{want}) {
		t.Fatal(got)
	}
	for _, bad := range []string{"@world", "--sync", "app-misc/foo;echo"} {
		s.targets = []string{bad}
		if _, err := lazyBuildPlan(s, h); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	s = lazyDefaults("update")
	s.targets = []string{"@missing"}
	if _, err := lazyBuildPlan(s, h); err == nil {
		t.Fatal("undiscovered set accepted")
	}
	s = lazyDefaults("daily")
	s.sync = "selected"
	s.repositories = []string{"local"}
	if _, err := lazyBuildPlan(s, h); err == nil {
		t.Fatal("non-syncable repo accepted")
	}
	s.repositories = []string{"gentoo", "other"}
	s.mounts = []string{"/efi"}
	if _, err := lazyBuildPlan(s, h); err == nil {
		t.Fatal("pre-existing mount selected")
	}
}
func TestLazyMountCleanupAndSyncFailure(t *testing.T) {
	h := lazyFixtureInventory()
	s := lazyDefaults("daily")
	s.sync = "selected"
	s.repositories = []string{"gentoo", "other"}
	s.mounts = []string{"/boot"}
	p, err := lazyBuildPlan(s, h)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                                  string
		syncFail, mergeFail, changed, approve bool
		want                                  []string
		code                                  int
	}{{"sync failed still reports others", true, false, false, true, []string{"emaint sync -r gentoo", "emaint sync -r other"}, 2}, {"mount cleanup after merge failure", false, true, false, true, []string{"emaint sync -r gentoo", "emaint sync -r other", "mount /boot", "emerge -avuDNU --with-bdeps=y @world --keep-going=y", "umount /boot"}, 7}, {"changed identity not unmounted", false, false, true, true, []string{"emaint sync -r gentoo", "emaint sync -r other", "mount /boot", "emerge -avuDNU --with-bdeps=y @world --keep-going=y"}, 0}, {"user declines cleanup", false, false, false, false, []string{"emaint sync -r gentoo", "emaint sync -r other", "mount /boot", "emerge -avuDNU --with-bdeps=y @world --keep-going=y"}, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			state := lazyFixtureInventory().mounts
			var log []string
			var out bytes.Buffer
			r := lazyRunner{root: true, out: &out, mounts: func() (map[string]lazyMount, error) { return state, nil }, confirmUnmount: func(m lazyMount) bool { return tc.approve }, run: func(program string, args []string) int {
				log = append(log, program+" "+strings.Join(args, " "))
				if program == "emaint" && args[2] == "gentoo" && tc.syncFail {
					return 2
				}
				if program == "mount" {
					m := state["/boot"]
					m.identity = "ours"
					state["/boot"] = m
				}
				if program == "emerge" {
					if tc.changed {
						m := state["/boot"]
						m.identity = "other"
						state["/boot"] = m
					}
					if tc.mergeFail {
						return 7
					}
				}
				if program == "umount" {
					m := state["/boot"]
					m.identity = ""
					state["/boot"] = m
				}
				return 0
			}}
			res := r.execute(p)
			if res.code != tc.code || !reflect.DeepEqual(log, tc.want) {
				t.Fatalf("%v, code %d; output %s", log, res.code, out.String())
			}
			if state["/efi"].identity != "preexisting" {
				t.Fatal("preexisting EFI changed")
			}
		})
	}
}
func TestLazyInventoryParsers(t *testing.T) {
	repos := lazyParseRepos("[gentoo]\nlocation = /repos/gentoo\nsync-uri = https://example.invalid/repo\nsync-type = git\nauto-sync = true\n[local]\nlocation=/repos/local\n")
	if !repos["gentoo"].syncable || !repos["gentoo"].auto || repos["local"].syncable {
		t.Fatal(repos)
	}
	if got := lazyParseSets("world\n@module-rebuild\ncustom\nworld\nnot a set\n"); !reflect.DeepEqual(got, []string{"@custom", "@module-rebuild", "@world"}) {
		t.Fatal(got)
	}
	mounts := lazyMounts("LABEL=boot /boot vfat defaults 0 0\nLABEL=efi /boot/efi vfat defaults 0 0", "15 1 8:1 / /boot/efi rw - vfat /dev/sda1 rw\n")
	if mounts["/boot"].source != "LABEL=boot" || mounts["/boot"].identity != "" || mounts["/boot/efi"].identity == "" {
		t.Fatal(mounts)
	}
}
func TestLazyUIStateAndPreview(t *testing.T) {
	fixture := lazyFixtureInventory()
	d := lazyDiscovery{query: func(program string, args ...string) (string, error) {
		switch program {
		case "portageq":
			return "[gentoo]\nlocation=/repos/gentoo\nsync-uri=https://example.invalid\nsync-type=git\n", nil
		case "emerge":
			return "world\nmodule-rebuild\n", nil
		}
		return "", errors.New("unexpected")
	}, mounts: func() (map[string]lazyMount, error) { return fixture.mounts, nil }}
	u := lazyUI{screen: "home", discovery: d, root: true}
	if run, _ := u.key("1"); run {
		t.Fatal("opening executed")
	}
	if u.screen != "options" {
		t.Fatal(u.screen)
	}
	for _, size := range [][2]int{{100, 32}, {80, 24}, {40, 12}} {
		screen, can := u.render(size[0], size[1])
		lines := strings.Split(strings.TrimSuffix(screen, "\r\n"), "\r\n")
		if len(lines) > size[1] {
			t.Fatalf("%dx%d output %d rows", size[0], size[1], len(lines))
		}
		for _, line := range lines {
			if lazyCellWidth(line) > size[0] {
				t.Fatal("overflow", line)
			}
		}
		if size[0] >= 80 && (!can || !strings.Contains(screen, "emerge -avuDNU --with-bdeps=y @world --keep-going=y")) {
			t.Fatal(screen)
		}
	}
	u.key("t")
	if u.screen != "target" {
		t.Fatal(u.screen)
	}
	u.row = 0
	u.key("enter")
	if u.screen != "options" || !reflect.DeepEqual(u.settings.targets, []string{"@module-rebuild"}) {
		t.Fatal(u.settings)
	}
	u.key("x")
	if u.screen != "unmask" {
		t.Fatal(u.screen)
	}
	u.key("5")
	if u.settings.unmask != "continue" || u.screen != "options" {
		t.Fatal(u.settings)
	}
	if run, _ := u.key("r"); !run {
		t.Fatal("explicit run not triggered")
	}
	u.key("escape")
	if u.screen != "home" {
		t.Fatal(u.screen)
	}
}
