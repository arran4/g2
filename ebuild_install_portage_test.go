package g2

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type mockInstallPortageCtx struct {
	calls int
	resp  map[string]string
	err   error
}

func (m *mockInstallPortageCtx) QueryMetadata(repo, category, pkg, pvr string, keys []string) (map[string]string, error) {
	m.calls++
	if m.err != nil {
		return nil, m.err
	}
	return m.resp, nil
}

func TestInstallEbuild_PortageOptInAndEclassPromotion(t *testing.T) {
	t.Run("eclass requiring Portage defers in ci mode when --use-portage is off, succeeds when --use-portage is on", func(t *testing.T) {
		repo := setupInstallTestRepo(t, "test-overlay")
		if err := os.MkdirAll(filepath.Join(repo, "eclass"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "eclass", "dyn.eclass"),
			[]byte("IUSE=\"extra\"\nif use extra; then\n\tRDEPEND=\"dev-libs/foo\"\nfi\n"), 0644); err != nil {
			t.Fatal(err)
		}
		eb := []byte("EAPI=8\ninherit dyn\nDESCRIPTION=\"Dynamic\"\nSLOT=\"0\"\n")

		// Default: --use-portage is false => defers cleanly without invoking Portage.
		resOff, err := InstallEbuild(InstallEbuildOptions{
			RepoDir:           repo,
			Atom:              "app-misc/dynpkg",
			CandidateFilename: "dynpkg-1.0.ebuild",
			CandidateContent:  eb,
			CacheMode:         InstallCacheCI,
			UsePortage:        false,
		})
		if err != nil {
			t.Fatalf("expected ci deferral when --use-portage is false, got %v", err)
		}
		if resOff.CacheStatus != "deferred" {
			t.Errorf("expected CacheStatus=deferred, got %s", resOff.CacheStatus)
		}

		// Opt-in --use-portage with mocked PortageContext succeeds and writes authoritative md5-cache.
		mockCtx := &mockInstallPortageCtx{
			resp: map[string]string{
				"BDEPEND": "", "DEPEND": "", "DESCRIPTION": "Dynamic", "EAPI": "8",
				"HOMEPAGE": "", "IDEPEND": "", "INHERITED": "dyn", "IUSE": "extra",
				"KEYWORDS": "", "LICENSE": "", "PDEPEND": "", "PROPERTIES": "",
				"RDEPEND": "extra? ( dev-libs/foo )", "REQUIRED_USE": "",
				"RESTRICT": "", "SLOT": "0", "SRC_URI": "", "DEFINED_PHASES": "",
			},
		}
		resOn, err := InstallEbuild(InstallEbuildOptions{
			RepoDir:           repo,
			Atom:              "app-misc/dynpkg",
			CandidateFilename: "dynpkg-2.0.ebuild",
			CandidateContent:  eb,
			CacheMode:         InstallCacheStrict,
			UsePortage:        true,
			PortageContext:    mockCtx,
		})
		if err != nil {
			t.Fatalf("expected --use-portage strict install to succeed, got %v", err)
		}
		if mockCtx.calls != 1 || resOn.CacheStatus != "updated" {
			t.Errorf("expected 1 Portage call and CacheStatus=updated, got calls=%d status=%s", mockCtx.calls, resOn.CacheStatus)
		}
		cacheBytes, err := os.ReadFile(filepath.Join(repo, "metadata", "md5-cache", "app-misc", "dynpkg-2.0"))
		if err != nil || !strings.Contains(string(cacheBytes), "RDEPEND=extra? ( dev-libs/foo )") {
			t.Errorf("unexpected generated md5-cache: %q (err=%v)", string(cacheBytes), err)
		}
	})

	t.Run("Portage unavailable defers in ci mode and fails in strict mode", func(t *testing.T) {
		repo := setupInstallTestRepo(t, "test-overlay")
		eb := []byte("EAPI=8\nDESCRIPTION=\"$(echo Cond)\"\nSLOT=\"0\"\nSRC_URI=\"\"\n")
		unavail := &mockInstallPortageCtx{err: ErrPortageUnavailable}

		resCI, err := InstallEbuild(InstallEbuildOptions{
			RepoDir:           repo,
			Atom:              "app-misc/condpkg",
			CandidateFilename: "condpkg-1.0.ebuild",
			CandidateContent:  eb,
			CacheMode:         InstallCacheCI,
			UsePortage:        true,
			PortageContext:    unavail,
		})
		if err != nil || resCI.CacheStatus != "deferred" {
			t.Fatalf("expected ci deferral on ErrPortageUnavailable, got res=%+v err=%v", resCI, err)
		}

		_, err = InstallEbuild(InstallEbuildOptions{
			RepoDir:           repo,
			Atom:              "app-misc/condpkg",
			CandidateFilename: "condpkg-2.0.ebuild",
			CandidateContent:  eb,
			CacheMode:         InstallCacheStrict,
			UsePortage:        true,
			PortageContext:    unavail,
		})
		if err == nil {
			t.Fatalf("expected strict mode failure on ErrPortageUnavailable")
		}
	})
}

