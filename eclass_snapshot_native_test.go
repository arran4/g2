package g2

import (
	"crypto/md5"
	"crypto/sha1"
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

//go:embed testdata/eclass_snapshot/*.eclass testdata/eclass_snapshot/sources.json
var snapshotSources embed.FS

func sourceSnapshots(t *testing.T) []EclassSnapshot {
	t.Helper()
	data, err := snapshotSources.ReadFile("testdata/eclass_snapshot/sources.json")
	if err != nil {
		t.Fatal(err)
	}
	var snapshots []EclassSnapshot
	if err := json.Unmarshal(data, &snapshots); err != nil {
		t.Fatal(err)
	}
	for i := range snapshots {
		s := &snapshots[i]
		data, err := snapshotSources.ReadFile("testdata/eclass_snapshot/" + s.Repository + "-" + s.Name + ".eclass")
		if err != nil {
			t.Fatal(err)
		}
		blob := sha1.New()
		if _, err := fmt.Fprintf(blob, "blob %d\x00", len(data)); err != nil {
			t.Fatal(err)
		}
		_, _ = blob.Write(data)
		if got := fmt.Sprintf("%x", blob.Sum(nil)); got != s.Blob {
			t.Fatalf("source Git blob %s; expected %s", got, s.Blob)
		}
		s.MD5 = fmt.Sprintf("%x", md5.Sum(data))
	}
	if len(snapshots) == 0 {
		t.Fatal("no source pins")
	}
	return snapshots
}

func TestEmbeddedEclassSnapshotData(t *testing.T) {
	got, err := EmbeddedEclassSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("G2_EXPECT_ECLASS_SNAPSHOT") == "1" {
		if !reflect.DeepEqual(got, sourceSnapshots(t)) {
			t.Fatalf("embedded records differ from tested source pins: %v", got)
		}
	} else if len(got) != 0 {
		t.Fatalf("ordinary source build contains unexpected embedded records: %v", got)
	}
}

func TestEclassSnapshotSourceIdentity(t *testing.T) {
	sourceSnapshots(t)
}

func TestEclassSnapshotNativePortage(t *testing.T) {
	if os.Getenv("G2_TEST_NATIVE_ECLASS_SNAPSHOT") != "1" {
		t.Skip("enable native snapshot evaluation with G2_TEST_NATIVE_ECLASS_SNAPSHOT=1 and Portage 3.0.70")
	}
	snapshots := sourceSnapshots(t)
	version, err := exec.Command("python3", "-c", "import portage; print(portage.VERSION)").CombinedOutput()
	if err != nil || strings.TrimSpace(string(version)) != "3.0.70" {
		t.Fatalf("expected Portage 3.0.70, got %s: %v", version, err)
	}
	root := t.TempDir()
	write := func(name, contents string) {
		t.Helper()
		filename := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, repo := range []struct{ name, masters string }{
		{"gentoo", ""}, {"guru", "gentoo"}, {"fixture", "gentoo guru"},
	} {
		dir := filepath.Join("repos", repo.name)
		write(filepath.Join(dir, "metadata/layout.conf"), "masters = "+repo.masters+"\ncache-formats = md5-dict\nthin-manifests = true\n")
		write(filepath.Join(dir, "profiles/categories"), "app-misc\n")
		write(filepath.Join(dir, "profiles/repo_name"), repo.name+"\n")
		write(filepath.Join(dir, "profiles/eapi"), "8\n")
	}
	write("repos/gentoo/profiles/minimal/eapi", "8\n")
	write("repos/gentoo/profiles/minimal/make.defaults", "ARCH=amd64\nCHOST=x86_64-pc-linux-gnu\nPORTAGE_TMPDIR="+filepath.Join(root, "tmp")+"\n")
	if err := os.MkdirAll(filepath.Join(root, "config/etc/portage"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "repos/gentoo/profiles/minimal"), filepath.Join(root, "config/etc/portage/make.profile")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"tmp", "cache"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0775); err != nil {
			t.Fatal(err)
		}
	}
	for _, snapshot := range snapshots {
		data, err := snapshotSources.ReadFile("testdata/eclass_snapshot/" + snapshot.Repository + "-" + snapshot.Name + ".eclass")
		if err != nil {
			t.Fatal(err)
		}
		write("repos/"+snapshot.Repository+"/eclass/"+snapshot.Name+".eclass", string(data))
	}
	const common = "DESCRIPTION=\"Metadata smoke test\"\nHOMEPAGE=\"https://example.invalid\"\nLICENSE=\"MIT\"\nSLOT=\"0\"\nKEYWORDS=\"~amd64\"\n"
	write("repos/fixture/app-misc/xdg-smoke/xdg-smoke-1.ebuild", "EAPI=8\ninherit xdg-utils\n"+common)
	write("repos/fixture/app-misc/xdg-smoke/Manifest", "")
	write("repos/fixture/app-misc/mpv-smoke/mpv-smoke-1.ebuild", "EAPI=8\nUSE_MPV=depend\ninherit mpv-plugin\n"+common)
	write("repos/fixture/app-misc/mpv-smoke/Manifest", "")
	repos := fmt.Sprintf("[DEFAULT]\nmain-repo = gentoo\n[gentoo]\nlocation = %s/repos/gentoo\n[guru]\nlocation = %s/repos/guru\n[fixture]\nlocation = %s/repos/fixture\n", root, root, root)
	cmd := exec.Command("egencache", "--config-root", filepath.Join(root, "config"), "--repositories-configuration", repos, "--cache-dir", filepath.Join(root, "cache"), "--repo=fixture", "--update", "--jobs=1", "app-misc/xdg-smoke", "app-misc/mpv-smoke")
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("native egencache failed: %v\n%s", err, output)
	}
	for _, snapshot := range snapshots {
		name := "xdg-smoke-1"
		if snapshot.Name == "mpv-plugin" {
			name = "mpv-smoke-1"
		}
		cache, err := os.ReadFile(filepath.Join(root, "repos/fixture/metadata/md5-cache/app-misc", name))
		if err != nil {
			t.Fatalf("read native cache: %v\n%s", err, output)
		}
		if !strings.Contains(string(cache), "_eclasses_="+snapshot.Name+"\t"+snapshot.MD5+"\n") {
			t.Fatalf("native cache hash for %s does not match embedded checksum: %s", snapshot.Name, cache)
		}
	}
	if dest := os.Getenv("G2_GENERATE_ECLASS_SNAPSHOT"); dest != "" {
		data, err := json.MarshalIndent(snapshots, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, append(data, '\n'), 0644); err != nil {
			t.Fatal(err)
		}
	}
}
