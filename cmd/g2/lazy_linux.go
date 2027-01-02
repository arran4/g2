//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"time"

	"golang.org/x/term"
)

// Only read-only discovery calls use this bounded, noninteractive adapter.
// Do not log the raw effective repos config (URIs may include credentials).
func actualLazyQuery(program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "NOCOLOR=yes")
	var out bytes.Buffer
	cmd.Stdout = &lazyBoundedWriter{out: &out, remaining: 2 * 1024 * 1024}
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s %s: %w", program, strings.Join(args, " "), err)
	}
	return out.String(), nil
}

type lazyBoundedWriter struct {
	out       io.Writer
	remaining int
}

func (w *lazyBoundedWriter) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		return 0, errors.New("discovery output exceeded limit")
	}
	n, err := w.out.Write(p)
	w.remaining -= n
	return n, err
}
func actualLazyMounts() (map[string]lazyMount, error) {
	a, err := os.ReadFile("/etc/fstab")
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	return lazyMounts(string(a), string(b)), nil
}
func readLazyLine(in io.Reader) (string, error) {
	var result strings.Builder
	var b [1]byte
	for {
		if _, err := io.ReadFull(in, b[:]); err != nil {
			return "", err
		}
		if b[0] == '\n' || b[0] == '\r' {
			return result.String(), nil
		}
		if result.Len() < 256 {
			result.WriteByte(b[0])
		}
	}
}
func runLazyTUI() error {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("lazy requires an interactive terminal on stdin and stdout")
	}
	t := &maintenanceTerminal{in: os.Stdin, out: os.Stdout}
	root := os.Geteuid() == 0
	d := lazyDiscovery{query: actualLazyQuery, readDir: os.ReadDir, readFile: os.ReadFile, mounts: actualLazyMounts, useRead: func(path string) ([]byte, error) {
		if err := lazySafeUseDir(lazyUseDir); err != nil {
			return nil, err
		}
		return lazySafeUseRead(path)
	}}
	r := lazyRunner{root: root, out: os.Stdout, mounts: actualLazyMounts, run: func(program string, args []string) int {
		return foregroundMaintenanceCommand(os.Stdin, os.Stdout, os.Stderr, program, args)
	}, confirmUnmount: func(m lazyMount) bool {
		_, _ = fmt.Fprintf(t.out, "Unmount %s (mounted by this run)? [y/N] ", m.target)
		s, err := readLazyLine(t.in)
		return err == nil && strings.EqualFold(strings.TrimSpace(s), "y")
	}}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return runLazyUI(t, r, d, func(which string) int {
		args := []string{which}
		if which == "world" {
			args = append(args, "tui")
		}
		return foregroundMaintenanceCommand(t.in, t.out, os.Stderr, self, args)
	})
}
func runLazyUI(t *maintenanceTerminal, r lazyRunner, d lazyDiscovery, external func(string) int) (resultErr error) {
	if err := t.enter(); err != nil {
		return err
	}
	defer func() {
		if err := t.leave(); resultErr == nil && err != nil {
			resultErr = err
		}
	}()
	self, _ := os.Executable()
	u := lazyUI{screen: "home", discovery: d, root: r.root, self: self}
	w, h := t.size()
	render := func() (bool, error) {
		screen, can := u.render(w, h)
		_, err := fmt.Fprint(t.out, "\x1b[2J\x1b[H", screen)
		return can, err
	}
	can, err := render()
	if err != nil {
		return err
	}
	for {
		key, err := maintenanceKey(int(t.in.Fd()))
		if err != nil {
			return err
		}
		nw, nh := t.size()
		if key == "" && nw == w && nh == h {
			continue
		}
		w, h = nw, nh
		if key != "" {
			run, quit := u.key(key)
			if quit {
				if u.last.code != 0 {
					return &ExitError{Code: u.last.code, Err: errors.New(u.last.summary)}
				}
				return nil
			}
			if run || u.external != "" {
				var p lazyPlan
				toolScreen := u.screen == "use-flags" || u.screen == "eselect-plan"
				if run {
					_, can = u.render(w, h)
					if !can {
						u.message = "Run blocked: display the complete valid plan before running"
						can, err = render()
						if err != nil {
							return err
						}
						continue
					}
					p, err = u.currentPlan()
					if err != nil {
						u.message = err.Error()
						can, err = render()
						if err != nil {
							return err
						}
						continue
					}
					// Re-read actual sets/repositories/mounts and ensure the plan is the same
					// one that was visible, not a changed plan silently executed after waiting.
					if toolScreen {
						if e := u.reverifyTool(p); e != nil {
							u.message = e.Error()
							can, err = render()
							if err != nil {
								return err
							}
							continue
						}
					} else {
						fresh := d.inventory()
						updated, e := lazyBuildPlan(u.settings, fresh)
						if e != nil || !reflect.DeepEqual(p, updated) {
							u.host = fresh
							u.message = "Host state changed or could not be reverified; review the refreshed plan"
							can, err = render()
							if err != nil {
								return err
							}
							continue
						}
					}
				}
				if err := t.leave(); err != nil {
					return err
				}
				if run {
					u.last = r.execute(p)
				} else {
					code := external(u.external)
					u.last = maintenanceResult{code: code, summary: fmt.Sprintf("%s exited %d", u.external, code)}
					u.external = ""
				}
				if err := term.Restore(int(t.in.Fd()), t.original); err != nil {
					return err
				}
				_, _ = fmt.Fprintln(t.out, "Press Enter to return to g2 lazy.")
				if _, err := readLazyLine(t.in); err != nil {
					return err
				}
				if err := t.enter(); err != nil {
					return err
				}
				u.message = ""
				if run && toolScreen {
					if u.screen == "use-flags" {
						u.back()
						if u.screen == "use-packages" {
							u.back()
						}
					} else {
						u.back()
						if u.screen == "eselect-choices" {
							u.back()
						}
					}
					u.message = u.last.summary
				} else if run && (u.settings.kind == "sync" || u.settings.kind == "dispatch") && u.last.code == 0 {
					u.screen = "home"
					u.stack = nil
					u.show("post-sync")
				} else if run {
					u.screen = "home"
					u.stack = nil
					u.group, u.row, u.scroll = 0, 0, 0
				}
			}
		}
		can, err = render()
		if err != nil {
			return err
		}
	}
}
