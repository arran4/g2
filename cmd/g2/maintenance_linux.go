//go:build linux

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

type maintenanceTerminal struct {
	in, out         *os.File
	state, original *term.State
}

func (t *maintenanceTerminal) enter() error {
	s, err := term.MakeRaw(int(t.in.Fd()))
	if err != nil {
		return err
	}
	t.state = s
	if t.original == nil {
		t.original = s
	}
	if _, err := fmt.Fprint(t.out, "\x1b[?1049h\x1b[?25l"); err != nil {
		return errors.Join(err, t.leave())
	}
	return nil
}
func (t *maintenanceTerminal) leave() error {
	if t.state == nil {
		return nil
	}
	_, outputErr := fmt.Fprint(t.out, "\x1b[?25h\x1b[?1049l")
	err := term.Restore(int(t.in.Fd()), t.state)
	if err == nil {
		t.state = nil
	}
	return errors.Join(outputErr, err)
}
func (t *maintenanceTerminal) size() (int, int) {
	w, h, err := term.GetSize(int(t.in.Fd()))
	if err != nil || w < 1 || h < 1 {
		return 80, 24
	}
	return w, h
}

// Poll and consume exactly one byte. No goroutine or buffered reader can keep
// reading the terminal while its foreground command expects an answer.
func maintenanceByte(fd int, wait int) (byte, bool, error) {
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for {
		n, err := unix.Poll(poll, wait)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, false, err
		}
		if n == 0 {
			return 0, false, nil
		}
		break
	}
	var b [1]byte
	for {
		n, err := unix.Read(fd, b[:])
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, false, err
		}
		if n == 0 {
			return 0, false, io.EOF
		}
		return b[0], true, nil
	}
}
func maintenanceKey(fd int) (string, error) {
	b, ok, err := maintenanceByte(fd, 200)
	if err != nil || !ok {
		return "", err
	}
	switch b {
	case 3:
		return "ctrl-c", nil
	case 13, 10:
		return "enter", nil
	case 127, 8:
		return "backspace", nil
	case 9:
		return "tab", nil
	case 27:
		next, ok, err := maintenanceByte(fd, 40)
		if err != nil {
			return "", err
		}
		if !ok {
			return "escape", nil
		}
		if next != '[' && next != 'O' {
			return "escape", nil
		}
		for range 12 {
			c, ok, err := maintenanceByte(fd, 40)
			if err != nil {
				return "", err
			}
			if !ok {
				return "", nil
			}
			if c >= '@' && c <= '~' {
				switch c {
				case 'A':
					return "up", nil
				case 'B':
					return "down", nil
				case 'C':
					return "right", nil
				case 'D':
					return "left", nil
				case 'H':
					return "home", nil
				case 'F':
					return "end", nil
				case 'Z':
					return "shift-tab", nil
				}
				return "", nil
			}
		}
		return "", nil
	default:
		if b >= 32 && b < 127 {
			return string(b), nil
		}
	}
	return "", nil
}

func actualMaintenanceMounts() (map[string]maintenanceMountState, error) {
	fstab, err := os.ReadFile("/etc/fstab")
	if err != nil {
		return nil, err
	}
	mountinfo, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	return parseMaintenanceMounts(string(fstab), string(mountinfo)), nil
}

func foregroundMaintenanceCommand(in, out, errout *os.File, program string, args []string) int {
	// The shell's foreground process group keeps its native tty. The child
	// receives Ctrl-C normally; the parent records it and returns to the menu.
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	defer signal.Stop(interrupted)
	cmd := exec.Command(program, args...)
	cmd.Stdin = in
	cmd.Stdout = out
	cmd.Stderr = errout
	err := cmd.Run()
	select {
	case <-interrupted:
		return 130
	default:
	}
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if s, ok := exit.Sys().(syscall.WaitStatus); ok && s.Signaled() {
			return 128 + int(s.Signal())
		}
		return exit.ExitCode()
	}
	// Keep the real launch-failure code even if stderr is unavailable.
	_, _ = fmt.Fprintf(errout, "Cannot run %s: %v\n", program, err)
	return 127
}

