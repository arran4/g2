package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arran4/g2"
	ebuildlint "github.com/arran4/g2/lints/ebuild"
	"github.com/google/go-cmp/cmp"
	"golang.org/x/tools/txtar"
)

func TestInstallRetainedDistOwnership(t *testing.T) {
	// Category sanity fetches remote upstream categories, unrelated to DIST ownership.
	previous := ebuildlint.SkipForSiteGen
	ebuildlint.SkipForSiteGen = true
	t.Cleanup(func() { ebuildlint.SkipForSiteGen = previous })
	fixtures, err := filepath.Glob("testdata/install-retained-dist/*.txtar")
	if err != nil || len(fixtures) == 0 {
		t.Fatalf("finding fixtures: %v (%d)", err, len(fixtures))
	}
	for _, fixture := range fixtures {
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			archive, err := txtar.ParseFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			repo := t.TempDir()
			pkgDir := filepath.Join(repo, "app-misc", "demo")
			want := map[string]string{}
			var candidate, manifest []byte
			var wantResult string
			for _, file := range archive.Files {
				switch {
				case strings.HasPrefix(file.Name, "repo/"):
					dest := filepath.Join(repo, strings.TrimPrefix(file.Name, "repo/"))
					if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(dest, file.Data, 0644); err != nil {
						t.Fatal(err)
					}
				case file.Name == "candidate/demo-1.0.ebuild":
					candidate = file.Data
				case file.Name == "candidate/Manifest":
					manifest = file.Data
				case file.Name == "want/result.txt":
					wantResult = string(file.Data)
				case strings.HasPrefix(file.Name, "want/package/"):
					want[strings.TrimPrefix(file.Name, "want/package/")] = string(file.Data)
				default:
					t.Fatalf("unexpected fixture path %q", file.Name)
				}
			}
			result, installErr := g2.InstallEbuild(g2.InstallEbuildOptions{
				RepoDir:                 repo,
				Atom:                    "app-misc/demo",
				CandidateFilename:       "demo-1.0.ebuild",
				CandidateContent:        candidate,
				SuppliedManifestPath:    "candidate/Manifest",
				SuppliedManifestContent: manifest,
				VerifyContent:           g2.VerifyContentNone,
				CacheMode:               g2.InstallCacheNone,
				LintFunc:                defaultInstallLintFunc(g2.InstallCacheNone),
			})
			var gotResult strings.Builder
			fmt.Fprintf(&gotResult, "status=%s\naction=%s\nvalidation=%s\nmanifest=%s\nerror=%v\n", result.Status, result.Action, result.ValidationStatus, result.ManifestStatus, installErr)
			for _, finding := range result.Findings {
				if finding.RuleID == "OrphanedManifest" {
					gotResult.WriteString(finding.Message + "\n")
				}
			}
			if diff := cmp.Diff(wantResult, gotResult.String()); diff != "" {
				t.Errorf("install result mismatch (-want +got):\n%s", diff)
			}
			got := map[string]string{}
			if err := filepath.WalkDir(pkgDir, func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() {
					return nil
				}
				name, err := filepath.Rel(pkgDir, path)
				if err != nil {
					return err
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				got[filepath.ToSlash(name)] = string(data)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("package mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
