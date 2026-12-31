package main

import (
	"bytes"
	"io"
	"reflect"
	"strings"
	"testing"
)

func testMaintenancePlan(t *testing.T, id, input string) maintenancePlan {
	t.Helper()
	for _, w := range maintenanceWorkflows() {
		if w.id == id {
			p, err := buildMaintenancePlan(w, input)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
	}
	t.Fatalf("unknown workflow %s", id)
	return maintenancePlan{}
}
func testMaintenanceCommands(steps []maintenanceStep, root bool) [][]string {
	var commands [][]string
	for _, s := range steps {
		p, a := maintenanceCommand(s, root)
		commands = append(commands, append([]string{p}, a...))
	}
	return commands
}
func TestMaintenancePlans(t *testing.T) {
	for _, tc := range []struct {
		id, input string
		want      [][]string
	}{
		{"daily", "", [][]string{{"sudo", "--", "emerge", "--sync"}, {"sudo", "--", "emerge", "-avuDNU", "--with-bdeps=y", "@world", "--keep-going=y"}}},
		{"sync-all", "", [][]string{{"sudo", "--", "emaint", "sync", "-A"}}},
		{"sync-repo", "gentoo hyproverlay gentoo", [][]string{{"sudo", "--", "emaint", "sync", "-r", "gentoo"}, {"sudo", "--", "emaint", "sync", "-r", "hyproverlay"}}},
		{"repos", "", [][]string{{"portageq", "get_repos", "/"}}},
		{"world-plan", "", [][]string{{"emerge", "-pvuDNU", "--with-bdeps=y", "@world", "--keep-going=y"}}},
		{"world-check", "", [][]string{{"emaint", "--check", "world"}}},
		{"oneshot", ">=sys-apps/portage-3.0.75::gentoo", [][]string{{"sudo", "--", "emerge", "-av", "--oneshot", ">=sys-apps/portage-3.0.75::gentoo"}}},
		{"portage", "", [][]string{{"sudo", "--", "emerge", "-avu", "--oneshot", "sys-apps/portage"}}},
		{"depclean-plan", "", [][]string{{"emerge", "--pretend", "--verbose", "--depclean"}}},
		{"depclean", "", [][]string{{"sudo", "--", "emerge", "--ask", "--verbose", "--depclean"}}},
		{"preserved", "", [][]string{{"sudo", "--", "emerge", "--ask", "--verbose", "@preserved-rebuild"}}},
		{"news-read", "", [][]string{{"sudo", "--", "eselect", "news", "read"}}},
		{"module-list", "profile", [][]string{{"eselect", "profile", "list"}}},
		{"module-set", "profile default/linux/amd64/23.0", [][]string{{"sudo", "--", "eselect", "profile", "set", "default/linux/amd64/23.0"}}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			p := testMaintenancePlan(t, tc.id, tc.input)
			if got := testMaintenanceCommands(p.steps, false); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q want %q", got, tc.want)
			}
			for _, s := range p.preview {
				if s.privileged {
					t.Fatalf("privileged preview: %+v", s)
				}
			}
		})
	}
	for _, w := range maintenanceWorkflows() {
		input := ""
		if w.prompt != "" {
			switch w.id {
			case "sync-repo":
				input = "gentoo"
			case "module-list", "module-show":
				input = "editor"
			case "module-set":
				input = "editor 2"
			default:
				input = "app-misc/example"
			}
		}
		p, err := buildMaintenancePlan(w, input)
		if err != nil || len(p.steps) == 0 {
			t.Fatalf("unusable workflow %s: %v", w.id, err)
		}
	}
	p := testMaintenancePlan(t, "news-read", "")
	if got := testMaintenanceCommands(p.steps, true); !reflect.DeepEqual(got, [][]string{{"eselect", "news", "read"}}) {
		t.Fatalf("unexpected sudo as root: %q", got)
	}
}
func TestMaintenanceRejectsOptionsAndShellInput(t *testing.T) {
	for _, tc := range []struct{ id, input string }{{"install", "--depclean"}, {"install", "cat/pkg;id"}, {"install", "cat/pkg --ask=n"}, {"install", "/etc/shadow"}, {"sync-repo", "gentoo -A"}, {"sync-repo", "$(whoami)"}, {"module-set", "profile --help"}, {"module-set", "profile 2 ; id"}, {"module-list", "--version"}} {
		for _, w := range maintenanceWorkflows() {
			if w.id == tc.id {
				if _, err := buildMaintenancePlan(w, tc.input); err == nil {
					t.Errorf("accepted %s input %q", tc.id, tc.input)
				}
			}
		}
	}
}
func TestMaintenanceMountDetection(t *testing.T) {
	got := parseMaintenanceMounts("# fake /efi vfat defaults\nUUID=test /boot ext4 noauto 0 2\nUUID=sample /efi vfat noauto 0 2\nUUID=other /boot/efi vfat noauto 0 2\n", "1 0 8:1 / /boot rw - ext4 /dev/mock rw\n2 0 8:2 / /boot/efi rw - vfat /dev/mock2 rw\n")
	want := map[string]maintenanceMountState{"/boot": {true, true}, "/efi": {true, false}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v != %+v", got, want)
	}
}
func TestMaintenanceExecution(t *testing.T) {
	for _, tc := range []struct {
		name, id, input string
		preview, notify bool
		mounts          map[string]bool
		state           map[string]maintenanceMountState
		codes           []int
		want            [][]string
		exit            int
		summary         string
	}{
		{"sync fails, no world", "daily", "", false, true, nil, nil, []int{128, 0}, [][]string{{"sudo", "--", "emerge", "--sync"}, {"notify-send", "G2: Sync and update world", "Failed or interrupted (exit 128)"}}, 128, "Stopped at emerge"},
		{"preview ignores mounts and notification", "daily", "", true, true, map[string]bool{"/boot": true}, nil, []int{0}, [][]string{{"emerge", "-pvuDNU", "--with-bdeps=y", "@world", "--keep-going=y"}}, 0, "exit 0"},
		{"optional mounts checked, already mounted skipped", "world", "", false, false, map[string]bool{"/boot": true, "/efi": true}, map[string]maintenanceMountState{"/boot": {true, true}, "/efi": {true, false}}, []int{0, 0}, [][]string{{"sudo", "--", "mount", "/efi"}, {"sudo", "--", "emerge", "-avuDNU", "--with-bdeps=y", "@world", "--keep-going=y"}}, 0, "exit 0"},
		{"removed mount configuration stops", "world", "", false, false, map[string]bool{"/efi": true}, map[string]maintenanceMountState{}, nil, nil, 1, "Mount configuration unavailable"},
		{"world check reports findings without fixes", "world-check", "", false, false, nil, nil, []int{1}, [][]string{{"emaint", "--check", "world"}}, 1, "Stopped at emaint"},
		{"independent repo exit", "sync-repo", "gentoo hyproverlay guru", false, false, nil, nil, []int{0, 128, 0}, [][]string{{"sudo", "--", "emaint", "sync", "-r", "gentoo"}, {"sudo", "--", "emaint", "sync", "-r", "hyproverlay"}, {"sudo", "--", "emaint", "sync", "-r", "guru"}}, 128, "gentoo:0, hyproverlay:128, guru:0"},
		{"interrupted repo stops", "sync-repo", "gentoo guru", false, false, nil, nil, []int{130}, [][]string{{"sudo", "--", "emaint", "sync", "-r", "gentoo"}}, 130, "gentoo:130"},
		{"notification failure does not change successful result", "news-read", "", false, true, nil, nil, []int{0, 127}, [][]string{{"sudo", "--", "eselect", "news", "read"}, {"notify-send", "G2: Read news", "Commands exited successfully (exit 0)"}}, 0, "exit 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got [][]string
			var out bytes.Buffer
			p := testMaintenancePlan(t, tc.id, tc.input)
			r := maintenanceRunner{out: &out, mountState: func() (map[string]maintenanceMountState, error) {
				if tc.state == nil {
					t.Fatal("unexpected mount probe")
				}
				return tc.state, nil
			}, run: func(program string, args []string) int {
				got = append(got, append([]string{program}, args...))
				if len(got) > len(tc.codes) {
					t.Fatal("unexpected command", got)
				}
				return tc.codes[len(got)-1]
			}}
			result := r.execute(p, tc.preview, tc.mounts, tc.notify)
			if !reflect.DeepEqual(got, tc.want) || result.code != tc.exit || !strings.Contains(result.summary, tc.summary) {
				t.Fatalf("commands %q, result %+v, output %s", got, result, out.String())
			}
		})
	}
}

type maintenanceBrokenWriter struct{}

func (maintenanceBrokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestMaintenanceDiagnosticWriteFailurePreservesCommandResult(t *testing.T) {
	for _, code := range []int{0, 128, 130} {
		calls := 0
		r := maintenanceRunner{out: maintenanceBrokenWriter{}, run: func(program string, args []string) int {
			calls++
			if program != "emaint" || !reflect.DeepEqual(args, []string{"--check", "world"}) {
				t.Fatalf("unexpected command: %s %q", program, args)
			}
			return code
		}}
		result := r.execute(testMaintenancePlan(t, "world-check", ""), false, nil, false)
		if calls != 1 || result.code != code {
			t.Fatalf("diagnostic write changed workflow result: calls=%d result=%+v", calls, result)
		}
	}
}