type maintenanceUI struct {
	workflows                    []maintenanceWorkflow
	cursor, scroll, reviewScroll int
	mode, filter, input, message string
	plan                         maintenancePlan
	mounts                       map[string]bool
	mountState                   map[string]maintenanceMountState
	mountError                   error
	notify                       bool
	last                         maintenanceResult
}

func (u *maintenanceUI) visible() []maintenanceWorkflow {
	var list []maintenanceWorkflow
	q := strings.ToLower(u.filter)
	for _, w := range u.workflows {
		if strings.Contains(strings.ToLower(w.group+" "+w.title+" "+w.description), q) {
			list = append(list, w)
		}
	}
	return list
}
func (u *maintenanceUI) clamp() { n := len(u.visible()); u.cursor = max(0, min(u.cursor, n-1)) }
func (u *maintenanceUI) begin(w maintenanceWorkflow, r maintenanceRunner) {
	u.input = ""
	u.message = ""
	u.reviewScroll = 0
	u.mounts = map[string]bool{}
	u.notify = w.notify && !r.root
	u.plan = maintenancePlan{workflow: w}
	if w.prompt != "" {
		u.mode = "input"
		return
	}
	u.finishInput(r)
}
func (u *maintenanceUI) finishInput(r maintenanceRunner) {
	p, err := buildMaintenancePlan(u.plan.workflow, u.input)
	if err != nil {
		u.message = err.Error()
		return
	}
	u.plan = p
	u.mode = "review"
	u.message = ""
	if p.workflow.mounts {
		u.mountState, u.mountError = r.mountState()
	}
}
func clipMaintenance(s string, width int) string {
	if width < 1 {
		return ""
	}
	if len(s) > width {
		return s[:width]
	}
	return s
}
func wrapMaintenance(s string, width int) []string {
	if width < 1 {
		return nil
	}
	if s == "" {
		return []string{""}
	}
	var out []string
	for len(s) > width {
		out = append(out, s[:width])
		s = s[width:]
	}
	return append(out, s)
}

