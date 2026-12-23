package g2

import (
	"crypto/md5"
	"crypto/sha1"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

//go:embed testdata/eclass_snapshot/sources.json
var snapshotPins []byte

// Original test-only eclasses, unrelated to upstream implementation.
var mockEclassSources = map[string]string{
	"gentoo/xdg-utils": "IUSE=\"mock-xdg\"\nxdg-utils_src_install() { :; }\nEXPORT_FUNCTIONS src_install\n",
	"guru/mpv-plugin":  "IUSE=\"mock-mpv\"\nmpv-plugin_src_install() { :; }\nEXPORT_FUNCTIONS src_install\n",
}

func sourcePins(t *testing.T) []EclassSnapshot {
	t.Helper()
	var pins []EclassSnapshot
	if err := json.Unmarshal(snapshotPins, &pins); err != nil {
		t.Fatal(err)
	}
	if len(pins) == 0 {
		t.Fatal("no source pins")
	}
	return pins
}

func snapshotSourceKey(s EclassSnapshot) string { return s.Repository + "/" + s.Name }

func sourceSnapshots(t *testing.T) []EclassSnapshot {
	t.Helper()
	snapshots := sourcePins(t)
	for i := range snapshots {
		s := &snapshots[i]
		s.Revision = "mock-" + s.Repository
		s.Blob = ""
		s.MD5 = fmt.Sprintf("%x", md5.Sum([]byte(mockEclassSources[snapshotSourceKey(*s)])))
	}
	return snapshots
}

func checkedSnapshotSource(s EclassSnapshot, data []byte) (EclassSnapshot, error) {
	blob := sha1.New()
	if _, err := fmt.Fprintf(blob, "blob %d\x00", len(data)); err != nil {
		return s, err
	}
	if _, err := blob.Write(data); err != nil {
		return s, err
	}
	if got := fmt.Sprintf("%x", blob.Sum(nil)); got != s.Blob {
		return s, fmt.Errorf("source Git blob %s; expected %s", got, s.Blob)
	}
	s.MD5 = fmt.Sprintf("%x", md5.Sum(data))
	return s, nil
}

// Runtime-only source retrieval; neither the fetched bytes nor the native
// eclass contents are part of the source tree or embedded release catalogue.
func actualSnapshotSources(t *testing.T) ([]EclassSnapshot, map[string]string) {
	t.Helper()
	pins := sourcePins(t)
	sources := make(map[string]string, len(pins))
	client := &http.Client{Timeout: 30 * time.Second}
	for i, pin := range pins {
		var data []byte
		var err error
		if dir := os.Getenv("G2_ECLASS_SNAPSHOT_SOURCE_DIR"); dir != "" {
			data, err = os.ReadFile(filepath.Join(dir, pin.Repository+"-"+pin.Name+".eclass"))
		} else {
			url := "https://raw.githubusercontent.com/gentoo-mirror/" + pin.Repository + "/" + pin.Revision + "/eclass/" + pin.Name + ".eclass"
			for range 3 {
				data, err = fetchSnapshotSource(client, url)
				if err == nil {
					break
				}
			}
		}
		if err != nil {
			t.Fatalf("retrieving pinned %s: %v", snapshotSourceKey(pin), err)
		}
		snapshot, err := checkedSnapshotSource(pin, data)
		if err != nil {
			t.Fatalf("checking pinned %s: %v", snapshotSourceKey(pin), err)
		}
		pins[i] = snapshot
		sources[snapshotSourceKey(pin)] = string(data)
	}
	return pins, sources
}

func fetchSnapshotSource(client *http.Client, url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	const maxSourceBytes = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSourceBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSourceBytes {
		return nil, fmt.Errorf("source exceeds %d bytes", maxSourceBytes)
	}
	return data, nil
}

func TestEmbeddedEclassSnapshotData(t *testing.T) {
	got, err := EmbeddedEclassSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("G2_EXPECT_ECLASS_SNAPSHOT") == "1" {
		want, _ := actualSnapshotSources(t)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("embedded records differ from tested source pins: %v", got)
		}
	} else if len(got) != 0 {
		t.Fatalf("ordinary source build contains unexpected embedded records: %v", got)
	}
}

func TestEclassSnapshotSourceIdentity(t *testing.T) {
	for _, pin := range sourcePins(t) {
		if _, err := checkedSnapshotSource(pin, []byte(mockEclassSources[snapshotSourceKey(pin)])); err == nil {
			t.Fatalf("mock source accepted as pinned source: %s", snapshotSourceKey(pin))
		}
	}
}

func TestEclassSnapshotNativePortage(t *testing.T) {
	if os.Getenv("G2_TEST_NATIVE_ECLASS_SNAPSHOT") != "1" {
		t.Skip("enable native snapshot evaluation with G2_TEST_NATIVE_ECLASS_SNAPSHOT=1 and Portage 3.0.70")
	}
	t.Run("mock", func(t *testing.T) {
		verifyNativeEclassSnapshots(t, sourceSnapshots(t), mockEclassSources)
	})
	if dest := os.Getenv("G2_GENERATE_ECLASS_SNAPSHOT"); dest != "" {
		t.Run("pinned upstream", func(t *testing.T) {
			snapshots, sources := actualSnapshotSources(t)
			verifyNativeEclassSnapshots(t, snapshots, sources)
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
		})
	}
}

func verifyNativeEclassSnapshots(t *testing.T, snapshots []EclassSnapshot, sources map[string]string) {
	t.Helper()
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
		data, ok := sources[snapshotSourceKey(snapshot)]
		if !ok {
			t.Fatalf("missing source %s", snapshotSourceKey(snapshot))
		}
		write("repos/"+snapshot.Repository+"/eclass/"+snapshot.Name+".eclass", data)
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
}
