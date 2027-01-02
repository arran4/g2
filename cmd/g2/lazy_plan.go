package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// One typed plan is displayed and executed. No simulation or shell string.
type lazySettings struct {
	kind, sync                                                   string
	targets, repositories                                        []string
	ask, verbose, update, newuse, changed, keep, oneshot, notify bool
	depth, bdeps, unmask                                         string
	mounts                                                       []string
}

func lazyDefaults(kind string) lazySettings {
	s := lazySettings{kind: kind, sync: "none", ask: true, verbose: true, depth: "off", bdeps: "default", unmask: "default"}
	if kind == "daily" || kind == "update" {
		s.update, s.newuse, s.changed, s.keep = true, true, true, true
		s.depth, s.bdeps = "all", "y"
		s.targets = []string{"@world"}
	}
	if kind == "daily" || kind == "sync" {
		s.sync = "normal"
	}
	return s
}
func (s *lazySettings) preset(usual bool) {
	targets, repos, mounts, mode, kind, notify := s.targets, s.repositories, s.mounts, s.sync, s.kind, s.notify
	*s = lazyDefaults("install")
	s.kind, s.targets, s.repositories, s.mounts, s.sync, s.notify = kind, targets, repos, mounts, mode, notify
	if usual {
		s.update, s.newuse, s.changed, s.keep = true, true, true, true
		s.depth, s.bdeps = "all", "y"
	}
}

type lazyPlan struct {
	sync, merge []maintenanceStep
	mounts      []lazyMount
	notify      bool
	title       string
}

func lazyEmergeArgs(s lazySettings) ([]string, error) {
	if len(s.targets) == 0 {
		return nil, errors.New("choose a target")
	}
	for _, target := range s.targets {
		if strings.HasPrefix(target, "@") {
			if s.kind == "install" || len(s.targets) != 1 || !maintenanceName.MatchString(strings.TrimPrefix(target, "@")) {
				return nil, errors.New("choose one valid update set or package atoms; install requires packages")
			}
		} else if !maintenanceAtom.MatchString(target) {
			return nil, fmt.Errorf("invalid package atom %q", target)
		}
	}
	var short strings.Builder
	for _, f := range []struct {
		on   bool
		flag string
	}{{s.ask, "a"}, {s.verbose, "v"}, {s.update, "u"}, {s.depth == "all", "D"}, {s.newuse, "N"}, {s.changed, "U"}} {
		if f.on {
			short.WriteString(f.flag)
		}
	}
	var args []string
	if short.Len() > 0 {
		args = append(args, "-"+short.String())
	}
	if s.depth != "off" && s.depth != "all" {
		n, e := strconv.Atoi(s.depth)
		if e != nil || n < 1 || n > 10000 {
			return nil, errors.New("choose a positive dependency depth")
		}
		args = append(args, "--deep="+strconv.Itoa(n))
	}
	switch s.bdeps {
	case "default":
	case "y", "n":
		args = append(args, "--with-bdeps="+s.bdeps)
	default:
		return nil, errors.New("invalid build-dependency policy")
	}
	if s.oneshot {
		args = append(args, "--oneshot")
	}
	switch s.unmask {
	case "default":
	case "disable":
		args = append(args, "--autounmask=n")
	case "propose":
		args = append(args, "--autounmask=y", "--autounmask-write=n", "--autounmask-continue=n")
	case "write":
		args = append(args, "--autounmask=y", "--autounmask-write=y", "--autounmask-continue=n")
	case "continue":
		args = append(args, "--autounmask=y", "--autounmask-write=y", "--autounmask-continue=y")
	default:
		return nil, errors.New("invalid automatic unmask policy")
	}
	args = append(args, s.targets...)
	if s.keep {
		args = append(args, "--keep-going=y")
	}
	return args, nil
}
func lazyBuildPlan(s lazySettings, host lazyInventory) (lazyPlan, error) {
	p := lazyPlan{notify: s.notify, title: s.kind}
	switch s.sync {
	case "none":
	case "normal":
		p.sync = append(p.sync, maintenanceStepFor(true, "emerge", "--sync"))
	case "all":
		p.sync = append(p.sync, maintenanceStepFor(true, "emaint", "sync", "-A"))
	case "selected":
		if len(s.repositories) == 0 {
			return p, errors.New("choose at least one syncable repository")
		}
		for _, name := range s.repositories {
			r, ok := host.repos[name]
			if !ok || !r.syncable {
				return p, fmt.Errorf("repository %q is absent or not syncable", name)
			}
			p.sync = append(p.sync, maintenanceStepFor(true, "emaint", "sync", "-r", name))
		}
	default:
		return p, errors.New("invalid sync mode")
	}
	switch s.kind {
	case "daily", "update", "install":
		for _, target := range s.targets {
			if strings.HasPrefix(target, "@") && !slices.Contains(host.sets, target) {
				return p, fmt.Errorf("set %s was not discovered; refresh targets", target)
			}
		}
		args, err := lazyEmergeArgs(s)
		if err != nil {
			return p, err
		}
		p.merge = []maintenanceStep{maintenanceStepFor(true, "emerge", args...)}
		for _, target := range s.mounts {
			m, ok := host.mounts[target]
			if !ok || m.source == "" || m.identity != "" {
				return p, fmt.Errorf("mount %s is not configured and unmounted", target)
			}
			p.mounts = append(p.mounts, m)
		}
	case "sync":
		if len(p.sync) == 0 {
			return p, errors.New("choose a sync mode")
		}
	case "dispatch":
		if len(p.sync) != 0 {
			return p, errors.New("dispatch-conf cannot sync")
		}
		p.merge = []maintenanceStep{maintenanceStepFor(true, "dispatch-conf")}
	default:
		return p, errors.New("choose a workflow")
	}
	return p, nil
}
func (p lazyPlan) display(root bool) []string {
	var rows []string
	for _, s := range p.sync {
		rows = append(rows, displayMaintenanceStep(s, root))
	}
	for _, m := range p.mounts {
		rows = append(rows, displayMaintenanceStep(maintenanceStepFor(true, "mount", m.target), root)+" (if still unmounted)")
	}
	for _, s := range p.merge {
		rows = append(rows, displayMaintenanceStep(s, root))
	}
	for i := len(p.mounts) - 1; i >= 0; i-- {
		rows = append(rows, displayMaintenanceStep(maintenanceStepFor(true, "umount", p.mounts[i].target), root)+" (only our mount; ask after)")
	}
	if p.notify && !root {
		rows = append(rows, "notify-send (actual success/failure)")
	}
	return rows
}