// Word-wrap descriptions without breaking the @world target across rows.
func wrapMaintenanceDescription(s string, width int) []string {
	var rows []string
	line := ""
	for word := range strings.FieldsSeq(s) {
		if line != "" && len(line)+1+len(word) > width {
			rows = append(rows, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		rows = append(rows, line)
	}
	return rows
}

func (u *maintenanceUI) reviewLines(root bool, width int) []string {
	var lines []string
	add := func(s string) { lines = append(lines, wrapMaintenance(s, width)...) }
	add(u.plan.workflow.group + " / " + u.plan.workflow.title)
	add(u.plan.workflow.description)
	if u.input != "" {
		add("Target: " + u.input)
	}
	add("")
	add("Selected command(s), in order:")
	if u.plan.workflow.mounts {
		for _, target := range []string{"/boot", "/efi"} {
			s := u.mountState[target]
			key := "b"
			if target == "/efi" {
				key = "e"
			}
			switch {
			case u.mountError != nil:
				add(target + ": mount state unavailable (disabled)")
			case !s.configured:
				add(target + ": not in fstab (disabled)")
			case s.mounted:
				add(target + ": already mounted")
			default:
				mark := "[ ]"
				if u.mounts[target] {
					mark = "[x]"
				}
				add(fmt.Sprintf("%s %s: mount %s (opt-in)", mark, key, target))
				if u.mounts[target] {
					add("  " + displayMaintenanceStep(maintenanceStep{program: "mount", args: []string{target}, privileged: true}, root))
				}
			}
		}
	}
	for _, s := range u.plan.steps {
		label := "read-only"
		if s.privileged {
			label = "mutating / privileged"
		}
		add("  " + displayMaintenanceStep(s, root) + "  [" + label + "]")
	}
	if len(u.plan.preview) > 0 {
		add("")
		add("Preview only (no mounts or sync):")
		for _, s := range u.plan.preview {
			add("  " + displayMaintenanceStep(s, root))
		}
	}
	if !root {
		mark := "off"
		if u.notify {
			mark = "on"
		}
		add("Desktop notification: " + mark + " (n toggles)")
	}
	return lines
}
func (u *maintenanceUI) render(t *maintenanceTerminal, root bool, w, h int) error {
	_, outputErr := fmt.Fprint(t.out, "\x1b[2J\x1b[H")
	line := func(s string) {
		if outputErr == nil {
			_, outputErr = fmt.Fprint(t.out, clipMaintenance(s, w)+"\r\n")
		}
	}
	if h < 8 || w < 28 {
		line("G2 maintenance - enlarge terminal")
		line("q / Ctrl-C exits")
		return outputErr
	}
	line(" G2  |  PORTAGE MAINTENANCE")
	line(strings.Repeat("-", w))
	switch u.mode {
	case "review":
		lines := u.reviewLines(root, w-1)
		body := h - 5
		u.reviewScroll = max(0, min(u.reviewScroll, max(0, len(lines)-body)))
		for i := u.reviewScroll; i < min(len(lines), u.reviewScroll+body); i++ {
			line(lines[i])
		}
		for i := min(len(lines), u.reviewScroll+body) - u.reviewScroll; i < body; i++ {
			line("")
		}
		line("r: run selected | p: preview | j/k: scroll | Esc: back")
	case "input":
		line(u.plan.workflow.group + " / " + u.plan.workflow.title)
		line(u.plan.workflow.prompt + ":")
		line("> " + u.input + "_")
		line("Enter: review | Esc: back")
	default:
		u.clamp()
		list := u.visible()
		line("Filter: " + u.filter + map[bool]string{true: "_", false: ""}[u.mode == "filter"])
		body := h - 7
		u.scroll = min(u.cursor, max(0, min(u.scroll, max(0, len(list)-body))))
		if u.cursor >= u.scroll+body {
			u.scroll = u.cursor - body + 1
		}
		// Wide terminals get a compact workflow rail and a context pane; narrow
		// terminals use the same state and a single scrolling list.
		leftWidth := min(52, w/2)
		wide := w >= 90
		var detail []string
		if len(list) > 0 && wide {
			v := list[u.cursor]
			detail = append(detail, "WORKFLOW", v.group+" / "+v.title, "")
			detail = append(detail, wrapMaintenanceDescription(v.description, w-leftWidth-4)...)
			if v.prompt != "" {
				detail = append(detail, "", "Target: "+v.prompt)
			}
			detail = append(detail, "", "Enter to review exact commands.", "No commands run from this screen.")
		}
		for i := range body {
			index := u.scroll + i
			row := ""
			if index < len(list) {
				v := list[index]
				mark := "  "
				if index == u.cursor {
					mark = "> "
				}
				row = mark + fmt.Sprintf("%-12s %s", v.group, v.title)
			}
			if wide {
				right := ""
				if i < len(detail) {
					right = detail[i]
				}
				line(fmt.Sprintf("%-*s | %s", leftWidth, clipMaintenance(row, leftWidth), clipMaintenance(right, w-leftWidth-3)))
			} else {
				line(row)
			}
		}
		if len(list) > 0 {
			if !wide {
				line("Selected: " + list[u.cursor].description)
			} else {
				line(fmt.Sprintf("%d/%d workflows", u.cursor+1, len(list)))
			}
		} else {
			line("No matching workflows")
		}

		line("j/k arrows | Tab category | / filter | Enter review | q quit")
	}
	if u.message != "" {
		line(u.message)
	} else if u.last.summary != "" {
		line("Last: " + u.last.summary)
	}
	return outputErr
}

func runMaintenanceTUI() error {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("maintenance requires an interactive terminal on stdin and stdout")
	}
	t := &maintenanceTerminal{in: os.Stdin, out: os.Stdout}
	r := maintenanceRunner{root: os.Geteuid() == 0, out: os.Stdout, mountState: actualMaintenanceMounts, run: func(program string, args []string) int {
		return foregroundMaintenanceCommand(os.Stdin, os.Stdout, os.Stderr, program, args)
	}}
	return runMaintenanceUI(t, r)
}

func runMaintenanceUI(t *maintenanceTerminal, r maintenanceRunner) (resultErr error) {
	if err := t.enter(); err != nil {
		return err
	}
	defer func() {
		if err := t.leave(); resultErr == nil && err != nil {
			resultErr = err
		}
	}()
	u := maintenanceUI{workflows: maintenanceWorkflows(), mode: "menu"}
	w, h := t.size()
	if err := u.render(t, r.root, w, h); err != nil {
		return err
	}
	for {
		key, err := maintenanceKey(int(t.in.Fd()))
		if err != nil {
			return err
		}
		nw, nh := t.size()
		if key == "" {
			if nw != w || nh != h {
				w, h = nw, nh
				if err := u.render(t, r.root, w, h); err != nil {
					return err
				}
			}
			continue
		}
		w, h = nw, nh
		if key == "ctrl-c" || key == "q" && u.mode == "menu" {
			if u.last.code != 0 {
				return &ExitError{Code: u.last.code, Err: errors.New(u.last.summary)}
			}
			return nil
		}
		switch u.mode {
		case "menu":
			switch key {
			case "up", "k":
				u.cursor--
			case "down", "j":
				u.cursor++
			case "home", "g":
				u.cursor = 0
			case "end", "G":
				u.cursor = len(u.visible()) - 1
			case "tab", "right":
				list := u.visible()
				if len(list) > 0 {
					group := list[u.cursor].group
					for j := u.cursor + 1; j < len(list); j++ {
						if list[j].group != group {
							u.cursor = j
							break
						}
					}
				}
			case "left":
				list := u.visible()
				if len(list) > 0 {
					group := list[u.cursor].group
					for j := u.cursor - 1; j >= 0; j-- {
						if list[j].group != group {
							u.cursor = j
							for u.cursor > 0 && list[u.cursor-1].group == list[u.cursor].group {
								u.cursor--
							}
							break
						}
					}
				}
			case "/":
				u.mode = "filter"
			case "escape":
				u.filter = ""
				u.cursor = 0
			case "enter":
				if list := u.visible(); len(list) > 0 {
					u.begin(list[u.cursor], r)
				}
			}
			u.clamp()
		case "filter":
			switch key {
			case "enter", "escape":
				u.mode = "menu"
			case "backspace":
				if len(u.filter) > 0 {
					u.filter = u.filter[:len(u.filter)-1]
				}
			default:
				if len(key) == 1 && len(u.filter) < 100 {
					u.filter += key
				}
			}
			u.cursor = 0
			u.scroll = 0
		case "input":
			switch key {
			case "escape":
				u.mode = "menu"
				u.message = ""
			case "enter":
				u.finishInput(r)
			case "backspace":
				if len(u.input) > 0 {
					u.input = u.input[:len(u.input)-1]
				}
			default:
				if len(key) == 1 && len(u.input) < 512 {
					u.input += key
				}
			}
		case "review":
			switch key {
			case "escape", "q":
				u.mode = "menu"
				u.message = ""
			case "up", "k":
				u.reviewScroll--
			case "down", "j":
				u.reviewScroll++
			case "b", "e":
				if u.plan.workflow.mounts && u.mountError == nil {
					target := "/boot"
					if key == "e" {
						target = "/efi"
					}
					s := u.mountState[target]
					if s.configured && !s.mounted {
						u.mounts[target] = !u.mounts[target]
					}
				}
			case "n":
				if !r.root {
					u.notify = !u.notify
				}
			case "p", "r":
				if h < 8 || w < 28 {
					u.message = "Enlarge the terminal to review the command"
					break
				}
				preview := key == "p"
				if preview && len(u.plan.preview) == 0 {
					u.message = "No separate preview for this workflow"
					break
				}
				if err := t.leave(); err != nil {
					return err
				}
				u.last = r.execute(u.plan, preview, u.mounts, u.notify)
				// Restore the original cooked settings even if an interrupted child changed them.
				if err := term.Restore(int(t.in.Fd()), t.original); err != nil {
					return err
				}
				if _, err := fmt.Fprintln(t.out, "Press Enter to return to the picker."); err != nil {
					if u.last.code != 0 {
						return &ExitError{Code: u.last.code, Err: errors.Join(errors.New(u.last.summary), err)}
					}
					return err
				}
				var b [1]byte
				for {
					if _, err := io.ReadFull(t.in, b[:]); err != nil {
						return err
					}
					if b[0] == '\n' || b[0] == '\r' {
						break
					}
				}
				if err := t.enter(); err != nil {
					return err
				}
				if !preview {
					u.mode = "menu"
				} else {
					u.mode = "review"
				}
				u.message = ""
			}
		}
		if err := u.render(t, r.root, w, h); err != nil {
			return err
		}
	}
}
