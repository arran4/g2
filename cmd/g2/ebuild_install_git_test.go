package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arran4/g2"
)

func gitInstallTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func gitInstallCheckout(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git required for bare repository fixture")
	}
	root := t.TempDir()
	bare := filepath.Join(root, "remote.git")
	checkout := filepath.Join(root, "checkout")
	gitInstallTest(t, root, "init", "--bare", "--initial-branch=trunk", bare)
	gitInstallTest(t, root, "clone", bare, checkout)
	gitInstallTest(t, checkout, "config", "user.name", "Test User")
	gitInstallTest(t, checkout, "config", "user.email", "test@example.org")
	installFixtureFile(t, filepath.Join(checkout, "README"), "base")
	gitInstallTest(t, checkout, "add", "README")
	gitInstallTest(t, checkout, "commit", "-m", "initial")
	gitInstallTest(t, checkout, "push", "origin", "trunk")
	return checkout, bare
}

func TestInstallGitCommitAndPush(t *testing.T) {
	for _, mode := range []string{"commit", "push", "native-commit"} {
		t.Run(mode, func(t *testing.T) {
			checkout, bare := gitInstallCheckout(t)
			initial := gitInstallTest(t, checkout, "rev-parse", "HEAD")
			installFixtureFile(t, filepath.Join(checkout, "README"), "user's unrelated edit")
			candidate := filepath.Join(t.TempDir(), "demo-1.0.ebuild")
			installFixtureFile(t, candidate, transferEbuild)
			cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
			actualMode := mode
			backend := "go-git"
			if mode == "native-commit" {
				actualMode = "commit"
				backend = "git"
			}
			args := []string{"--mode", actualMode, "--git-backend", backend, "--from", candidate, "--to", checkout, "--atom", "app-misc/demo", "--cache-mode", "none", "--to-expected-base", initial}
			if err := cfg.cmdEbuildInstall(append([]string{"--dry-run"}, args...)); err != nil {
				t.Fatal(err)
			}
			if got := gitInstallTest(t, checkout, "rev-parse", "HEAD"); got != initial {
				t.Fatalf("dry-run changed head %s", got)
			}
			if _, err := os.Stat(filepath.Join(checkout, "app-misc")); !os.IsNotExist(err) {
				t.Fatalf("dry-run modified package: %v", err)
			}
			if err := cfg.cmdEbuildInstall(args); err != nil {
				t.Fatal(err)
			}
			updated := gitInstallTest(t, checkout, "rev-parse", "HEAD")
			if updated == initial {
				t.Fatal("no commit")
			}
			if got := gitInstallTest(t, checkout, "diff", "--name-only", initial, updated); got != "app-misc/demo/demo-1.0.ebuild" {
				t.Fatalf("unexpected committed paths %s", got)
			}
			if got := gitInstallTest(t, checkout, "status", "--porcelain"); !strings.Contains(got, " M README") && !strings.Contains(got, "M README") {
				t.Fatalf("unrelated edit lost %s", got)
			}
			remote := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk")
			if (mode == "push" && remote != updated) || (mode != "push" && remote != initial) {
				t.Fatalf("unexpected remote base %s", remote)
			}
			args = args[:len(args)-2] // omit stale explicit expected-base for a repeat
			if err := cfg.cmdEbuildInstall(args); err != nil {
				t.Fatal(err)
			}
			if got := gitInstallTest(t, checkout, "rev-parse", "HEAD"); got != updated {
				t.Fatal("repeat created another commit")
			}
		})
	}
}

func TestInstallGitRejectsDirtyIndexBeforeWrite(t *testing.T) {
	checkout, _ := gitInstallCheckout(t)
	installFixtureFile(t, filepath.Join(checkout, "README"), "staged edit")
	gitInstallTest(t, checkout, "add", "README")
	candidate := filepath.Join(t.TempDir(), "demo-1.0.ebuild")
	installFixtureFile(t, candidate, transferEbuild)
	cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
	err := cfg.cmdEbuildInstall([]string{"--mode", "commit", "--from", candidate, "--to", checkout, "--atom", "app-misc/demo", "--cache-mode", "none"})
	if err == nil || !strings.Contains(err.Error(), "index") {
		t.Fatalf("dirty index accepted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(checkout, "app-misc")); !os.IsNotExist(err) {
		t.Fatalf("dirty index failure wrote files: %v", err)
	}
}

func TestInstallGitRejectsAdvancedRemote(t *testing.T) {
	checkout, bare := gitInstallCheckout(t)
	initial := gitInstallTest(t, checkout, "rev-parse", "HEAD")
	tx, err := openInstallGitTransaction(checkout, installGitOptions{mode: "push", remote: "origin"})
	if err != nil {
		t.Fatal(err)
	}
	opts := g2.InstallEbuildOptions{RepoDir: checkout, Atom: "app-misc/demo", CandidateFilename: "demo-1.0.ebuild", CandidateContent: []byte(transferEbuild), CacheMode: g2.InstallCacheNone, BeforeApply: tx.BeforeApply}
	res, err := g2.InstallEbuild(opts)
	if err != nil {
		t.Fatal(err)
	}
	// Independent writer advances the destination after local installation has been planned.
	otherParent := t.TempDir()
	other := filepath.Join(otherParent, "other")
	gitInstallTest(t, otherParent, "clone", bare, other)
	gitInstallTest(t, other, "config", "user.name", "Other Writer")
	gitInstallTest(t, other, "config", "user.email", "other@example.org")
	installFixtureFile(t, filepath.Join(other, "README"), "remote advance")
	gitInstallTest(t, other, "add", "README")
	gitInstallTest(t, other, "commit", "-m", "independent advance")
	gitInstallTest(t, other, "push", "origin", "trunk")
	remote := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk")
	if err := tx.finish(res); err == nil {
		t.Fatal("concurrent remote advance accepted")
	}
	if got := gitInstallTest(t, bare, "rev-parse", "refs/heads/trunk"); got != remote {
		t.Fatal("remote changed after push rejection")
	}
	local := gitInstallTest(t, checkout, "rev-parse", "HEAD")
	if local == initial || tx.result.State != "committed" {
		t.Fatalf("local commit should remain available for manual recovery: %+v", tx.result)
	}
}

func TestInstallGitPackageScope(t *testing.T) {
	tx := &installGitTransaction{scope: "app-misc/demo"}
	for _, name := range []string{"app-misc/demo/files/patch", "metadata/md5-cache/app-misc/demo-1.0-r1", "metadata/cache/app-misc/demo-9999"} {
		if !tx.ownsPath(name) {
			t.Errorf("did not recognize %s", name)
		}
	}
	for _, name := range []string{"app-misc/demo-addons/demo-addons-1.ebuild", "metadata/md5-cache/app-misc/demo-addons-1", "metadata/md5-cache/dev-util/demo-1"} {
		if tx.ownsPath(name) {
			t.Errorf("unrelated path %s considered owned", name)
		}
	}
}
