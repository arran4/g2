package g2

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestEbuild(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
		t.Fatalf("writing ebuild %s: %v", name, err)
	}
}

func writeTestManifest(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Manifest"), []byte(content), 0644); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}
}

func TestDeduplicateEbuildsRegression(t *testing.T) {
	dir := t.TempDir()

	writeTestEbuild(t, dir, "foo-1.0.ebuild", "EAPI=8\nDESCRIPTION=\"foo\"\nSLOT=\"0\"\nSRC_URI=\"https://example.com/good.tar.gz\"\n")
	writeTestEbuild(t, dir, "foo-1.0-r1.ebuild", "EAPI=8\nif true; then inherit pypi; fi\nDESCRIPTION=\"foo\"\nSLOT=\"0\"\n")

	originalManifest := "# Comments\n\nDIST good.tar.gz 123 SHA512 abc  \n"
	writeTestManifest(t, dir, originalManifest)

	report, err := DeduplicateEbuildsWithOptions([]string{dir}, DeduplicateOptions{})
	if err != nil {
		t.Fatalf("DeduplicateEbuildsWithOptions failed: %v", err)
	}
	if len(report.RemovedFiles) != 0 {
		t.Fatalf("Expected zero removed files when retained ebuild is uncertain, removed: %v", report.RemovedFiles)
	}
	if len(report.Packages) != 1 || report.Packages[0].Status != DeduplicateDeferred || report.Packages[0].Reason != "source-uncertain" {
		t.Fatalf("Expected package deferred (source-uncertain), got: %+v", report.Packages)
	}

	if _, err := os.Stat(filepath.Join(dir, "foo-1.0.ebuild")); err != nil {
		t.Fatalf("Expected foo-1.0.ebuild to remain untouched on deferral: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "foo-1.0-r1.ebuild")); err != nil {
		t.Fatalf("Expected foo-1.0-r1.ebuild to be retained: %v", err)
	}

	b, err := os.ReadFile(filepath.Join(dir, "Manifest"))
	if err != nil {
		t.Fatalf("reading manifest: %v", err)
	}
	if string(b) != originalManifest {
		t.Errorf("Expected exactly preserved manifest bytes, got:\n%q\nwant:\n%q", string(b), originalManifest)
	}
}

func TestDeduplicateEbuilds_AppImageAndSourceAuthority(t *testing.T) {
	t.Run("AppImage 0.1.35 -> 0.1.46 with inherit xdg-utils defers without modifying ebuilds, Manifest, or either cache tree", func(t *testing.T) {
		repo := t.TempDir()
		pkgDir := filepath.Join(repo, "app-misc", "flutter-datastore")
		oldEbuild := "EAPI=8\ninherit xdg-utils\nDESCRIPTION=\"AppImage\"\nSLOT=\"0\"\nSRC_URI=\"https://example.com/${PF}.AppImage\"\n"
		newEbuild := "EAPI=8\ninherit xdg-utils\nDESCRIPTION=\"AppImage\"\nSLOT=\"0\"\nSRC_URI=\"https://example.com/${PF}.AppImage\"\n"
		writeTestEbuild(t, pkgDir, "flutter-datastore-0.1.35.ebuild", oldEbuild)
		writeTestEbuild(t, pkgDir, "flutter-datastore-0.1.46.ebuild", newEbuild)

		origManifest := "DIST flutter-datastore-0.1.35.AppImage 100 SHA512 aaa\nDIST flutter-datastore-0.1.46.AppImage 200 SHA512 bbb\n"
		writeTestManifest(t, pkgDir, origManifest)

		md5Old := filepath.Join(repo, "metadata", "md5-cache", "app-misc", "flutter-datastore-0.1.35")
		pmsOld := filepath.Join(repo, "metadata", "cache", "app-misc", "flutter-datastore-0.1.35")
		for _, p := range []string{md5Old, pmsOld} {
			if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("EAPI=8\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}

		report, err := DeduplicateEbuildsWithOptions([]string{pkgDir}, DeduplicateOptions{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(report.Packages) != 1 || report.Packages[0].Status != DeduplicateDeferred || report.Packages[0].Reason != "source-uncertain" {
			t.Fatalf("expected deferred source-uncertain, got %+v", report.Packages)
		}

		for path, want := range map[string]string{
			filepath.Join(pkgDir, "flutter-datastore-0.1.35.ebuild"): oldEbuild,
			filepath.Join(pkgDir, "flutter-datastore-0.1.46.ebuild"): newEbuild,
			filepath.Join(pkgDir, "Manifest"):                        origManifest,
			md5Old:                                                   "EAPI=8\n",
			pmsOld:                                                   "EAPI=8\n",
		} {
			got, readErr := os.ReadFile(path)
			if readErr != nil || string(got) != want {
				t.Errorf("file %s modified on deferral: got=%q err=%v want=%q", path, string(got), readErr, want)
			}
		}
	})

	t.Run("Authoritative master eclass resolution removes obsolete ebuilds, DIST, and stale caches while preserving shared distfiles and sibling packages", func(t *testing.T) {
		repo := t.TempDir()
		master := t.TempDir()
		if err := os.MkdirAll(filepath.Join(repo, "metadata"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "metadata", "layout.conf"), []byte("masters = gentoo\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(master, "eclass"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(master, "eclass", "xdg-utils.eclass"), []byte("# xdg-utils\nxdg_icon_cache_update() { :; }\n"), 0644); err != nil {
			t.Fatal(err)
		}

		pkgDir := filepath.Join(repo, "app-misc", "demo")
		siblingDir := filepath.Join(repo, "app-misc", "other")
		writeTestEbuild(t, pkgDir, "demo-1.0-r1.ebuild", "EAPI=8\ninherit xdg-utils\nSLOT=\"0\"\nSRC_URI=\"https://example.com/shared.tar.gz https://example.com/${PF}.tar.gz\"\n")
		writeTestEbuild(t, pkgDir, "demo-1.0-r2.ebuild", "EAPI=8\ninherit xdg-utils\nSLOT=\"0\"\nSRC_URI=\"https://example.com/shared.tar.gz https://example.com/${P}.tar.gz https://example.com/${PVR}.patch\"\n")
		writeTestEbuild(t, siblingDir, "other-1.0.ebuild", "EAPI=8\nSLOT=\"0\"\n")

		writeTestManifest(t, pkgDir, strings.Join([]string{
			"DIST demo-1.0-r1.tar.gz 10 SHA512 aaa",
			"DIST demo-1.0.tar.gz 20 SHA512 bbb",
			"DIST 1.0-r2.patch 30 SHA512 ccc",
			"DIST shared.tar.gz 40 SHA512 ddd",
		}, "\n")+"\n")

		cacheRemove1 := filepath.Join(repo, "metadata", "md5-cache", "app-misc", "demo-1.0-r1")
		cacheRemove2 := filepath.Join(repo, "metadata", "cache", "app-misc", "demo-1.0-r1")
		cacheKeep := filepath.Join(repo, "metadata", "md5-cache", "app-misc", "demo-1.0-r2")
		cacheSibling := filepath.Join(repo, "metadata", "md5-cache", "app-misc", "other-1.0")
		for _, p := range []string{cacheRemove1, cacheRemove2, cacheKeep, cacheSibling} {
			if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("EAPI=8\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}

		opts := DeduplicateOptions{
			ExplicitRepos: map[string]string{"gentoo": master},
		}

		// Dry-run matches plan without mutating.
		dryRep, err := DeduplicateEbuildsWithOptions([]string{pkgDir}, DeduplicateOptions{
			DryRun:        true,
			ExplicitRepos: opts.ExplicitRepos,
		})
		if err != nil {
			t.Fatalf("dry-run failed: %v", err)
		}
		if len(dryRep.Packages) != 1 || dryRep.Packages[0].Status != DeduplicateChanged || len(dryRep.Packages[0].RemovedEbuilds) != 1 {
			t.Fatalf("unexpected dry-run report: %+v", dryRep.Packages)
		}
		if _, statErr := os.Stat(filepath.Join(pkgDir, "demo-1.0-r1.ebuild")); statErr != nil {
			t.Fatalf("dry-run deleted ebuild")
		}

		// Real run.
		rep, err := DeduplicateEbuildsWithOptions([]string{pkgDir}, opts)
		if err != nil {
			t.Fatalf("deduplicate failed: %v", err)
		}
		if len(rep.Packages) != 1 || rep.Packages[0].Status != DeduplicateChanged {
			t.Fatalf("unexpected report: %+v", rep.Packages)
		}

		if _, err := os.Stat(filepath.Join(pkgDir, "demo-1.0-r1.ebuild")); !os.IsNotExist(err) {
			t.Errorf("expected demo-1.0-r1.ebuild removed")
		}
		if _, err := os.Stat(cacheRemove1); !os.IsNotExist(err) {
			t.Errorf("expected %s removed", cacheRemove1)
		}
		if _, err := os.Stat(cacheRemove2); !os.IsNotExist(err) {
			t.Errorf("expected %s removed", cacheRemove2)
		}
		for _, keep := range []string{
			filepath.Join(pkgDir, "demo-1.0-r2.ebuild"),
			cacheKeep,
			cacheSibling,
			filepath.Join(siblingDir, "other-1.0.ebuild"),
		} {
			if _, err := os.Stat(keep); err != nil {
				t.Errorf("expected %s preserved: %v", keep, err)
			}
		}

		manBytes, err := os.ReadFile(filepath.Join(pkgDir, "Manifest"))
		if err != nil {
			t.Fatal(err)
		}
		manStr := string(manBytes)
		if strings.Contains(manStr, "demo-1.0-r1.tar.gz") {
			t.Errorf("expected obsolete demo-1.0-r1.tar.gz removed from Manifest: %s", manStr)
		}
		for _, keepDist := range []string{"shared.tar.gz", "demo-1.0.tar.gz", "1.0-r2.patch"} {
			if !strings.Contains(manStr, keepDist) {
				t.Errorf("expected %s retained in Manifest: %s", keepDist, manStr)
			}
		}

		// Repeat run is idempotent.
		rep2, err := DeduplicateEbuildsWithOptions([]string{pkgDir}, opts)
		if err != nil {
			t.Fatalf("repeat run failed: %v", err)
		}
		if len(rep2.Packages) != 1 || rep2.Packages[0].Status != DeduplicateUnchanged {
			t.Errorf("expected unchanged on repeat run, got %+v", rep2.Packages)
		}
	})
}

func TestDeduplicateEbuilds_PreflightAndApplyFailures(t *testing.T) {
	t.Run("Malformed Manifest fails preflight and leaves package untouched", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0.ebuild", "EAPI=8\nSLOT=\"0\"\n")
		writeTestEbuild(t, dir, "foo-2.0.ebuild", "EAPI=8\nSLOT=\"0\"\n")
		badManifest := "NOT_A_VALID_LINE\n"
		writeTestManifest(t, dir, badManifest)

		rep, err := DeduplicateEbuildsWithOptions([]string{dir}, DeduplicateOptions{})
		if err == nil {
			t.Fatalf("expected error on malformed Manifest")
		}
		if len(rep.Packages) != 1 || rep.Packages[0].Status != DeduplicateError {
			t.Errorf("expected DeduplicateError, got %+v", rep.Packages)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "foo-1.0.ebuild")); statErr != nil {
			t.Errorf("foo-1.0.ebuild should not be removed on preflight error")
		}
	})

	t.Run("Multi-package: deferred package does not block safe package", func(t *testing.T) {
		root := t.TempDir()
		safePkg := filepath.Join(root, "app-misc", "safe")
		uncertainPkg := filepath.Join(root, "app-misc", "uncertain")

		writeTestEbuild(t, safePkg, "safe-1.0.ebuild", "EAPI=8\nSLOT=\"0\"\n")
		writeTestEbuild(t, safePkg, "safe-2.0.ebuild", "EAPI=8\nSLOT=\"0\"\n")
		writeTestEbuild(t, uncertainPkg, "uncertain-1.0.ebuild", "EAPI=8\nSLOT=\"0\"\n")
		writeTestEbuild(t, uncertainPkg, "uncertain-2.0.ebuild", "EAPI=8\ninherit external\nSLOT=\"0\"\n")

		rep, err := DeduplicateEbuildsWithOptions([]string{root}, DeduplicateOptions{})
		if err != nil {
			t.Fatalf("expected multi-package run with deferred package to succeed, got %v", err)
		}
		if len(rep.Packages) != 2 {
			t.Fatalf("expected 2 package results, got %d", len(rep.Packages))
		}
		if _, err := os.Stat(filepath.Join(safePkg, "safe-1.0.ebuild")); !os.IsNotExist(err) {
			t.Errorf("expected safe-1.0.ebuild removed")
		}
		if _, err := os.Stat(filepath.Join(uncertainPkg, "uncertain-1.0.ebuild")); err != nil {
			t.Errorf("expected uncertain-1.0.ebuild preserved")
		}
	})

	t.Run("Injected delete failure mid-apply stops, reports completed/failed/pending, no rollback", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0.ebuild", "EAPI=8\nSLOT=\"0\"\n")
		writeTestEbuild(t, dir, "foo-2.0.ebuild", "EAPI=8\nSLOT=\"0\"\n")
		writeTestEbuild(t, dir, "foo-3.0.ebuild", "EAPI=8\nSLOT=\"0\"\n")
		writeTestManifest(t, dir, "DIST old.tar.gz 10 SHA512 abc\n")

		rep, err := DeduplicateEbuildsWithOptions([]string{dir}, DeduplicateOptions{
			ApplyOptions: ApplyOptions{
				RemoveFileFunc: func(p string) error {
					if filepath.Base(p) == "foo-2.0.ebuild" {
						return errors.New("injected unlink failure")
					}
					return os.Remove(p)
				},
			},
		})
		if err == nil {
			t.Fatalf("expected error on injected delete failure")
		}
		if len(rep.Packages) != 1 || rep.Packages[0].ApplyReport == nil {
			t.Fatalf("expected ApplyReport, got %+v", rep)
		}
		ar := rep.Packages[0].ApplyReport
		if !ar.Dirty || len(ar.Completed) != 1 || ar.Failed == nil || len(ar.Pending) != 1 {
			t.Errorf("unexpected apply report: completed=%d failed=%v pending=%d dirty=%v",
				len(ar.Completed), ar.Failed, len(ar.Pending), ar.Dirty)
		}
		// foo-1.0.ebuild remains deleted (no rollback), foo-2.0.ebuild and Manifest remain intact.
		if _, statErr := os.Stat(filepath.Join(dir, "foo-1.0.ebuild")); !os.IsNotExist(statErr) {
			t.Errorf("expected completed deletion to remain deleted (no automatic rollback)")
		}
		if _, statErr := os.Stat(filepath.Join(dir, "foo-2.0.ebuild")); statErr != nil {
			t.Errorf("expected failed deletion target to remain on disk")
		}
	})
}

func TestDeduplicateEbuildsWriteErrorRegression(t *testing.T) {
	dir := t.TempDir()

	writeTestEbuild(t, dir, "foo-1.0.ebuild", "EAPI=8\nDESCRIPTION=\"foo\"\nSLOT=\"0\"\nSRC_URI=\"https://example.com/old.tar.gz\"\n")
	writeTestEbuild(t, dir, "foo-2.0.ebuild", "EAPI=8\nDESCRIPTION=\"foo\"\nSLOT=\"0\"\nSRC_URI=\"https://example.com/good.tar.gz\"\n")
	writeTestManifest(t, dir, "DIST good.tar.gz 123 SHA512 abc\nDIST old.tar.gz 123 SHA512 def\n")

	atomicWriteManifestTestHook = func(path string, m *Manifest) error {
		return os.ErrPermission
	}
	t.Cleanup(func() { atomicWriteManifestTestHook = nil })

	removed, err := DeduplicateEbuilds([]string{dir})
	if err == nil {
		t.Fatalf("DeduplicateEbuilds expected to fail due to write error")
	}

	if len(removed) != 1 || filepath.Base(removed[0]) != "foo-1.0.ebuild" {
		t.Fatalf("Expected foo-1.0.ebuild to be removed before failure, got: %v", removed)
	}
}

func TestAtomicWriteManifestFailure(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "Manifest")
	m := &Manifest{}

	_ = os.Mkdir(manifestPath, 0755)

	err := AtomicWriteManifest(manifestPath, m)
	if err == nil {
		t.Fatalf("Expected AtomicWriteManifest to fail on directory rename")
	}
}

func TestAtomicWriteManifestTempFile(t *testing.T) {
	t.Run("Direct temp-path regression for AtomicWriteManifest", func(t *testing.T) {
		dir := t.TempDir()
		manifestPath := filepath.Join(dir, "Manifest")
		m := &Manifest{}

		tmpPath := filepath.Join(dir, "Manifest.preexisting.tmp")
		_ = os.WriteFile(tmpPath, []byte("garbage data"), 0644)

		err := AtomicWriteManifest(manifestPath, m)
		if err != nil {
			t.Fatalf("Expected AtomicWriteManifest to succeed, got %v", err)
		}

		b, err := os.ReadFile(tmpPath)
		if err != nil || string(b) != "garbage data" {
			t.Errorf("Pre-existing similar temp file clobbered or removed! Bytes: %q, err: %v", string(b), err)
		}
	})
}
