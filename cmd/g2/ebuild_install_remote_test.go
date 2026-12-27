package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallRemoteSourcePinned(t *testing.T) {
	checkout, bare := gitInstallCheckout(t)
	packageDir := filepath.Join(checkout, "app-misc", "demo")
	installFixtureFile(t, filepath.Join(packageDir, "demo-1.0.ebuild"), transferEbuild)
	installFixtureFile(t, filepath.Join(packageDir, "files", "sample.conf"), "v1")
	gitInstallTest(t, checkout, "add", "app-misc")
	gitInstallTest(t, checkout, "commit", "-m", "first recipe")
	first := gitInstallTest(t, checkout, "rev-parse", "HEAD")
	gitInstallTest(t, checkout, "tag", "-am", "first release", "v1")
	gitInstallTest(t, checkout, "branch", "v1")
	installFixtureFile(t, filepath.Join(packageDir, "demo-2.0.ebuild"), transferEbuild)
	installFixtureFile(t, filepath.Join(packageDir, "files", "sample.conf"), "v2")
	gitInstallTest(t, checkout, "add", "app-misc")
	gitInstallTest(t, checkout, "commit", "-m", "second recipe")
	gitInstallTest(t, checkout, "push", "origin", "--all")
	gitInstallTest(t, checkout, "push", "origin", "--tags")
	second := gitInstallTest(t, checkout, "rev-parse", "HEAD")
	for _, backend := range []string{"git:", "git-cli:"} {
		t.Run(backend, func(t *testing.T) {
			t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			clone := func(ref string) (string, *installSourceSnapshot, func(), error) {
				if backend == "git-cli:" {
					return checkoutNativeInstallSource(bare, ref, nativeInstallSourceRunner(os.Environ()))
				}
				return checkoutInstallSource(bare, ref)
			}
			for _, fixture := range []struct{ ref, want, version, attachment string }{
				{"", second, "2.0", "v2"}, {"refs/tags/v1", first, "1.0", "v1"},
				{first, first, "1.0", "v1"}, {"refs/heads/v1", first, "1.0", "v1"},
			} {
				t.Run(fixture.ref, func(t *testing.T) {
					root, snapshot, cleanup, err := clone(fixture.ref)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(cleanup)
					if snapshot.Commit != fixture.want {
						t.Fatalf("resolved %v; wanted %s", snapshot, fixture.want)
					}
					cleanup()
					if _, err := os.Stat(root); !os.IsNotExist(err) {
						t.Fatal("temporary checkout not removed")
					}
					dest := t.TempDir()
					cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
					args := []string{"--from", backend + bare, "--to", dest, "--cache-mode", "none", "--from-ref", fixture.ref, "app-misc/demo"}
					if err := cfg.cmdEbuildInstall(args); err != nil {
						t.Fatal(err)
					}
					installed := filepath.Join(dest, "app-misc", "demo")
					if _, err := os.Stat(filepath.Join(installed, "demo-"+fixture.version+".ebuild")); err != nil {
						t.Fatal(err)
					}
					a, err := os.ReadFile(filepath.Join(installed, "files", "sample.conf"))
					if err != nil || string(a) != fixture.attachment {
						t.Fatalf("attachment %q, error %v", a, err)
					}
				})
			}
			for _, ref := range []string{"v1", "missing", "trunk~1", "-n", "HEAD^{commit}"} {
				_, _, cleanup, err := clone(ref)
				if err == nil {
					cleanup()
					t.Fatalf("unexpectedly accepted %q", ref)
				}
			}
		})
	}
}

func TestInstallRemoteURL(t *testing.T) {
	for _, input := range []string{"git:https://git.example.org/org/overlay.git", "ssh://git@git.example.org/org/overlay.git", "git@git.example.org:org/overlay.git", "git:./repository.git", "git-cli:https://git.example.org/org/overlay.git", "git-cli:./repository.git", "git-cli:ssh://git@example.org/repo.git"} {
		if _, remote, err := installGitURL(input); !remote || err != nil {
			t.Fatalf("rejected %q: %v", input, err)
		}
	}
	for _, input := range []string{"https://secret@git.example.org/repo", "ssh://user:secret@git.example.org/repo", "http://git.example.org/repo", "https://git.example.org/org/overlay/raw/main/app-misc/demo/demo-1.ebuild", "git:relative-without-selector", "git-cli:relative-without-selector", "git-cli:https://secret@example.org/repo", "git-cli:ext::sh -c echo"} {
		if _, _, err := installGitURL(input); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe or credential-bearing error for %q: %v", input, err)
		}
	}
}

func TestNativeInstallSourceExplicitOnly(t *testing.T) {
	_, bare := gitInstallCheckout(t)
	t.Setenv("PATH", t.TempDir())
	if _, _, closeFailed, err := checkoutNativeInstallSource(bare, "", nativeInstallSourceRunner(os.Environ())); err == nil {
		closeFailed()
		t.Fatal("native selector silently fell back")
	}
	cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
	dest := t.TempDir()
	for _, args := range [][]string{
		{"--from", "git-cli:" + bare, "--from-token-env", "ANY_TOKEN", "--to", dest, "app-misc/demo"},
		{"--from", "git-cli:" + bare, "--from-token-user", "user", "--to", dest, "app-misc/demo"},
		{"--from", "git:" + bare, "--to", "git-cli:" + dest, "--mode", "apply", "app-misc/demo"},
	} {
		err := cfg.cmdEbuildInstall(args)
		if err == nil || !strings.Contains(err.Error(), "git-cli:") {
			t.Fatalf("expected explicit git-cli diagnostic: %v", err)
		}
	}
}

func TestNativeSourceIgnoresCallerRepositoryVariables(t *testing.T) {
	checkout, bare := gitInstallCheckout(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_DIR", filepath.Join(checkout, ".git"))
	t.Setenv("GIT_WORK_TREE", checkout)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(checkout, ".git", "index"))
	root, _, cleanup, err := checkoutNativeInstallSource(bare, "", nativeInstallSourceRunner(os.Environ()))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if contents, err := os.ReadFile(filepath.Join(root, "README")); err != nil || string(contents) != "base" {
		t.Fatalf("private snapshot not isolated: %q %v", contents, err)
	}
}
