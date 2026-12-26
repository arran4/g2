package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const transferEbuild = "EAPI=8\nDESCRIPTION=\"Fixture\"\nLICENSE=\"MIT\"\nSLOT=\"0\"\n"

func installFixtureFile(t *testing.T, filename, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestInstallLocalTransfer(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	pkg := filepath.Join(src, "app-misc", "demo")
	installFixtureFile(t, filepath.Join(pkg, "demo-1.0.ebuild"), transferEbuild)
	installFixtureFile(t, filepath.Join(pkg, "demo-2.0-r1.ebuild"), transferEbuild)
	installFixtureFile(t, filepath.Join(pkg, "demo-9999.ebuild"), transferEbuild)
	installFixtureFile(t, filepath.Join(pkg, "metadata.xml"), "<pkgmetadata><maintainer type=\"person\"><email>example@example.org</email></maintainer></pkgmetadata>")
	installFixtureFile(t, filepath.Join(pkg, "files", "sub", "demo.conf"), "data")
	conf := filepath.Join(t.TempDir(), "repos.conf")
	installFixtureFile(t, conf, "[source]\nlocation = "+src+"\n[destination]\nlocation = "+dst+"\n")
	cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
	args := []string{"--from", "repo:source", "--to", "repo:destination", "--repos-conf", conf, "--cache-mode", "none", "app-misc/demo"}
	if err := cfg.cmdEbuildInstall(append([]string{"--dry-run"}, args...)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "app-misc")); !os.IsNotExist(err) {
		t.Fatalf("dry run changed destination: %v", err)
	}
	if err := cfg.cmdEbuildInstall(args); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"demo-2.0-r1.ebuild", "metadata.xml", "files/sub/demo.conf"} {
		if _, err := os.Stat(filepath.Join(dst, "app-misc", "demo", filepath.FromSlash(rel))); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "app-misc", "demo", "demo-9999.ebuild")); !os.IsNotExist(err) {
		t.Errorf("live unexpectedly installed: %v", err)
	}
	if err := cfg.cmdEbuildInstall([]string{"--from", src, "--to", dst, "--cache-mode", "none", "=app-misc/demo-1.0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "app-misc", "demo", "demo-1.0.ebuild")); err != nil {
		t.Fatal(err)
	}
}

func TestInstallFileSidecarsAndLegacy(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	ebuild := filepath.Join(src, "demo-1.0.ebuild")
	installFixtureFile(t, ebuild, transferEbuild)
	installFixtureFile(t, filepath.Join(src, "Manifest"), "broken manifest")
	installFixtureFile(t, filepath.Join(src, "metadata.xml"), "<pkgmetadata><maintainer type=\"person\"><email>example@example.org</email></maintainer></pkgmetadata>")
	cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
	args := []string{"--from", ebuild, "--to", dst, "--atom", "app-misc/demo", "--cache-mode", "none"}
	if err := cfg.cmdEbuildInstall(args); err == nil || !strings.Contains(err.Error(), "manifest") {
		t.Fatalf("invalid adjacent Manifest should fail: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "app-misc")); !os.IsNotExist(err) {
		t.Fatalf("unexpected change: %v", err)
	}
	goodManifest := filepath.Join(src, "explicit-manifest")
	installFixtureFile(t, goodManifest, "")
	attachment := filepath.Join(src, "demo.conf")
	installFixtureFile(t, attachment, "config")
	if err := cfg.cmdEbuildInstall(append([]string{"--manifest", goodManifest, "--file", attachment + "=sub/demo.conf"}, args...)); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "app-misc", "demo", "files", "sub", "demo.conf")); err != nil || string(b) != "config" {
		t.Fatalf("attachment: %q %v", string(b), err)
	}
	if _, err := os.Stat(filepath.Join(dst, "app-misc", "demo", "metadata.xml")); err != nil {
		t.Fatal(err)
	}
	// Legacy syntax executes the same validation, without repository-wide generations.
	installFixtureFile(t, filepath.Join(src, "Manifest"), "")
	other := filepath.Join(dst, "profile-sentinel")
	installFixtureFile(t, other, "unchanged")
	if err := cfg.cmdOverlayEbuildInstall([]string{"--category", "app-misc", ebuild, dst, "--", attachment}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "app-misc", "demo", "files", "demo.conf")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "profiles", "use.desc")); !os.IsNotExist(err) {
		t.Errorf("unexpected global generation: %v", err)
	}
}

func TestInstallSidecarExplicitDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	installFixtureFile(t, "Manifest", "not valid")
	name, _, err := readInstallSidecar("", "demo-1.ebuild", "Manifest")
	if err != nil || name != "" {
		t.Fatalf("bare filename discovered sidecar: %q %v", name, err)
	}
	name, b, err := readInstallSidecar("", "./demo-1.ebuild", "Manifest")
	if err != nil || name == "" || string(b) != "not valid" {
		t.Fatalf("explicit path missed sidecar: %q %v", name, err)
	}
}

func TestInstallLocationAmbiguous(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("demo", 0755); err != nil {
		t.Fatal(err)
	}
	configured := t.TempDir()
	conf := filepath.Join(t.TempDir(), "repos.conf")
	installFixtureFile(t, conf, "[demo]\nlocation = "+configured+"\n")
	loc := installLocations{reposConf: conf}
	if _, err := loc.resolve("demo", false, false); err == nil {
		t.Fatal("ambiguous location accepted")
	}
	if result, err := loc.resolve("repo:demo", false, false); err != nil || result.Path != configured {
		t.Fatalf("configured location: %+v %v", result, err)
	}
	if result, err := loc.resolve("dir:./demo", false, false); err != nil || result.Path != "./demo" {
		t.Fatalf("explicit directory: %+v %v", result, err)
	}
}

func TestInstallPackageDirectorySource(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	pkg := filepath.Join(src, "app-misc", "demo")
	for _, version := range []string{"1.0", "2.0-r1", "9999"} {
		installFixtureFile(t, filepath.Join(pkg, "demo-"+version+".ebuild"), transferEbuild)
	}
	installFixtureFile(t, filepath.Join(pkg, "Manifest"), "")
	installFixtureFile(t, filepath.Join(pkg, "metadata.xml"), "<pkgmetadata><maintainer type=\"person\"><email>example@example.org</email></maintainer></pkgmetadata>")
	installFixtureFile(t, filepath.Join(pkg, "files", "sub", "demo.conf"), "config")
	cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
	args := []string{"--from", "dir:" + pkg, "--to", dst, "--cache-mode", "none"}
	if err := cfg.cmdEbuildInstall(append([]string{"--dry-run"}, args...)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "app-misc")); !os.IsNotExist(err) {
		t.Fatalf("dry run changed destination: %v", err)
	}
	if err := cfg.cmdEbuildInstall(append(args, "app-misc/wrong")); err == nil {
		t.Fatal("mismatching positional package atom accepted")
	}
	if err := cfg.cmdEbuildInstall(args); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(dst, "app-misc", "demo")
	for _, rel := range []string{"demo-2.0-r1.ebuild", "metadata.xml", "files/sub/demo.conf"} {
		if _, err := os.Stat(filepath.Join(installed, filepath.FromSlash(rel))); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(installed, "demo-9999.ebuild")); !os.IsNotExist(err) {
		t.Errorf("live unexpectedly installed: %v", err)
	}
	t.Chdir(pkg)
	if err := cfg.cmdEbuildInstall([]string{"--from", ".", "--to", dst, "--cache-mode", "none", "=app-misc/demo-1.0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(installed, "demo-1.0.ebuild")); err != nil {
		t.Fatal(err)
	}
	if err := cfg.cmdEbuildInstall([]string{"--from", pkg, "--to", src, "--cache-mode", "none"}); err == nil {
		t.Fatal("same repository destination accepted")
	}
}
