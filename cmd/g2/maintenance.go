package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// A workflow is a fixed set of argv vectors, never a shell command. Editable
// input is limited to the fields the selected workflow actually accepts.
type maintenanceWorkflow struct {
	id, group, title, description, prompt string
	mounts, notify, independent           bool
}

type maintenanceStep struct {
	program    string
	args       []string
	privileged bool
	mount      string
}

type maintenancePlan struct {
	workflow maintenanceWorkflow
	steps    []maintenanceStep
	preview  []maintenanceStep
}

func maintenanceWorkflows() []maintenanceWorkflow {
	return []maintenanceWorkflow{
		{id: "daily", group: "Daily", title: "Sync and update world", description: "Sync configured repositories, then ask before updating @world. Stop if sync fails.", mounts: true, notify: true},
		{id: "sync", group: "Daily", title: "Sync repositories", description: "Run Portage's normal auto-sync and retain its repository summary.", notify: true},
		{id: "sync-all", group: "Daily", title: "Sync every repository", description: "Explicitly sync every repo with a sync URI, including auto-sync disabled repositories."},
		{id: "sync-repo", group: "Daily", title: "Sync selected repositories", description: "Sync each named repo separately; report each exit status. No world update.", prompt: "Repository names (space separated)", independent: true},
		{id: "repos", group: "Daily", title: "List configured repositories", description: "Show the effective repo names with portageq."},
		{id: "world", group: "Daily", title: "Update world", description: "Deep update with new/changed USE and build dependencies; Portage asks before merging.", mounts: true, notify: true},
		{id: "world-plan", group: "Daily", title: "Plan world update", description: "Show the same update calculation without merging."},
		{id: "world-check", group: "Daily", title: "Check world integrity", description: "Check world entries with emaint; report findings without removing or fixing anything."},
		{id: "info", group: "Packages", title: "Inspect package", description: "Show Portage info for a single atom.", prompt: "Package atom (category/package)"},
		{id: "install", group: "Packages", title: "Install package", description: "Merge selected atom and normally add it to world.", prompt: "Package atom (category/package)"},
		{id: "update", group: "Packages", title: "Update package and dependencies", description: "Deep package update; ask before merging.", prompt: "Package atom (category/package)"},
		{id: "oneshot", group: "Packages", title: "One-shot package", description: "Merge selected atom without adding it to world.", prompt: "Package atom (category/package)"},
		{id: "portage", group: "Packages", title: "One-shot Portage update", description: "Update sys-apps/portage when Portage recommends it; don't add it to world."},
		{id: "depclean-plan", group: "Maintenance", title: "Preview depclean", description: "Show dependency-aware removals, without deleting packages."},
		{id: "depclean", group: "Maintenance", title: "Run depclean", description: "Remove unneeded packages only after reviewing Portage's ask prompt."},
		{id: "preserved", group: "Maintenance", title: "Rebuild preserved libraries", description: "Merge @preserved-rebuild after reviewing its plan."},
		{id: "resume", group: "Maintenance", title: "Resume aborted merge", description: "Resume Portage's saved merge list when one exists."},
		{id: "system-info", group: "Maintenance", title: "System information", description: "Read-only emerge --info for the current system."},
		{id: "news-list", group: "Eselect", title: "List news", description: "List repository news and unread notices."},
		{id: "news-read", group: "Eselect", title: "Read news", description: "Read unread notices and allow eselect to mark them read."},
		{id: "modules", group: "Eselect", title: "List modules", description: "List installed eselect modules."},
		{id: "module-list", group: "Eselect", title: "List module choices", description: "Run list for a module that supports it.", prompt: "Module (e.g. editor, profile)"},
		{id: "module-show", group: "Eselect", title: "Show current module selection", description: "Run show for a module that supports it.", prompt: "Module (e.g. editor, profile)"},
		{id: "module-set", group: "Eselect", title: "Set module choice", description: "Change one module setting. Check its list first; changes may affect the whole system.", prompt: "Module and value (e.g. editor 2)"},
	}
}

func maintenanceStepFor(privileged bool, program string, args ...string) maintenanceStep {
	return maintenanceStep{program: program, args: args, privileged: privileged}
}

