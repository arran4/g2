//go:build linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Only the helper process owns the PTY as its controlling terminal. The fake
// executables exercise the real foreground exec path without Portage or sudo.
func TestMaintenancePTYHelper(t *testing.T) {
	if os.Getenv("G2_MAINTENANCE_PTY_HELPER") != "1" {
		return
	}
	terminal := &maintenanceTerminal{in: os.Stdin, out: os.Stdout}
	r := maintenanceRunner{out: os.Stdout, mountState: func() (map[string]maintenanceMountState, error) {
		return map[string]maintenanceMountState{"/boot": {}, "/efi": {}}, nil
	}, run: func(program string, args []string) int {
		return foregroundMaintenanceCommand(os.Stdin, os.Stdout, os.Stderr, program, args)
	}}
	if err := runMaintenanceUI(terminal, r); err != nil {
		var exit *ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.Code)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

type maintenancePTY struct {
	master, slave *os.File
	mu            sync.Mutex
	output        bytes.Buffer
	done          chan error
}

func openMaintenancePTY(t *testing.T, root string) *maintenancePTY {
	t.Helper()
	return openMaintenancePTYFor(t, root, "TestMaintenancePTYHelper")
}
func openMaintenancePTYFor(t *testing.T, root, helper string) *maintenancePTY {
	t.Helper()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("PTY unavailable: %v", err)
	}
	master := os.NewFile(uintptr(fd), "maintenance-pty-master")
	t.Cleanup(func() { _ = master.Close() })
	if err = unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Skipf("PTY unlock unavailable: %v", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Skipf("PTY slave unavailable: %v", err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("PTY slave unavailable: %v", err)
	}
	t.Cleanup(func() { _ = slave.Close() })
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 100}); err != nil {
		t.Fatal(err)
	}
	original, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+helper+"$")
	cmd.Env = append(os.Environ(), "G2_MAINTENANCE_PTY_HELPER=1", "PATH="+root+":/usr/bin:/bin", "MAINT_FAKE_LOG="+filepath.Join(root, "calls"))
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err = cmd.Start(); err != nil {
		t.Skipf("controlling PTY unavailable: %v", err)
	}
	p := &maintenancePTY{master: master, slave: slave, done: make(chan error, 1)}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				p.mu.Lock()
				p.output.Write(buf[:n])
				p.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	var reaped atomic.Bool
	go func() { err := cmd.Wait(); reaped.Store(true); p.done <- err }()
	t.Cleanup(func() {
		if !reaped.Load() {
			_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
		}
		if t.Failed() {
			t.Logf("PTY output: %q", p.text())
		}
	})
	// The PTY original modes are checked once the helper exits, before closing
	// the slave. Keep them available as a narrow closure for each test.
	t.Cleanup(func() {
		if reaped.Load() {
			after, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
			if err != nil || after.Lflag != original.Lflag || after.Iflag != original.Iflag || after.Oflag != original.Oflag {
				t.Errorf("terminal modes not restored: %#v %v (wanted %#v)", after, err, original)
			}
		}
	})
	return p
}
func (p *maintenancePTY) text() string { p.mu.Lock(); defer p.mu.Unlock(); return p.output.String() }
func (p *maintenancePTY) mark() int    { return len(p.text()) }
func (p *maintenancePTY) send(t *testing.T, s string) {
	t.Helper()
	if _, err := io.WriteString(p.master, s); err != nil {
		t.Fatal(err)
	}
}
func (p *maintenancePTY) wait(t *testing.T, mark int, want string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(p.text()[mark:], want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("terminal never displayed %q after offset %d", want, mark)
}
func (p *maintenancePTY) exit(t *testing.T, want int) {
	t.Helper()
	select {
	case err := <-p.done:
		got := 0
		if err != nil {
			var e *exec.ExitError
			if !errors.As(err, &e) {
				t.Fatal(err)
			}
			got = e.ExitCode()
		}
		if got != want {
			t.Fatalf("exit %d want %d", got, want)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("PTY child did not exit")
	}
}
func maintenanceFakeCommands(t *testing.T, scenario string) string {
	t.Helper()
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte("#!/bin/sh\nset -eu\n"+body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("sudo", `printf 'sudo' >> "$MAINT_FAKE_LOG"; printf ' <%s>' "$@" >> "$MAINT_FAKE_LOG"; printf '\n' >> "$MAINT_FAKE_LOG"
[ "$1" = -- ]; shift; exec "$@"
`)
	write("notify-send", `printf 'notify' >> "$MAINT_FAKE_LOG"; printf ' <%s>' "$@" >> "$MAINT_FAKE_LOG"; printf '\n' >> "$MAINT_FAKE_LOG"
`)
	body := `printf 'emerge' >> "$MAINT_FAKE_LOG"; printf ' <%s>' "$@" >> "$MAINT_FAKE_LOG"; printf '\n' >> "$MAINT_FAKE_LOG"
[ -t 0 ] && [ -t 1 ]
stty -a | grep -Eq '(^|[; ])icanon([ ;]|$)'
stty -a | grep -Eq '(^|[; ])isig([ ;]|$)'
case "$1" in
  -p*) echo PLAN_ONLY; exit 0;;
  --sync) echo SYNC_RUNNING; `
	switch scenario {
	case "fail":
		body += "exit 128"
	case "interrupt":
		body += "sleep 30; exit 0"
	default:
		body += "exit 0"
	}
	body += `;;
  -a*) echo FOREGROUND_ASK; read -r answer; printf 'answer <%s>\n' "$answer" >> "$MAINT_FAKE_LOG"; [ "$answer" = y ]; stty -echo -icanon; exit 0;;
esac
exit 99
`
	write("emerge", body)
	return root
}
func TestMaintenancePTY(t *testing.T) {
	for _, tc := range []struct {
		scenario string
		want     int
	}{{"fail", 128}, {"success", 0}, {"interrupt", 130}} {
		t.Run(tc.scenario, func(t *testing.T) {
			root := maintenanceFakeCommands(t, tc.scenario)
			p := openMaintenancePTY(t, root)
			p.wait(t, 0, "Sync and update world")
			if _, err := os.Stat(filepath.Join(root, "calls")); !os.IsNotExist(err) {
				t.Fatal("opening picker executed a command")
			}
			m := p.mark()
			p.send(t, "\r")
			p.wait(t, m, "Selected command(s), in order")
			if _, err := os.Stat(filepath.Join(root, "calls")); !os.IsNotExist(err) {
				t.Fatal("review executed a command")
			}
			if tc.scenario == "fail" {
				m = p.mark()
				p.send(t, "\x1b")
				p.wait(t, m, "Enter review")
				if _, err := os.Stat(filepath.Join(root, "calls")); !os.IsNotExist(err) {
					t.Fatal("cancelled review executed a command")
				}
				m = p.mark()
				p.send(t, "\r")
				p.wait(t, m, "Selected command(s), in order")
				m = p.mark()
				p.send(t, "p")
				p.wait(t, m, "PLAN_ONLY")
				p.wait(t, m, "Press Enter to return")
				m = p.mark()
				p.send(t, "\r")
				p.wait(t, m, "Selected command(s), in order")
			}
			m = p.mark()
			p.send(t, "r")
			p.wait(t, m, "SYNC_RUNNING")
			if tc.scenario == "success" {
				p.wait(t, m, "FOREGROUND_ASK")
				p.send(t, "y\n")
			}
			if tc.scenario == "interrupt" {
				p.send(t, "\x03")
			}
			p.wait(t, m, "Press Enter to return")
			m = p.mark()
			p.send(t, "\r")
			p.wait(t, m, "G2  |  PORTAGE MAINTENANCE")
			p.send(t, "q")
			p.exit(t, tc.want)
			b, err := os.ReadFile(filepath.Join(root, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			log := string(b)
			if tc.scenario == "success" {
				if !strings.Contains(log, "answer <y>") || !strings.Contains(log, "<Commands exited successfully (exit 0)>") {
					t.Fatal(log)
				}
			} else if strings.Contains(log, "<-avuDNU>") {
				t.Fatalf("world started after failed or interrupted sync: %s", log)
			}
			if tc.want != 0 && !strings.Contains(log, fmt.Sprintf("<Failed or interrupted (exit %d)>", tc.want)) {
				t.Fatal(log)
			}
			if tc.scenario == "fail" && !strings.HasPrefix(log, "emerge <-pvuDNU>") {
				t.Fatalf("preview was not unprivileged: %s", log)
			}
		})
	}
}

func TestMaintenanceRenderWriteFailure(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "closed-output")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	u := maintenanceUI{workflows: maintenanceWorkflows(), mode: "menu"}
	if err := u.render(&maintenanceTerminal{out: f}, false, 100, 24); err == nil {
		t.Fatal("render succeeded without writable output")
	}
}
