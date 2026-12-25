package g2

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallAuxFilesManifestAndConflicts(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "metadata"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "metadata", "layout.conf"), []byte("thin-manifests = false\n"), 0644); err != nil {
		t.Fatal(err)
	}
	opts := InstallEbuildOptions{RepoDir: repo, Atom: "app-misc/demo", CandidateFilename: "demo-1.0.ebuild", CandidateContent: []byte("EAPI=8\nDESCRIPTION=\"Test\"\nLICENSE=\"MIT\"\nSLOT=\"0\"\n"), CacheMode: InstallCacheNone, AuxFiles: map[string][]byte{"nested/a.conf": []byte("test")}}
	res, err := InstallEbuild(opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.ManifestResult.Manifest.GetEntry("nested/a.conf") == nil || res.ManifestResult.Manifest.GetEntry("demo-1.0.ebuild") == nil {
		t.Fatal("thick Manifest missing local entries")
	}
	res, err = InstallEbuild(opts)
	if err != nil || res.Status != "unchanged" {
		t.Fatalf("repeat install: %+v %v", res, err)
	}
	opts.AuxFiles["nested/a.conf"] = []byte("different")
	opts.CandidateFilename = "demo-2.0.ebuild"
	if _, err := InstallEbuild(opts); err == nil || !strings.Contains(err.Error(), "differs") {
		t.Fatalf("conflicting AUX accepted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "app-misc", "demo", "demo-2.0.ebuild")); !os.IsNotExist(err) {
		t.Fatalf("failed plan modified recipe: %v", err)
	}
	opts.AuxFiles = map[string][]byte{"../escape": []byte("escape")}
	if _, err := InstallEbuild(opts); err == nil {
		t.Fatal("unsafe AUX path accepted")
	}
}
