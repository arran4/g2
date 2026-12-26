package main

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arran4/g2"
	"golang.org/x/net/html"
)

// Test actual rendered links rather than checking template strings. The
// sample repository has a masked package and keywords, but no arch catalogue.
func TestGeneratedSampleNavigation(t *testing.T) {
	site, err := parseRepo(os.DirFS("../../test-repo"), ".", "test-repo", false, nil, SourceURL("test-repo"))
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := generateSite(dest, []*g2.SiteData{site}, 90*24*time.Hour, "3 months", GenerationInfo{}); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"/", "/g2/demo/"} {
		t.Run(prefix, func(t *testing.T) {
			if err := filepath.WalkDir(dest, func(filename string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() || !strings.HasSuffix(filename, ".html") {
					return nil
				}
				relative, err := filepath.Rel(dest, filename)
				if err != nil {
					return err
				}
				payload, err := os.ReadFile(filename)
				if err != nil {
					return err
				}
				document, err := html.Parse(bytes.NewReader(payload))
				if err != nil {
					return err
				}
				page := &url.URL{Scheme: "https", Host: "example.invalid", Path: prefix + filepath.ToSlash(relative)}
				var walk func(*html.Node)
				walk = func(node *html.Node) {
					for _, attr := range node.Attr {
						if attr.Key != "href" && attr.Key != "src" && attr.Key != "action" {
							continue
						}
						ref, err := url.Parse(attr.Val)
						if err != nil {
							t.Errorf("%s: invalid link %q", relative, attr.Val)
							continue
						}
						if ref.IsAbs() || ref.Host != "" || ref.Path == "" {
							continue
						}
						target := page.ResolveReference(ref)
						if !strings.HasPrefix(target.Path, prefix) {
							t.Errorf("%s: link %q escapes %s", relative, attr.Val, prefix)
							continue
						}
						local := filepath.Join(dest, strings.TrimPrefix(target.Path, prefix))
						if stat, err := os.Stat(local); err == nil && stat.IsDir() {
							local = filepath.Join(local, "index.html")
						}
						if _, err := os.Stat(local); err != nil {
							t.Errorf("%s: link %q targets missing %s", relative, attr.Val, target.Path)
						}
					}
					for child := node.FirstChild; child != nil; child = child.NextSibling {
						walk(child)
					}
				}
				walk(document)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCategoryVersionLinkDisambiguatesRepositories(t *testing.T) {
	sample := func(name, version string) *g2.SiteData {
		return &g2.SiteData{RepoName: name, Categories: []g2.CategoryData{{Name: "app-test", Packages: []g2.PackageData{{Name: "demo", Versions: []g2.VersionData{{Version: version}}}}}}}
	}
	first := sample("first", "1.0")
	second := sample("second", "2.0")
	const base = "../../"
	if got := categoryVersionLink(base, "app-test", "demo", "2.0", []*g2.SiteData{first, second}); got != "../../repos/second/categories/app-test/packages/demo/ebuild/2.0/" {
		t.Errorf("unique version should select its repository, got %s", got)
	}
	second = sample("second", "1.0")
	if got := categoryVersionLink(base, "app-test", "demo", "1.0", []*g2.SiteData{first, second}); got != "../../packages/app-test/demo/" {
		t.Errorf("ambiguous version should retain the package picker, got %s", got)
	}
}

func TestKeywordsOnlyLinkKnownArchitectures(t *testing.T) {
	result := string(formatKeywordsFunc("~amd64 arm64 -x86", "../../", []*AggArch{{Name: "amd64"}}))
	if !strings.Contains(result, "../../arches/amd64/") || strings.Contains(result, "arches/arm64") || strings.Contains(result, "arches/x86") || !strings.Contains(result, "arm64 -x86") {
		t.Errorf("unexpected keyword rendering: %s", result)
	}
}
