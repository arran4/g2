package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/width"
)

type lazyRow struct {
	label, detail, mark, key string
	selectFn, toggleFn       func()
}
type lazyGroup struct {
	title string
	rows  []lazyRow
}
type lazyUI struct {
	screen                                                                 string
	stack                                                                  []string
	group, row, scroll                                                     int
	settings                                                               lazySettings
	host                                                                   lazyInventory
	discovery                                                              lazyDiscovery
	packages                                                               []lazyCandidate
	packageErr                                                             error
	filter                                                                 string
	editing                                                                bool
	picked                                                                 []string
	message                                                                string
	last                                                                   maintenanceResult
	external                                                               string
	root                                                                   bool
	self                                                                   string
	useAtom                                                                string
	useFlags                                                               []lazyUseFlag
	useOriginal                                                            []byte
	useData                                                                lazyUseData
	useSelected                                                            map[string]string
	toolErr, useEditErr                                                    error
	modules                                                                []string
	module, moduleHelp, moduleList, moduleAction, moduleValue, moduleLabel string
}

func (u *lazyUI) show(screen string) {
	u.stack = append(u.stack, u.screen)
	u.screen = screen
	u.group, u.row, u.scroll = 0, 0, 0
	u.message = ""
}
func (u *lazyUI) back() {
	if len(u.stack) == 0 {
		return
	}
	u.screen = u.stack[len(u.stack)-1]
	u.stack = u.stack[:len(u.stack)-1]
	u.group, u.row, u.scroll = 0, 0, 0
	u.editing = false
	u.message = ""
}
func (u *lazyUI) start(kind string, syncAlready bool) {
	u.settings = lazyDefaults(kind)
	u.settings.notify = kind == "daily" && !u.root
	u.host = u.discovery.inventory()
	if syncAlready {
		u.settings.sync = "none"
	}
	u.show("options")
}
func (u *lazyUI) selectPackages() {
	u.packages, u.packageErr = u.discovery.packages(u.host)
	u.filter = ""
	u.picked = nil
	u.show("packages")
	u.editing = true
}
func (u *lazyUI) replaceTarget(targets []string) {
	u.settings.targets = slices.Clone(targets)
	for u.screen != "options" && len(u.stack) > 0 {
		u.back()
	}
}
func (u *lazyUI) currentPlan() (lazyPlan, error) {
	if u.screen == "use-flags" {
		return u.usePlan()
	}
	if u.screen == "eselect-plan" {
		return u.eselectPlan()
	}
	if u.screen != "options" && u.screen != "target" && u.screen != "packages" && u.screen != "sync-mode" && u.screen != "repos" && u.screen != "mounts" && u.screen != "unmask" && u.screen != "depth" && u.screen != "depth-number" {
		return lazyPlan{}, fmt.Errorf("select a workflow")
	}
	return lazyBuildPlan(u.settings, u.host)
}
func lazyMark(on bool) string {
	if on {
		return "[x]"
	}
	return "[ ]"
}
func lazyChoice(label, detail, key string, fn func()) lazyRow {
	return lazyRow{label: label, detail: detail, key: key, selectFn: fn}
}
func lazyCheck(label, detail, key string, p *bool) lazyRow {
	return lazyRow{label: label, detail: detail, key: key, mark: lazyMark(*p), toggleFn: func() { *p = !*p }}
}
func lazyCycle(label, detail, key string, p *string, choices []string) lazyRow {
	return lazyRow{label: label + ": " + *p, detail: detail, key: key, toggleFn: func() { i := slices.Index(choices, *p); *p = choices[(i+1)%len(choices)] }}
}
func (u *lazyUI) groups() []lazyGroup {
	s := &u.settings
	var result []lazyGroup
	add := func(title string, rows ...lazyRow) { result = append(result, lazyGroup{title, rows}) }
	switch u.screen {
	case "home":
		add("Portage", lazyChoice("Sync + merge · usual update", "Normal sync, then @world with usual defaults", "1", func() { u.start("daily", false) }), lazyChoice("Sync repositories", "Normal, all syncable or selected repositories", "2", func() { u.start("sync", false) }), lazyChoice("Emerge", "Choose Update or Install; no sync by default", "3", func() { u.show("emerge") }), lazyChoice("Dispatch configuration", "Native interactive dispatch-conf", "4", func() { u.start("dispatch", false) }))
		add("Other tools", lazyChoice("Package USE flags", "Inspect actual effective flags and edit a dedicated package.use file", "5", u.openUsePicker), lazyChoice("Eselect", "Discover installed modules and native operations", "6", u.openEselect), lazyChoice("World list editor", "Open existing g2 world tui; no emerge", "7", func() { u.external = "world" }), lazyChoice("Recovery / maintenance", "Existing maintenance picker: depclean, rebuild, resume, information", "8", func() { u.external = "maintenance" }))
	case "emerge", "post-sync":
		add("Emerge", lazyChoice("Update", "Usual deep update defaults; choose a set or package", "1", func() { u.start("update", u.screen == "post-sync") }), lazyChoice("Install", "Package merge, no update or one-shot by default", "2", func() { u.start("install", u.screen == "post-sync") }))
	case "options":
		if s.kind == "daily" || s.kind == "update" || s.kind == "install" {
			add("Presets", lazyChoice("Clear options (keep ask)", "Reset optional flags without changing targets", "0", func() { s.preset(false) }), lazyChoice("Usual update", "Apply regular world update options, keep selected target", "1", func() { s.preset(true) }))
			add("Emerge options", lazyCheck("Ask before merging", "-a / --ask", "a", &s.ask), lazyCheck("Verbose output", "-v / --verbose", "v", &s.verbose), lazyCheck("Update installed target", "-u / --update", "u", &s.update), lazyChoice("Dependency depth: "+s.depth, "-D or numeric --deep; Enter chooses", "d", func() { u.show("depth") }), lazyCheck("New USE changes", "-N / --newuse", "n", &s.newuse), lazyCheck("Changed enabled USE", "-U / --changed-use", "c", &s.changed), lazyCycle("Build dependencies", "--with-bdeps", "b", &s.bdeps, []string{"default", "y", "n"}), lazyCheck("Keep going", "--keep-going=y", "K", &s.keep), lazyCheck("One shot", "--oneshot; do not add to world", "o", &s.oneshot), lazyChoice("Automatic unmask: "+s.unmask, "Explicit policy; write/continue may change configuration", "x", func() { u.show("unmask") }))
			add("Target and sequence", lazyChoice("Target: "+strings.Join(s.targets, " "), "Choose a discovered set or package(s)", "t", func() {
				if s.kind == "install" {
					u.selectPackages()
				} else {
					u.show("target")
				}
			}), lazyChoice("Sync: "+s.sync, "Choose sync mode and repositories", "y", func() { u.show("sync-mode") }), lazyChoice("Mounts: "+strings.Join(s.mounts, " "), "Configured unmounted boot/EFI only; ask cleanup", "m", func() { u.show("mounts") }))
		} else if s.kind == "sync" {
			add("Repository sync", lazyChoice("Mode: "+s.sync, "Normal, all syncable, selected", "y", func() { u.show("sync-mode") }))
		} else {
			add("Command", lazyRow{label: "dispatch-conf", detail: "Native interactive config review"})
		}
		if (s.kind == "install" || s.kind == "update") && len(s.targets) == 1 && lazyBareAtom.MatchString(s.targets[0]) {
			add("Package configuration", lazyChoice("Inspect / edit USE flags", "Controls only a dedicated package.use file; return to the merge plan", "U", func() { u.openUse(s.targets[0]) }))
		}
		if !u.root {
			add("After commands", lazyCheck("Desktop notification", "Report actual outcome, not assumed success", "N", &s.notify))
		}
	case "sync-mode":
		for i, mode := range []string{"none", "normal", "all", "selected"} {
			if mode == "none" && s.kind == "sync" {
				continue
			}
			m := mode
			desc := map[string]string{"none": "No sync", "normal": "emerge --sync; normal auto-sync policy", "all": "emaint sync -A; all syncable repositories", "selected": "Choose explicit named syncable repositories"}[m]
			if len(result) == 0 {
				add("Sync mode")
			}
			result[0].rows = append(result[0].rows, lazyRow{label: m, detail: desc, key: strconv.Itoa(i + 1), mark: lazyMark(s.sync == m), selectFn: func() {
				s.sync = m
				if m == "selected" {
					u.show("repos")
				} else {
					u.back()
				}
			}})
		}
	case "repos":
		var names []string
		for name := range u.host.repos {
			names = append(names, name)
		}
		slices.Sort(names)
		var rows []lazyRow
		for _, name := range names {
			r := u.host.repos[name]
			detail := "auto-sync off"
			if r.auto {
				detail = "auto-sync on"
			}
			if !r.syncable {
				detail = "not syncable (disabled)"
				rows = append(rows, lazyRow{label: name, detail: detail})
				continue
			}
			n := name
			rows = append(rows, lazyRow{label: name, detail: detail, mark: lazyMark(slices.Contains(s.repositories, name)), toggleFn: func() { s.repositories = lazyToggle(s.repositories, n) }})
		}
		if len(rows) == 0 {
			rows = append(rows, lazyRow{label: "No repository choices", detail: fmt.Sprint(u.host.repoErr)})
		}
		add("Selected repositories", rows...)
		add("Return", lazyChoice("Done", "Keep selected repositories", "b", func() { u.back(); u.back() }))
	case "target":
		var rows []lazyRow
		for _, target := range u.host.sets {
			t := target
			rows = append(rows, lazyChoice(t, "Discovered Portage set", "", func() { u.replaceTarget([]string{t}) }))
		}
		if len(rows) == 0 {
			rows = append(rows, lazyRow{label: "No sets found", detail: fmt.Sprint(u.host.setErr)})
		}
		add("Available sets", rows...)
		add("Packages", lazyChoice("Search packages", "Local discovered atom names and descriptions", "p", u.selectPackages))
	case "packages":
		ranked := lazyRank(u.packages, u.filter)
		var rows []lazyRow
		for _, candidate := range ranked {
			p := candidate
			rows = append(rows, lazyRow{label: p.atom, detail: p.description, mark: lazyMark(slices.Contains(u.picked, p.atom)), toggleFn: func() { u.picked = lazyToggle(u.picked, p.atom) }, selectFn: func() {
				if len(u.picked) == 0 {
					u.replaceTarget([]string{p.atom})
				} else {
					u.replaceTarget(u.picked)
				}
			}})
		}
		if len(rows) == 0 {
			rows = append(rows, lazyRow{label: "No matching packages", detail: fmt.Sprint(u.packageErr)})
		}
		add("Package picker · / filter · Space multi-select", rows...)
		add("Selection", lazyChoice("Use selected packages", strings.Join(u.picked, ", "), "b", func() {
			if len(u.picked) > 0 {
				u.replaceTarget(u.picked)
			} else {
				u.message = "Select package(s) first"
			}
		}))
	case "use-packages":
		var rows []lazyRow
		for _, p := range lazyRank(u.packages, u.filter) {
			candidate := p
			rows = append(rows, lazyChoice(p.atom, p.description, "", func() { u.openUse(candidate.atom) }))
		}
		if len(rows) == 0 {
			rows = append(rows, lazyRow{label: "No matching packages", detail: fmt.Sprint(u.packageErr)})
		}
		add("Select one package", rows...)
	case "use-flags":
		var rows []lazyRow
		for _, flag := range u.useFlags {
			f := flag
			state := u.useSelected[f.name]
			setting := map[string]string{"": "inherit", "+": "enable", "-": "disable"}[state]
			detail := "effective " + f.effective + "; G2 " + setting + " · " + f.description
			row := lazyRow{label: f.name, detail: detail}
			if f.effective != "M" && f.effective != "F" && u.useEditErr == nil {
				row.toggleFn = func() {
					switch u.useSelected[f.name] {
					case "":
						u.useSelected[f.name] = "+"
					case "+":
						u.useSelected[f.name] = "-"
					default:
						delete(u.useSelected, f.name)
					}
				}
			}
			rows = append(rows, row)
		}
		if len(rows) == 0 {
			rows = append(rows, lazyRow{label: "Flags unavailable", detail: fmt.Sprint(u.toolErr)})
		}
		add("USE "+u.useAtom+" · M masked / F forced · Space cycles G2 setting", rows...)
		add("Managed file", lazyRow{label: lazyUseFile, detail: "Inherit removes only a G2 override; other Portage settings remain."})
		if u.useEditErr != nil {
			add("Read only", lazyRow{label: "Editing unavailable", detail: fmt.Sprint(u.useEditErr)})
		}
	case "eselect":
		var rows []lazyRow
		for _, module := range u.modules {
			m := module
			rows = append(rows, lazyChoice(m, "Installed module", "", func() { u.openModule(m) }))
		}
		if len(rows) == 0 {
			rows = append(rows, lazyRow{label: "No modules found", detail: fmt.Sprint(u.toolErr)})
		}
		add("Installed eselect modules", rows...)
	case "eselect-module":
		var rows []lazyRow
		for _, a := range []string{"list", "show", "read", "set", "help"} {
			action := a
			if action == "help" || lazyHelpAction(u.moduleHelp, action) {
				rows = append(rows, lazyChoice(action, "Native "+u.module+" "+action, "", func() { u.selectEselect(action) }))
			}
		}
		add("Module "+u.module, rows...)
	case "eselect-choices":
		var rows []lazyRow
		for _, choice := range lazyEselectChoices(u.moduleList) {
			c := choice
			rows = append(rows, lazyChoice(c.number+" "+c.label, "Discovered choice", "", func() { u.moduleValue = c.number; u.moduleLabel = c.label; u.show("eselect-plan") }))
		}
		if len(rows) == 0 {
			rows = append(rows, lazyRow{label: "No numbered choices", detail: "Use native module help for other arguments"})
		}
		add("Choose "+u.moduleAction+" target", rows...)
	case "eselect-plan":
		add("Module "+u.module, lazyRow{label: u.moduleAction + " " + u.moduleLabel, detail: "r runs exact native command"})
	case "mounts":
		var rows []lazyRow
		for _, target := range []string{"/boot", "/efi", "/boot/efi"} {
			m := u.host.mounts[target]
			if m.identity != "" {
				rows = append(rows, lazyRow{label: target, detail: "already mounted; unchanged"})
				continue
			}
			if m.source == "" {
				rows = append(rows, lazyRow{label: target, detail: "not configured (disabled)"})
				continue
			}
			t := target
			rows = append(rows, lazyRow{label: target, detail: "configured; mount and optionally clean up", mark: lazyMark(slices.Contains(s.mounts, target)), toggleFn: func() { s.mounts = lazyToggle(s.mounts, t) }})
		}
		add("Boot / EFI filesystems", rows...)
		add("Return", lazyChoice("Done", "Keep selected mounts", "b", u.back))
	case "unmask":
		for i, o := range []struct{ key, title, detail string }{{"default", "Portage default", "No explicit override"}, {"disable", "Disable", "--autounmask=n"}, {"propose", "Propose changes", "Do not write / continue"}, {"write", "Write and stop", "May modify configuration"}, {"continue", "Write and continue", "May modify configuration and resume emerge"}} {
			v := o
			if len(result) == 0 {
				add("Automatic unmask · Enter applies; Esc cancels")
			}
			result[0].rows = append(result[0].rows, lazyRow{label: v.title, detail: v.detail, key: strconv.Itoa(i + 1), mark: lazyMark(s.unmask == v.key), selectFn: func() { s.unmask = v.key; u.back() }})
		}
	case "depth":
		var rows []lazyRow
		for _, depth := range []string{"off", "1", "2", "3", "all"} {
			d := depth
			rows = append(rows, lazyRow{label: d, mark: lazyMark(s.depth == d), selectFn: func() { s.depth = d; u.back() }})
		}
		rows = append(rows, lazyChoice("Enter numeric depth", "Positive number", "d", func() { u.show("depth-number"); u.filter = ""; u.editing = true }))
		add("Dependency depth", rows...)
	case "depth-number":
		add("Numeric dependency depth", lazyRow{label: "Type a positive integer, Enter accepts", detail: "Esc cancels"})
	}
	return result
}
func lazyToggle(in []string, s string) []string {
	if i := slices.Index(in, s); i >= 0 {
		return append(in[:i], in[i+1:]...)
	}
	return append(in, s)
}
func (u *lazyUI) clamp(groups []lazyGroup) {
	u.group = max(0, min(u.group, len(groups)-1))
	if len(groups) == 0 {
		u.row = 0
		return
	}
	u.row = max(0, min(u.row, len(groups[u.group].rows)-1))
}
func (u *lazyUI) key(key string) (run, quit bool) {
	groups := u.groups()
	u.clamp(groups)
	if key == "ctrl-c" {
		return false, true
	}
	if u.editing {
		switch key {
		case "escape":
			u.editing = false
			if u.screen == "depth-number" {
				u.back()
			}
		case "enter":
			u.editing = false
			if u.screen == "depth-number" {
				n, e := strconv.Atoi(u.filter)
				if e != nil || n < 1 || n > 10000 {
					u.message = "Enter a positive number from 1 to 10000"
					u.editing = true
				} else {
					u.settings.depth = strconv.Itoa(n)
					u.back()
					u.back()
				}
			}
		case "backspace":
			if len(u.filter) > 0 {
				u.filter = u.filter[:len(u.filter)-1]
			}
		default:
			if len(key) == 1 && len(u.filter) < 100 {
				u.filter += key
			} else if key == "up" || key == "down" {
				u.editing = false
				return u.key(key)
			}
		}
		u.row, u.scroll = 0, 0
		return false, false
	}
	if key == "q" && u.screen == "home" {
		return false, true
	}
	switch key {
	case "escape":
		if u.screen == "home" {
			return false, true
		}
		u.back()
		return false, false
	case "r":
		if u.screen == "options" || u.screen == "use-flags" || u.screen == "eselect-plan" {
			return true, false
		}
	case "?":
		if len(groups) > 0 && len(groups[u.group].rows) > 0 {
			u.message = groups[u.group].rows[u.row].detail
		}
		return false, false
	case "/":
		if u.screen == "packages" || u.screen == "use-packages" {
			u.editing = true
			return false, false
		}
	case "tab", "shift-tab":
		if len(groups) > 0 {
			delta := 1
			if key == "shift-tab" {
				delta = -1
			}
			u.group = (u.group + delta + len(groups)) % len(groups)
			u.row = 0
		}
		return false, false
	case "up", "k":
		u.row--
		u.clamp(groups)
		return false, false
	case "down", "j":
		u.row++
		u.clamp(groups)
		return false, false
	case "home":
		u.row = 0
		return false, false
	case "end":
		if len(groups) > 0 {
			u.row = len(groups[u.group].rows) - 1
		}
		return false, false
	case "enter", " ":
		if len(groups) > 0 && len(groups[u.group].rows) > 0 {
			row := groups[u.group].rows[u.row]
			fn := row.selectFn
			if key == " " || fn == nil {
				fn = row.toggleFn
			}
			if fn != nil {
				fn()
			}
		}
		return false, false
	}
	for gi, g := range groups {
		for ri, row := range g.rows {
			if row.key != "" && key == row.key {
				u.group, u.row = gi, ri
				fn := row.toggleFn
				if fn == nil {
					fn = row.selectFn
				}
				if fn != nil {
					fn()
				}
				return false, false
			}
		}
	}
	return false, false
}