var maintenanceAtom = regexp.MustCompile(`^(?:>=|<=|=|~|>|<)?[A-Za-z0-9][A-Za-z0-9+_.-]*/[A-Za-z0-9][A-Za-z0-9+_.-]*(?::[A-Za-z0-9][A-Za-z0-9+_.-]*(?:/[A-Za-z0-9][A-Za-z0-9+_.-]*)?)?(?:::[A-Za-z0-9][A-Za-z0-9_.-]*)?$`)
var maintenanceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
var maintenanceValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+_.:/-]*$`)

func buildMaintenancePlan(w maintenanceWorkflow, input string) (maintenancePlan, error) {
	p := maintenancePlan{workflow: w}
	fields := strings.Fields(input)
	read := func(program string, args ...string) maintenanceStep {
		return maintenanceStepFor(false, program, args...)
	}
	write := func(program string, args ...string) maintenanceStep {
		return maintenanceStepFor(true, program, args...)
	}
	world := func(preview bool) maintenanceStep {
		if preview {
			return read("emerge", "-pvuDNU", "--with-bdeps=y", "@world", "--keep-going=y")
		}
		return write("emerge", "-avuDNU", "--with-bdeps=y", "@world", "--keep-going=y")
	}
	atom := func() (string, error) {
		if len(fields) != 1 || !maintenanceAtom.MatchString(fields[0]) {
			return "", errors.New("enter one category/package atom, optionally version, slot or repository")
		}
		return fields[0], nil
	}
	switch w.id {
	case "daily":
		p.steps = []maintenanceStep{write("emerge", "--sync"), world(false)}
		p.preview = []maintenanceStep{world(true)}
	case "sync":
		p.steps = []maintenanceStep{write("emerge", "--sync")}
	case "sync-all":
		p.steps = []maintenanceStep{write("emaint", "sync", "-A")}
	case "sync-repo":
		if len(fields) == 0 {
			return p, errors.New("enter at least one repository name")
		}
		seen := map[string]bool{}
		for _, name := range fields {
			if !maintenanceName.MatchString(name) {
				return p, fmt.Errorf("invalid repository name %q", name)
			}
			if !seen[name] {
				p.steps = append(p.steps, write("emaint", "sync", "-r", name))
				seen[name] = true
			}
		}
	case "repos":
		p.steps = []maintenanceStep{read("portageq", "get_repos", "/")}
	case "world":
		p.steps = []maintenanceStep{world(false)}
		p.preview = []maintenanceStep{world(true)}
	case "world-plan":
		p.steps = []maintenanceStep{world(true)}
	case "world-check":
		p.steps = []maintenanceStep{read("emaint", "--check", "world")}
	case "info", "install", "update", "oneshot":
		a, err := atom()
		if err != nil {
			return p, err
		}
		switch w.id {
		case "info":
			p.steps = []maintenanceStep{read("emerge", "--info", a)}
		case "install":
			p.steps = []maintenanceStep{write("emerge", "-av", a)}
			p.preview = []maintenanceStep{read("emerge", "-pv", a)}
		case "update":
			p.steps = []maintenanceStep{write("emerge", "-avuDN", a)}
			p.preview = []maintenanceStep{read("emerge", "-pvuDN", a)}
		case "oneshot":
			p.steps = []maintenanceStep{write("emerge", "-av", "--oneshot", a)}
			p.preview = []maintenanceStep{read("emerge", "-pv", "--oneshot", a)}
		}
	case "portage":
		p.steps = []maintenanceStep{write("emerge", "-avu", "--oneshot", "sys-apps/portage")}
		p.preview = []maintenanceStep{read("emerge", "-pvu", "--oneshot", "sys-apps/portage")}
	case "depclean-plan":
		p.steps = []maintenanceStep{read("emerge", "--pretend", "--verbose", "--depclean")}
	case "depclean":
		p.steps = []maintenanceStep{write("emerge", "--ask", "--verbose", "--depclean")}
		p.preview = []maintenanceStep{read("emerge", "--pretend", "--verbose", "--depclean")}
	case "preserved":
		p.steps = []maintenanceStep{write("emerge", "--ask", "--verbose", "@preserved-rebuild")}
		p.preview = []maintenanceStep{read("emerge", "--pretend", "--verbose", "@preserved-rebuild")}
	case "resume":
		p.steps = []maintenanceStep{write("emerge", "--ask", "--resume")}
		p.preview = []maintenanceStep{read("emerge", "--pretend", "--resume")}
	case "system-info":
		p.steps = []maintenanceStep{read("emerge", "--info")}
	case "news-list":
		p.steps = []maintenanceStep{read("eselect", "news", "list")}
	case "news-read":
		p.steps = []maintenanceStep{write("eselect", "news", "read")}
	case "modules":
		p.steps = []maintenanceStep{read("eselect", "modules", "list")}
	case "module-list", "module-show", "module-set":
		n := 1
		if w.id == "module-set" {
			n = 2
		}
		if len(fields) != n || !maintenanceName.MatchString(fields[0]) || n == 2 && !maintenanceValue.MatchString(fields[1]) {
			return p, errors.New("enter the module name and, for set, one non-option setting")
		}
		action := strings.TrimPrefix(w.id, "module-")
		if n == 2 {
			p.steps = []maintenanceStep{write("eselect", fields[0], action, fields[1])}
		} else {
			p.steps = []maintenanceStep{read("eselect", fields[0], action)}
		}
	default:
		return p, fmt.Errorf("unknown workflow %q", w.id)
	}
	return p, nil
}

func maintenanceCommand(s maintenanceStep, root bool) (string, []string) {
	if s.privileged && !root {
		return "sudo", append([]string{"--", s.program}, s.args...)
	}
	return s.program, append([]string(nil), s.args...)
}

func displayMaintenanceStep(s maintenanceStep, root bool) string {
	program, args := maintenanceCommand(s, root)
	quote := func(a string) string {
		if a != "" && !strings.ContainsAny(a, " \t\r\n'\"$`\\<>&;|()[]{}*?!") {
			return a
		}
		return "'" + strings.ReplaceAll(a, "'", "'\\''") + "'"
	}
	parts := []string{quote(program)}
	for _, a := range args {
		parts = append(parts, quote(a))
	}
	return strings.Join(parts, " ")
}

