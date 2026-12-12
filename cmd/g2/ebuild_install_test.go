package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arran4/g2"
)

func TestCmdEbuildInstall(t *testing.T) {
	mockFS := NewMockFS()

	ebuildContent := []byte(`EAPI=8
CATEGORY="app-test"
DESCRIPTION="Test"
LICENSE="MIT"
SLOT="0"
`)
	// Setup repo dir
	if err := mockFS.MkdirAll("repo", 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}

	cfg := &CmdEbuildArgConfig{
		MainArgConfig: &MainArgConfig{},
	}

	// Install from stdin
	stdin := bytes.NewReader(ebuildContent)

	if err := cfg.InstallEbuild(mockFS, []string{"-", "test-pkg-1.0.ebuild"}, "repo", stdin); err != nil {
		t.Fatalf("InstallEbuild failed: %v", err)
	}

	targetFile := "repo/app-test/test-pkg/test-pkg-1.0.ebuild"
	if _, err := fs.Stat(mockFS, targetFile); os.IsNotExist(err) {
		t.Errorf("Ebuild was not installed to expected path: %s", targetFile)
	}
}

func TestCmdEbuildInstall_CLIFlagsAndJSON(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "metadata"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "profiles"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "profiles", "repo_name"), []byte("cli-repo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "metadata", "layout.conf"), []byte("repo-name = cli-repo\n"), 0644); err != nil {
		t.Fatal(err)
	}

	candPath := filepath.Join(t.TempDir(), "demo-1.0.ebuild")
	if err := os.WriteFile(candPath, []byte("EAPI=8\nDESCRIPTION=\"CLI Demo\"\nLICENSE=\"MIT\"\nSLOT=\"0\"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := cfg.cmdEbuildInstall([]string{
		"--repo", repo,
		"--atom", "app-misc/demo",
		"--format=json",
		candPath,
	})
	_ = w.Close()
	os.Stdout = oldStdout
	if runErr != nil {
		t.Fatalf("cmdEbuildInstall failed: %v", runErr)
	}

	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	var res g2.InstallEbuildResult
	if err := json.Unmarshal(buf.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal json output: %v\nraw:\n%s", err, buf.String())
	}
	if res.Status != "changed" || res.ValidationStatus != "passed" || res.CacheStatus != "updated" {
		t.Errorf("unexpected install JSON result: %+v", res)
	}

	// Verify bad EAPI fails without --strict.
	badCand := filepath.Join(t.TempDir(), "demo-2.0.ebuild")
	if err := os.WriteFile(badCand, []byte("EAPI=5\nDESCRIPTION=\"Old EAPI\"\nSLOT=\"0\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.cmdEbuildInstall([]string{"--repo", repo, "--atom", "app-misc/demo", badCand}); err == nil || !strings.Contains(err.Error(), "validation") {
		t.Errorf("expected deprecated EAPI lint failure without --strict, got %v", err)
	}
}
