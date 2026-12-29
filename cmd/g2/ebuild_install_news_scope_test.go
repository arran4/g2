package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arran4/g2"
	"github.com/arran4/g2/lints"
	"github.com/google/go-cmp/cmp"
)

func TestPreparedInstallNewsScope(t *testing.T) {
	repo := t.TempDir()
	newsPath := "metadata/news/2026-11-05-example/2026-11-05-example.en.txt"
	news := `Title: An intentionally overlong news heading unrelated to this package
Author: Example Author <author@example.com>
Posted: 2026-11-05
Revision: 1
News-Item-Format: 2.0

Unrelated news body.
`
	fixture := map[string]string{
		"profiles/repo_name":   "demo\n",
		"profiles/categories":  "app-misc\n",
		"metadata/layout.conf": "repo-name = demo\nmasters =\n",
		newsPath:               news,
	}
	for name, content := range fixture {
		dest := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	candidate := `# Copyright 2026 Gentoo Authors
# Distributed under the terms of the GNU General Public License v2

EAPI=8
DESCRIPTION="A sufficiently descriptive test package"
HOMEPAGE="https://example.org"
LICENSE="MIT"
SLOT="0"
KEYWORDS="~amd64"
`
	pkg := filepath.Join(t.TempDir(), "demo-1.0.ebuild")
	if err := os.WriteFile(pkg, []byte(candidate), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
	before := snapshotDir(t, repo)
	args := []string{"--repo", repo, "--atom", "app-misc/demo", "--format", "json"}
	install := func(extra ...string) (g2.InstallEbuildResult, error) {
		t.Helper()
		out, err := captureStdout(t, func() error {
			return cfg.cmdEbuildInstall(append(append([]string(nil), args...), extra...))
		})
		var result g2.InstallEbuildResult
		if jsonErr := json.Unmarshal([]byte(out), &result); jsonErr != nil {
			t.Fatalf("install JSON: %v\n%s", jsonErr, out)
		}
		for _, finding := range result.Findings {
			if finding.RuleID == "NewsValidity" {
				t.Fatalf("package validation reported unrelated news: %+v", finding)
			}
		}
		return result, err
	}
	dry, err := install("--dry-run", pkg)
	if err != nil || dry.ValidationStatus != "passed" || dry.Status != "changed" {
		t.Fatalf("valid dry-run: %+v, %v", dry, err)
	}
	assertSnapshotEqual(t, before, snapshotDir(t, repo))

	applied, err := install(pkg)
	if err != nil || applied.ValidationStatus != "passed" || applied.Status != "changed" {
		t.Fatalf("valid apply: %+v, %v", applied, err)
	}
	got := snapshotDir(t, repo)
	for name, content := range before {
		if got[name] != content {
			t.Errorf("existing fixture changed: %s", name)
		}
	}
	if got["app-misc/demo/demo-1.0.ebuild"] != candidate || got["metadata/md5-cache/app-misc/demo-1.0"] == "" {
		t.Fatalf("valid candidate or cache missing: %v", got)
	}

	bad := filepath.Join(t.TempDir(), "demo-2.0.ebuild")
	if err := os.WriteFile(bad, []byte(strings.Replace(candidate, "EAPI=8", "EAPI=4", 1)), 0644); err != nil {
		t.Fatal(err)
	}
	invalid, err := install(bad)
	if err == nil || invalid.ValidationStatus != "failed" || invalid.Status != "error" {
		t.Fatalf("invalid package accepted: %+v, %v", invalid, err)
	}
	foundObsolete := false
	for _, finding := range invalid.Findings {
		if finding.RuleID == "EAPIDeprecated" && finding.Severity == "Error" {
			foundObsolete = true
		}
	}
	if !foundObsolete {
		t.Fatalf("actual package error not enforced: %+v", invalid.Findings)
	}
	if diff := cmp.Diff(got, snapshotDir(t, repo)); diff != "" {
		t.Fatalf("invalid candidate changed repository (-want +got):\n%s", diff)
	}

	// Both full command spellings must report the same repository finding, while
	// package selection excludes it. Repeated calls must not consume the finding.
	for _, tc := range []struct {
		name string
		args []string
		repo bool
	}{
		{"canonical full", []string{"repo", "--format", "json", "--only-tag", "news", repo}, true},
		{"legacy full", []string{"--format", "json", "--only-tag", "news", repo}, true},
		{"canonical package", []string{"package", "--format", "json", "--only-tag", "news", repo, "app-misc/demo"}, false},
		{"legacy package", []string{"--format", "json", "--only-tag", "news", repo, "app-misc/demo"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := captureStdout(t, func() error { return cfg.MainArgConfig.cmdLint(tc.args) })
			var results []lints.LintResult
			if jsonErr := json.Unmarshal([]byte(out), &results); jsonErr != nil {
				t.Fatalf("lint JSON: %v\n%s", jsonErr, out)
			}
			if !tc.repo {
				if err != nil || len(results) != 0 {
					t.Fatalf("package lint returned repository news: %s, %v", out, err)
				}
				return
			}
			if err == nil || len(results) != 1 {
				t.Fatalf("expected one full repository news error: %s, %v", out, err)
			}
			got := results[0]
			if got.RuleMetadata.ID != "NewsValidity" || got.RuleMetadata.Severity != lints.SeverityError || got.File != newsPath || got.Line != 1 || got.Message != "[Error] Title exceeds maximum length of 50 characters" {
				t.Fatalf("unexpected repository news finding: %+v", got)
			}
		})
	}
	assertSnapshotEqual(t, got, snapshotDir(t, repo))
}