type maintenanceMountState struct{ configured, mounted bool }

func parseMaintenanceMounts(fstab, mountinfo string) map[string]maintenanceMountState {
	state := map[string]maintenanceMountState{"/boot": {}, "/efi": {}}
	for line := range strings.SplitSeq(fstab, "\n") {
		fields := strings.Fields(strings.SplitN(line, "#", 2)[0])
		if len(fields) < 4 {
			continue
		}
		if s, ok := state[fields[1]]; ok {
			s.configured = true
			state[fields[1]] = s
		}
	}
	for line := range strings.SplitSeq(mountinfo, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		if s, ok := state[fields[4]]; ok {
			s.mounted = true
			state[fields[4]] = s
		}
	}
	return state
}

type maintenanceRunner struct {
	root       bool
	out        io.Writer
	run        func(string, []string) int
	mountState func() (map[string]maintenanceMountState, error)
}

type maintenanceResult struct {
	code    int
	summary string
}

// Each selected repository is independent. Every other plan is ordered and
// stops immediately when a prerequisite fails or Ctrl-C interrupts it.
func (r maintenanceRunner) execute(plan maintenancePlan, preview bool, mounts map[string]bool, notify bool) maintenanceResult {
	steps := append([]maintenanceStep(nil), plan.steps...)
	if preview {
		steps = append([]maintenanceStep(nil), plan.preview...)
		notify = false
		mounts = nil
	}
	if !preview && plan.workflow.mounts {
		var prefix []maintenanceStep
		for _, target := range []string{"/boot", "/efi"} {
			if mounts[target] {
				prefix = append(prefix, maintenanceStep{program: "mount", args: []string{target}, privileged: true, mount: target})
			}
		}
		steps = append(prefix, steps...)
	}
	// These messages supplement the foreground command's own output. A
	// diagnostic write failure must not replace the actual command status.
	result := maintenanceResult{summary: "No commands selected"}
	failed := 0
	var repoResults []string
	for _, s := range steps {
		if s.mount != "" {
			state, err := r.mountState()
			if err != nil || !state[s.mount].configured {
				result = maintenanceResult{code: 1, summary: "Mount configuration unavailable or changed: " + s.mount}
				_, _ = fmt.Fprintln(r.out, result.summary)
				break
			}
			if state[s.mount].mounted {
				_, _ = fmt.Fprintln(r.out, "Already mounted, skipping:", s.mount)
				continue
			}
		}
		_, _ = fmt.Fprintf(r.out, "\n$ %s\n", displayMaintenanceStep(s, r.root))
		program, args := maintenanceCommand(s, r.root)
		code := r.run(program, args)
		_, _ = fmt.Fprintf(r.out, "Exit %d: %s\n", code, displayMaintenanceStep(s, r.root))
		if plan.workflow.independent {
			repoResults = append(repoResults, fmt.Sprintf("%s:%d", s.args[len(s.args)-1], code))
		}
		if code != 0 {
			failed++
			if result.code == 0 || code == 130 {
				result.code = code
			}
			if !plan.workflow.independent || code == 130 {
				result.summary = fmt.Sprintf("Stopped at %s (exit %d)", s.program, code)
				break
			}
		}
	}
	if result.summary == "No commands selected" && len(steps) > 0 {
		if failed > 0 {
			result.summary = fmt.Sprintf("%d selected repository sync(s) failed (first exit %d)", failed, result.code)
		} else {
			result.summary = "Commands exited successfully (exit 0)"
		}
	}
	if len(repoResults) > 0 {
		result.summary += " | " + strings.Join(repoResults, ", ")
	}
	_, _ = fmt.Fprintln(r.out, result.summary)
	if notify && !r.root {
		message := "Commands exited successfully (exit 0)"
		if result.code != 0 {
			message = fmt.Sprintf("Failed or interrupted (exit %d)", result.code)
		}
		if code := r.run("notify-send", []string{"G2: " + plan.workflow.title, message}); code != 0 {
			_, _ = fmt.Fprintf(r.out, "Notification unavailable (exit %d); workflow result unchanged.\n", code)
		}
	}
	return result
}

func (cfg *MainArgConfig) cmdMaintenance(args []string) error {
	fs := flag.NewFlagSet("maintenance", flag.ContinueOnError)
	fs.Usage = func() {
		// FlagSet.Usage has no error result; help is best-effort.
		_, _ = fmt.Fprintln(fs.Output(), "Usage: g2 maintenance\nInteractive Portage workflow picker (Linux terminal). Opening it performs no privileged action.\nUse j/k or arrow keys, / to filter, Enter to review, p to preview, r to run, q to quit.")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("maintenance takes no arguments; use --help")
	}
	return runMaintenanceTUI()
}
