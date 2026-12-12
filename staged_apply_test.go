package g2

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyStagedMutations(t *testing.T) {
	t.Run("rejects path outside allowed roots without mutating", func(t *testing.T) {
		root := t.TempDir()
		pkgRoot := filepath.Join(root, "app-misc", "foo")
		if err := os.MkdirAll(pkgRoot, 0755); err != nil {
			t.Fatal(err)
		}
		outsideFile := filepath.Join(root, "outside.txt")
		if err := os.WriteFile(outsideFile, []byte("keep"), 0644); err != nil {
			t.Fatal(err)
		}

		_, err := ApplyStagedMutations([]PlannedMutation{
			{Op: MutationWrite, Path: filepath.Join(pkgRoot, "ok.txt"), Content: []byte("new"), Mode: 0644},
			{Op: MutationDelete, Path: outsideFile},
		}, ApplyOptions{AllowedRoots: []string{pkgRoot}})
		if err == nil {
			t.Fatalf("expected error for path outside allowed roots")
		}
		if _, statErr := os.Stat(filepath.Join(pkgRoot, "ok.txt")); !os.IsNotExist(statErr) {
			t.Errorf("preflight failure should not write ok.txt")
		}
		b, _ := os.ReadFile(outsideFile)
		if string(b) != "keep" {
			t.Errorf("outsideFile was modified")
		}
	})

	t.Run("rejects symlink escape outside allowed roots", func(t *testing.T) {
		root := t.TempDir()
		pkgRoot := filepath.Join(root, "pkg")
		outsideDir := filepath.Join(root, "outside")
		if err := os.MkdirAll(pkgRoot, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(outsideDir, 0755); err != nil {
			t.Fatal(err)
		}
		escapeLink := filepath.Join(pkgRoot, "escape")
		if err := os.Symlink(outsideDir, escapeLink); err != nil {
			t.Fatal(err)
		}

		_, err := ApplyStagedMutations([]PlannedMutation{
			{Op: MutationWrite, Path: filepath.Join(escapeLink, "pwn.txt"), Content: []byte("x"), Mode: 0644},
		}, ApplyOptions{AllowedRoots: []string{pkgRoot}})
		if err == nil || !strings.Contains(err.Error(), "outside allowed roots") {
			t.Fatalf("expected symlink escape error, got %v", err)
		}
	})

	t.Run("detects stale ExpectedPreSHA256 before any mutation", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "Manifest")
		if err := os.WriteFile(target, []byte("concurrent update"), 0644); err != nil {
			t.Fatal(err)
		}
		_, err := ApplyStagedMutations([]PlannedMutation{
			{Op: MutationWrite, Path: filepath.Join(dir, "a.ebuild"), Content: []byte("x"), Mode: 0644},
			{Op: MutationWrite, Path: target, Content: []byte("new"), Mode: 0644, ExpectedPreSHA256: sha256Hex([]byte("stale"))},
		}, ApplyOptions{AllowedRoots: []string{dir}})
		if err == nil || !strings.Contains(err.Error(), "stale-state") {
			t.Fatalf("expected stale-state preflight error, got %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "a.ebuild")); !os.IsNotExist(statErr) {
			t.Errorf("a.ebuild should not be written when preflight fails")
		}
	})

	t.Run("dry-run returns pending plan with zero disk changes", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "foo-1.0.ebuild")
		report, err := ApplyStagedMutations([]PlannedMutation{
			{Op: MutationWrite, Path: target, Kind: "ebuild", Content: []byte("EAPI=8\n"), Mode: 0644},
		}, ApplyOptions{AllowedRoots: []string{dir}, DryRun: true})
		if err != nil {
			t.Fatalf("dry-run failed: %v", err)
		}
		if !report.DryRun || len(report.Pending) != 1 || len(report.Completed) != 0 {
			t.Errorf("unexpected dry-run report: %+v", report)
		}
		if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
			t.Errorf("dry-run should not write file")
		}
	})

	t.Run("mid-apply failure stops immediately, reports completed/failed/pending, and does not roll back", func(t *testing.T) {
		dir := t.TempDir()
		f1 := filepath.Join(dir, "first.txt")
		f2 := filepath.Join(dir, "second.txt")
		f3 := filepath.Join(dir, "third.txt")

		report, err := ApplyStagedMutations([]PlannedMutation{
			{Op: MutationWrite, Path: f1, Kind: "ebuild", Content: []byte("first"), Mode: 0644},
			{Op: MutationWrite, Path: f2, Kind: "manifest", Content: []byte("second"), Mode: 0644},
			{Op: MutationWrite, Path: f3, Kind: "cache", Content: []byte("third"), Mode: 0644},
		}, ApplyOptions{
			AllowedRoots: []string{dir},
			WriteFileFunc: func(p string, data []byte, perm fs.FileMode) error {
				if filepath.Base(p) == "second.txt" {
					return errors.New("injected disk full")
				}
				return AtomicWriteFile(p, data, perm)
			},
		})
		if err == nil {
			t.Fatalf("expected apply error")
		}
		if !report.Dirty {
			t.Errorf("expected Dirty=true")
		}
		if len(report.Completed) != 1 || report.Completed[0].Path != f1 {
			t.Errorf("expected Completed=[%s], got %+v", f1, report.Completed)
		}
		if report.Failed == nil || report.Failed.Path != f2 {
			t.Errorf("expected Failed=%s, got %+v", f2, report.Failed)
		}
		if len(report.Pending) != 1 || report.Pending[0].Path != f3 {
			t.Errorf("expected Pending=[%s], got %+v", f3, report.Pending)
		}
		if !strings.Contains(report.RecoveryAdvice, "no automatic rollback") {
			t.Errorf("expected explicit no-rollback advice, got %q", report.RecoveryAdvice)
		}
		// Verify first.txt was NOT rolled back.
		b, readErr := os.ReadFile(f1)
		if readErr != nil || string(b) != "first" {
			t.Errorf("expected completed mutation %s to remain on disk (no rollback), got %q err=%v", f1, string(b), readErr)
		}
	})
}
