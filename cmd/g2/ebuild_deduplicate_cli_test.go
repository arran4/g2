package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/arran4/g2"
)

func TestCmdEbuildDeduplicate_CLIAndJSON(t *testing.T) {
	repo := t.TempDir()
	pkgDir := filepath.Join(repo, "app-misc", "cli-test")
	if err := os.MkdirAll(pkgDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "cli-test-1.0.ebuild"), []byte("EAPI=8\ninherit xdg-utils\nSLOT=\"0\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "cli-test-2.0.ebuild"), []byte("EAPI=8\ninherit xdg-utils\nSLOT=\"0\"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := cfg.cmdEbuildDeduplicate([]string{"--format=json", "--dry-run", pkgDir})
	_ = w.Close()
	os.Stdout = oldStdout
	if runErr != nil {
		t.Fatalf("expected deferred deduplicate to exit 0, got %v", runErr)
	}

	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	var rep g2.DeduplicateReport
	if err := json.Unmarshal(buf.Bytes(), &rep); err != nil {
		t.Fatalf("invalid json output: %v\nraw:\n%s", err, buf.String())
	}
	if !rep.DryRun || len(rep.Packages) != 1 || rep.Packages[0].Status != g2.DeduplicateDeferred || rep.Packages[0].Reason != "source-uncertain" {
		t.Errorf("unexpected JSON deduplicate report: %+v", rep)
	}
	if _, statErr := os.Stat(filepath.Join(pkgDir, "cli-test-1.0.ebuild")); statErr != nil {
		t.Errorf("deferred deduplicate removed file")
	}

	// Strict mode on uncertain package must exit nonzero.
	if err := cfg.cmdEbuildDeduplicate([]string{"--mode=strict", pkgDir}); err == nil {
		t.Errorf("expected nonzero error in strict mode when sources are uncertain")
	}
}