func lazyCellWidth(s string) int {
	n := 0
	for _, r := range s {
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || r == 0x200d {
			continue
		}
		switch width.LookupRune(r).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			n += 2
		default:
			if r >= 0x1f300 && r <= 0x1faff {
				n += 2
			} else {
				n++
			}
		}
	}
	return n
}
func lazySafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r >= 128 && r <= 159 {
			return ' '
		}
		return r
	}, s)
}
func lazyClip(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	var b strings.Builder
	n := 0
	for _, r := range lazySafe(s) {
		w := lazyCellWidth(string(r))
		if n+w > maxWidth {
			break
		}
		b.WriteRune(r)
		n += w
	}
	return b.String()
}
func lazyWrap(s string, maxWidth int) []string {
	s = lazySafe(s)
	var out []string
	for len(s) > 0 {
		part := lazyClip(s, maxWidth)
		if part == "" {
			break
		}
		out = append(out, part)
		s = s[len(part):]
	}
	return out
}
func lazyPad(s string, w int) string {
	s = lazyClip(s, w)
	return s + strings.Repeat(" ", max(0, w-lazyCellWidth(s)))
}

// Render a bounded native screen. The exact argv display remains pinned below
// the scrolling choices. If the entire plan cannot fit, refuse Run rather
// than quietly hiding commands.
func (u *lazyUI) render(w, h int) (string, bool) {
	if w < 40 || h < 12 {
		return "g2 lazy: enlarge terminal (40×12 minimum)\r\nEsc or Ctrl-C exits\r\n", false
	}
	groups := u.groups()
	u.clamp(groups)
	var rows []string
	selected := 0
	for gi, g := range groups {
		label := "+ " + g.title + " "
		if gi == u.group {
			label = "+ > " + g.title + " "
		}
		rows = append(rows, lazyClip(label, w-1)+strings.Repeat("-", max(0, w-2-lazyCellWidth(label)))+"+")
		for ri, r := range g.rows {
			mark := "  "
			if gi == u.group && ri == u.row {
				mark = "> "
				selected = len(rows)
			}
			choice := r.mark
			if choice == "" {
				choice = "   "
			}
			key := ""
			if r.key != "" {
				key = " [" + r.key + "]"
			}
			line := mark + choice + " " + r.label + key
			if r.detail != "" {
				line += "  ·  " + r.detail
			}
			rows = append(rows, "|"+lazyPad(line, w-2)+"|")
		}
		rows = append(rows, "+"+strings.Repeat("-", w-2)+"+")
	}
	p, err := u.currentPlan()
	var plan []string
	if err == nil {
		for _, s := range p.display(u.root) {
			plan = append(plan, lazyWrap(s, w-2)...)
		}
	} else if u.screen != "home" && u.screen != "emerge" && u.screen != "post-sync" {
		plan = lazyWrap("Not ready: "+err.Error(), w-2)
	} else {
		plan = []string{"Choose a workflow; no commands run while browsing."}
	}
	title := u.screen
	if u.screen == "options" {
		title = map[string]string{"daily": "Sync + merge · usual update", "update": "Emerge · update", "install": "Emerge · install", "sync": "Sync repositories", "dispatch": "Dispatch configuration"}[u.settings.kind]
	}
	header := []string{"G2 lazy  |  " + title, "Tab/Shift-Tab groups · ↑↓/j/k move · Space toggle · Enter select"}
	if w < 70 {
		header[1] = "Tab/Shift-Tab groups · ↑↓ move · Space/Enter"
	}
	if u.screen == "packages" || u.screen == "use-packages" || u.screen == "depth-number" {
		header = append(header, "Filter/input: "+u.filter+map[bool]string{true: "_", false: ""}[u.editing])
	}
	footer := []string{"-- EXACT COMMAND (live) " + strings.Repeat("-", max(0, w-24)), "r: run plan | /: filter | ?: help | Esc: back | Ctrl-C: exit"}
	msg := u.message
	if msg == "" && u.screen == "home" && u.last.summary != "" {
		msg = "Last: " + u.last.summary
	}
	if msg != "" {
		footer = append(footer, msg)
	}
	budget := h - len(header) - len(footer) - 1
	canRun := err == nil && (u.screen == "options" || u.screen == "use-flags" || u.screen == "eselect-plan") && len(plan) <= budget-3
	if len(plan) > budget-3 {
		plan = append(slices.Clone(plan[:max(0, budget-4)]), "... Enlarge terminal to display complete plan; Run blocked")
	}
	body := max(1, budget-len(plan))
	u.scroll = max(0, min(u.scroll, max(0, len(rows)-body)))
	if selected < u.scroll {
		u.scroll = selected
	}
	if selected >= u.scroll+body {
		u.scroll = selected - body + 1
	}
	var out []string
	out = append(out, header...)
	for i := 0; i < body; i++ {
		if u.scroll+i < len(rows) {
			out = append(out, rows[u.scroll+i])
		} else {
			out = append(out, "")
		}
	}
	out = append(out, footer[0])
	out = append(out, plan...)
	out = append(out, footer[1:]...)
	for i := range out {
		out[i] = lazyClip(out[i], w)
	}
	return strings.Join(out, "\r\n") + "\r\n", canRun
}
