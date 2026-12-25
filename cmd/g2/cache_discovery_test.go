package main

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/arran4/g2"
)

func TestCacheMasterDiscovery(t *testing.T) {
	host := fstest.MapFS{
		"var/db/repos/gentoo/profiles/repo_name":        {Data: []byte("gentoo\n")},
		"var/db/repos/gentoo/eclass/example.eclass":     {Data: []byte("# system")},
		"runner/repos/gentoo/profiles/repo_name":        {Data: []byte("gentoo\n")},
		"runner/repos/gentoo/eclass/example.eclass":     {Data: []byte("# runner")},
		"runner/repos/guru/profiles/repo_name":          {Data: []byte("guru\n")},
		"runner/repos/bad/profiles/repo_name":           {Data: []byte("other\n")},
		"runner/repos/incomplete/eclass/example.eclass": {Data: []byte("# missing identity")},
		"configured/gentoo/profiles/repo_name":          {Data: []byte("gentoo\n")},
	}
	d := cacheMasterDiscovery{hostFS: host, roots: []string{"/var/db/repos", "/runner/repos"}}
	for name, want := range map[string]string{"gentoo": "/var/db/repos/gentoo", "guru": "/runner/repos/guru"} {
		r, err := d.find(name)
		if err != nil || r.Path != want {
			t.Fatalf("%s: got %+v, %v, want %s", name, r, err, want)
		}
	}
	r, err := d.find("gentoo")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := fs.ReadFile(r.FS, "eclass/example.eclass"); err != nil || string(data) != "# system" {
		t.Fatalf("incorrect master content: %q, %v", data, err)
	}
	if _, err := d.find("missing"); !errors.Is(err, g2.ErrMasterUnavailable) {
		t.Fatalf("missing master: %v", err)
	}
	for _, name := range []string{"bad", "incomplete", "../gentoo"} {
		if _, err := d.find(name); err == nil || errors.Is(err, g2.ErrMasterUnavailable) {
			t.Fatalf("%s should be a hard error: %v", name, err)
		}
	}
	d.configured = func(name string) (*g2.RepoInfo, error) {
		return &g2.RepoInfo{RepoName: name, Location: "/configured/gentoo"}, nil
	}
	if r, err := d.find("gentoo"); err != nil || r.Path != "/configured/gentoo" {
		t.Fatalf("configuration should take precedence: %+v %v", r, err)
	}
	d.configured = func(string) (*g2.RepoInfo, error) { return nil, g2.ErrRepoNotFound }
	if r, err := d.find("gentoo"); err != nil || r.Path != "/var/db/repos/gentoo" {
		t.Fatalf("missing configuration should fall back: %+v %v", r, err)
	}
	d.configured = func(string) (*g2.RepoInfo, error) { return nil, fs.ErrPermission }
	if _, err := d.find("gentoo"); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("configuration failure should not fall back: %v", err)
	}
}

func TestCachePolicyDiscoveryOptIn(t *testing.T) {
	env := map[string]string{
		"G2_MASTER_REPOS":    "gentoo=/env/gentoo,guru=/env/guru",
		"PORTAGE_REPOS_CONF": "/env/repos.conf",
	}
	getenv := func(key string) string { return env[key] }
	p, err := cachePolicyForRepo("ci", "gentoo=/cli/gentoo", "", ".", false, getenv)
	if err != nil || p.DiscoverMaster != nil || p.ReposConfPath != "" || len(p.ExplicitRepos) != 1 {
		t.Fatalf("non-opt-in policy changed: %+v %v", p, err)
	}
	p, err = cachePolicyForRepo("ci", "gentoo=/cli/gentoo", "", ".", true, getenv)
	if err != nil || p.DiscoverMaster == nil || p.ExplicitRepos["gentoo"] != "/cli/gentoo" ||
		p.ExplicitRepos["guru"] != "/env/guru" || p.ReposConfPath != "/env/repos.conf" {
		t.Fatalf("bad opt-in policy: %+v %v", p, err)
	}
	p, err = cachePolicyForRepo("ci", "", "/cli/repos.conf", ".", true, getenv)
	if err != nil || p.ReposConfPath != "/cli/repos.conf" {
		t.Fatalf("explicit repos.conf should win: %+v %v", p, err)
	}
	env["G2_MASTER_REPOS"] = "malformed"
	if _, err := cachePolicyForRepo("ci", "", "", ".", true, getenv); err == nil {
		t.Fatal("malformed mapping was ignored")
	}
}

func TestCacheGenerationWithDiscoveredMaster(t *testing.T) {
	layout := []byte("masters = fixture-master\n")
	input := fstest.MapFS{
		"metadata/layout.conf":          {Data: layout},
		"profiles/repo_name":            {Data: []byte("fixture-overlay\n")},
		"sys-apps/test/test-1.0.ebuild": {Data: []byte("DESCRIPTION=\"Cache discovery test\"\nINHERITED=\"example\"\n")},
	}
	cache := NewMemCacheFS(input)
	host := fstest.MapFS{
		"root/fixture-master/profiles/repo_name":    {Data: []byte("fixture-master\n")},
		"root/fixture-master/eclass/example.eclass": {Data: []byte("# fixture eclass\n")},
	}
	policy := g2.NewCachePolicy(g2.CacheModeCI)
	policy.DiscoverMaster = cacheMasterDiscovery{hostFS: host, roots: []string{"/root"}}.find
	if err := g2.GenerateCacheFS(cache, ".", []string{"sys-apps/test"}, policy); err != nil {
		t.Fatal(err)
	}
	path := "metadata/md5-cache/sys-apps/test-1.0"
	content, err := fs.ReadFile(cache, path)
	if err != nil || !strings.Contains(string(content), "_eclasses_=example\t") {
		t.Fatalf("missing master eclass checksum: %q, %v", content, err)
	}
	if err := doCacheVerify(cache, ".", policy); err != nil {
		t.Fatal(err)
	}
	before := snapshotMapFS(cache.Map)
	delete(host, "root/fixture-master/profiles/repo_name")
	if err := g2.GenerateCacheFS(cache, ".", []string{"sys-apps/test"}, policy); err == nil || errors.Is(err, g2.ErrCacheEvaluationUnavailable) {
		t.Fatalf("invalid repository identity must fail hard: %v", err)
	}
	assertMapFSSnapshotEqual(t, before, snapshotMapFS(cache.Map))
	delete(host, "root/fixture-master/eclass/example.eclass")
	if err := g2.GenerateCacheFS(cache, ".", []string{"sys-apps/test"}, policy); !errors.Is(err, g2.ErrCacheEvaluationUnavailable) {
		t.Fatalf("unavailable master should preserve CI behavior: %v", err)
	}
	assertMapFSSnapshotEqual(t, before, snapshotMapFS(cache.Map))
	if string(cache.Map["metadata/layout.conf"].Data) != string(layout) ||
		string(cache.Map["profiles/repo_name"].Data) != "fixture-overlay\n" {
		t.Fatal("cache generation altered repository metadata")
	}
}