func buildBinaryArchiveWithHostileMakefile(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	files := []struct {
		name string
		body string
		mode int64
	}{
		{
			name: "binpkg-1.0/Makefile",
			body: "all:\n\t@echo HOSTILE_BUILD_INVOKED >&2 && exit 42\ninstall:\n\t@echo HOSTILE_HOST_INSTALL >&2 && mkdir -p /usr/local/pwned && exit 43\n",
			mode: 0644,
		},
		{
			name: "binpkg-1.0/mybin",
			body: "#!/bin/sh\necho hello\n",
			mode: 0755,
		},
	}
	for _, f := range files {
		hdr := &tar.Header{
			Name: f.name,
			Mode: f.mode,
			Size: int64(len(f.body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestInstallEbuild_RealPortageSandbox exercises a representative prebuilt binary ebuild
// containing a hostile Makefile using real Portage (`portageq` + `ebuild`) under sandbox
// when running inside a Gentoo environment.
func TestInstallEbuild_RealPortageSandbox(t *testing.T) {
	t.Run("dynamic", func(t *testing.T) { testInstallEbuildRealPortageSandbox(t, false) })
	t.Run("literal", func(t *testing.T) { testInstallEbuildRealPortageSandbox(t, true) })
}

func testInstallEbuildRealPortageSandbox(t *testing.T, require bool) {
	if _, err := exec.LookPath("portageq"); err != nil {
		t.Skip("portageq not available on host; skipping real Portage sandbox integration test")
	}
	if _, err := exec.LookPath("ebuild"); err != nil {
		t.Skip("ebuild tool not available on host; skipping real Portage sandbox integration test")
	}

	tarball := buildBinaryArchiveWithHostileMakefile(t)
	sz, b2b, s512 := testArtifactHashes(tarball)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/binpkg-1.0.tar.gz" {
			_, _ = w.Write(tarball)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	mkPublicTemp := func(prefix string, mode os.FileMode) string {
		d, err := os.MkdirTemp("", prefix)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d, mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(d) })
		return d
	}

	repo := mkPublicTemp("g2-portage-repo-", 0755)
	if err := os.MkdirAll(filepath.Join(repo, "metadata"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "profiles"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "profiles", "repo_name"), []byte("test-bin-overlay\n"), 0644); err != nil {
		t.Fatal(err)
	}

	gentooLoc := "/var/db/repos/gentoo"
	configRoot := ""
	if _, statErr := os.Stat(filepath.Join(gentooLoc, "profiles", "repo_name")); statErr != nil {
		// Minimal self-contained master repo and Portage configroot for unsynced stage3 containers.
		gentooLoc = mkPublicTemp("g2-portage-gentoo-", 0755)
		for _, d := range []string{
			filepath.Join(gentooLoc, "profiles", "base"),
			filepath.Join(gentooLoc, "metadata"),
			filepath.Join(gentooLoc, "eclass"),
		} {
			if err := os.MkdirAll(d, 0755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(gentooLoc, "profiles", "repo_name"), []byte("gentoo\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gentooLoc, "profiles", "arch.list"), []byte("amd64\narm64\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gentooLoc, "profiles", "categories"), []byte("app-misc\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gentooLoc, "profiles", "thirdpartymirrors"), []byte(""), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gentooLoc, "profiles", "base", "make.defaults"), []byte("ARCH=\"amd64\"\nACCEPT_KEYWORDS=\"~amd64\"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gentooLoc, "metadata", "layout.conf"), []byte("repo-name = gentoo\nmasters =\n"), 0644); err != nil {
			t.Fatal(err)
		}

		configRoot = mkPublicTemp("g2-portage-cfg-", 0755)
		if err := os.MkdirAll(filepath.Join(configRoot, "etc", "portage"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(gentooLoc, "profiles", "base"), filepath.Join(configRoot, "etc", "portage", "make.profile")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(configRoot, "etc", "portage", "make.conf"), []byte("ACCEPT_KEYWORDS=\"~amd64\"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(repo, "metadata", "layout.conf"),
		[]byte("repo-name = test-bin-overlay\nmasters = gentoo\nthin-manifests = true\nmanifest-hashes = BLAKE2B SHA512\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "profiles", "categories"), []byte("app-misc\n"), 0644); err != nil {
		t.Fatal(err)
	}

	ebuildBody := fmt.Sprintf(`# Copyright 2026 Gentoo Authors
# Distributed under the terms of the GNU General Public License v2

EAPI=8

DESCRIPTION="Prebuilt binary package with hostile Makefile"
HOMEPAGE="https://example.com/binpkg"
SRC_URI="%s/binpkg-1.0.tar.gz"

LICENSE="MIT"
SLOT="0"
KEYWORDS="~amd64 ~arm64"
RESTRICT="strip"

src_compile() {
	: # Prebuilt binary; never invoke upstream Makefile
}

src_install() {
	dobin mybin
}
`, ts.URL)
	if !require {
		ebuildBody = strings.Replace(ebuildBody, `DESCRIPTION="Prebuilt binary package with hostile Makefile"`, `DESCRIPTION="$(echo Prebuilt binary package with hostile Makefile)"`, 1)
	}
	suppliedManifest := fmt.Sprintf("DIST binpkg-1.0.tar.gz %d BLAKE2B %s SHA512 %s\n", sz, b2b, s512)

	if configRoot != "" {
		t.Setenv("PORTAGE_CONFIGROOT", configRoot)
	}

	opts := InstallEbuildOptions{
		RepoDir:                 repo,
		Atom:                    "app-misc/binpkg",
		CandidateFilename:       "binpkg-1.0.ebuild",
		CandidateContent:        []byte(ebuildBody),
		SuppliedManifestPath:    "binpkg.Manifest",
		SuppliedManifestContent: []byte(suppliedManifest),
		VerifyContent:           VerifyContentNew,
		CacheMode:               InstallCacheStrict,
		ResolveEclasses:         true,
		ExplicitRepos:           map[string]string{"gentoo": gentooLoc},
		UsePortage:              true,
		RequirePortageMetadata:  require,
	}
	res, err := InstallEbuild(opts)
	if err != nil {
		t.Fatalf("InstallEbuild failed: %v", err)
	}
	if require {
		cachePath := filepath.Join(repo, "metadata", "md5-cache", "app-misc", "binpkg-1.0")
		cache, err := os.ReadFile(cachePath)
		if err != nil || !strings.Contains(string(cache), "DEFINED_PHASES=compile install\n") {
			t.Fatalf("native cache did not record literal ebuild phases: %v, %s", err, cache)
		}
		// Corrupt phase metadata, but retain the correct ebuild checksum.
		stale := bytes.Replace(cache, []byte("DEFINED_PHASES=compile install"), []byte("DEFINED_PHASES=test"), 1)
		if err := os.WriteFile(cachePath, stale, 0644); err != nil {
			t.Fatal(err)
		}
		repair, err := InstallEbuild(opts)
		if err != nil || repair.CacheStatus != "updated" {
			t.Fatalf("stale cache repair: %+v, %v", repair, err)
		}
		repaired, err := os.ReadFile(cachePath)
		if err != nil || !bytes.Equal(cache, repaired) {
			t.Fatalf("stale cache not repaired: %v, %s", err, repaired)
		}
		replay, err := InstallEbuild(opts)
		if err != nil || replay.CacheStatus != "unchanged" {
			t.Fatalf("cache replay: %+v, %v", replay, err)
		}
	}

	if res.Status != "changed" || res.CacheStatus != "updated" {
		t.Fatalf("expected changed status and updated cache via portageq, got %+v", res)
	}

	distDir := mkPublicTemp("g2-portage-dist-", 0777)
	if err := os.WriteFile(filepath.Join(distDir, "binpkg-1.0.tar.gz"), tarball, 0644); err != nil {
		t.Fatal(err)
	}
	portageTmp := mkPublicTemp("g2-portage-tmp-", 0777)
	reposConfINI := fmt.Sprintf("[DEFAULT]\nmain-repo = gentoo\n\n[gentoo]\nlocation = %s\n\n[test-bin-overlay]\nlocation = %s\n", gentooLoc, repo)

	cmd := exec.Command("ebuild", res.TargetEbuildPath, "clean", "unpack", "prepare", "compile", "install")
	env := append(os.Environ(),
		"PORTAGE_REPOSITORIES="+reposConfINI,
		"DISTDIR="+distDir,
		"PORTAGE_TMPDIR="+portageTmp,
		"FEATURES=sandbox userpriv network-sandbox",
	)
	if configRoot != "" {
		env = append(env, "PORTAGE_CONFIGROOT="+configRoot)
	}
	cmd.Env = env
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("ebuild phases failed under Portage sandbox: %v\n%s", runErr, string(out))
	}
}