// Cleanup is attempted only after explicit approval and a second exact mount
// identity check. Even a failed sync/mount/merge cannot unmount an existing FS.
type lazyRunner struct {
	root           bool
	out            io.Writer
	run            func(string, []string) int
	mounts         func() (map[string]lazyMount, error)
	confirmUnmount func(lazyMount) bool
}

func (r lazyRunner) execute(p lazyPlan) maintenanceResult {
	result := maintenanceResult{summary: "Commands exited successfully (exit 0)"}
	run := func(s maintenanceStep) int {
		_, _ = fmt.Fprintln(r.out, "$", displayMaintenanceStep(s, r.root))
		cmd, args := maintenanceCommand(s, r.root)
		code := r.run(cmd, args)
		_, _ = fmt.Fprintf(r.out, "Exit %d: %s\n", code, displayMaintenanceStep(s, r.root))
		return code
	}
	fail := func(code int, what string) {
		if result.code == 0 || code == 130 {
			result.code = code
			result.summary = fmt.Sprintf("Stopped at %s (exit %d)", what, code)
		}
	}
	for _, s := range p.sync {
		if code := run(s); code != 0 {
			fail(code, s.program)
			if code == 130 {
				break
			}
		}
	}
	var ours []lazyMount
	if result.code == 0 {
		for _, wanted := range p.mounts {
			state, err := r.mounts()
			m, ok := state[wanted.target]
			if err != nil || !ok || m.source != wanted.source {
				fail(1, "changed mount configuration "+wanted.target)
				break
			}
			if m.identity != "" {
				_, _ = fmt.Fprintln(r.out, "Already mounted; leaving untouched:", m.target)
				continue
			}
			code := run(maintenanceStepFor(true, "mount", wanted.target))
			if code != 0 {
				fail(code, "mount "+wanted.target)
				break
			}
			after, err := r.mounts()
			observed, ok := after[wanted.target]
			if err != nil || !ok || observed.source != wanted.source || (observed.identity == "" || observed.identity == "ambiguous") {
				fail(1, "mount verification "+wanted.target)
				break
			}
			ours = append(ours, observed)
		}
	}
	if result.code == 0 {
		for _, s := range p.merge {
			if code := run(s); code != 0 {
				fail(code, s.program)
				break
			}
		}
	}
	for i := len(ours) - 1; i >= 0; i-- {
		m := ours[i]
		state, err := r.mounts()
		if err != nil || state[m.target] != m {
			_, _ = fmt.Fprintln(r.out, "Not unmounting changed filesystem:", m.target)
			continue
		}
		if !r.confirmUnmount(m) {
			_, _ = fmt.Fprintln(r.out, "Leaving mounted:", m.target)
			continue
		}
		state, err = r.mounts()
		if err != nil || state[m.target] != m {
			_, _ = fmt.Fprintln(r.out, "Not unmounting changed filesystem:", m.target)
			continue
		}
		if code := run(maintenanceStepFor(true, "umount", m.target)); code != 0 {
			fail(code, "umount "+m.target)
			continue
		}
		state, err = r.mounts()
		if err != nil || state[m.target].identity != "" {
			fail(1, "unmount verification "+m.target)
		}
	}
	_, _ = fmt.Fprintln(r.out, result.summary)
	if p.notify && !r.root {
		if code := r.run("notify-send", []string{"G2: " + p.title, result.summary}); code != 0 {
			_, _ = fmt.Fprintln(r.out, "Notification unavailable; workflow result unchanged")
		}
	}
	return result
}
func (cfg *MainArgConfig) cmdLazy(args []string) error {
	fs := flag.NewFlagSet("lazy", flag.ContinueOnError)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(fs.Output(), "Usage: g2 lazy\nInteractive native Portage wizard. Tab groups; arrows/j/k move; Space changes options; Enter selects; r deliberately runs the displayed plan; Esc back. No commands run on entry.")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("lazy takes no arguments; use --help")
	}
	return runLazyTUI()
}
