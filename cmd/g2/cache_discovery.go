package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/arran4/g2"
)

// cachePolicyForRepo adds discovery only when requested, retaining explicit
// configuration as authoritative and leaving existing callers unchanged.
func cachePolicyForRepo(mode, masters, reposConf, repoDir string, discover bool, getenv func(string) string) (*g2.CachePolicy, error) {
	policy, err := cachePolicy(mode, masters, reposConf)
	if err != nil || !discover {
		return policy, err
	}
	envPolicy, err := cachePolicy(mode, getenv("G2_MASTER_REPOS"), "")
	if err != nil {
		return nil, fmt.Errorf("G2_MASTER_REPOS: %w", err)
	}
	maps.Copy(envPolicy.ExplicitRepos, policy.ExplicitRepos)
	policy.ExplicitRepos = envPolicy.ExplicitRepos
	if reposConf == "" {
		policy.ReposConfPath = getenv("PORTAGE_REPOS_CONF")
	}
	absolute, err := filepath.Abs(repoDir)
	if err != nil {
		return nil, fmt.Errorf("resolving target repository: %w", err)
	}
	roots := []string{"/var/db/repos"}
	if dir := getenv("G2_MASTER_REPO_DIR"); dir != "" {
		roots = append(roots, dir)
	}
	roots = append(roots, filepath.Dir(absolute))
	runnerTemp := getenv("RUNNER_TEMP")
	if runnerTemp == "" {
		runnerTemp = os.TempDir()
	}
	roots = append(roots, filepath.Join(runnerTemp, "repos"))
	for i, root := range roots {
		roots[i], err = filepath.Abs(root)
		if err != nil {
			return nil, fmt.Errorf("resolving master root %q: %w", root, err)
		}
	}
	policy.DiscoverMaster = cacheMasterDiscovery{
		hostFS: os.DirFS("/"),
		roots:  roots,
		configured: func(name string) (*g2.RepoInfo, error) {
			return g2.ResolveRepo(name, "/etc/portage/repos.conf")
		},
	}.find
	return policy, nil
}

// cacheMasterDiscovery checks the declared identity, not simply the directory
// basename. All paths are absolute and hostFS is rooted at the filesystem root.
type cacheMasterDiscovery struct {
	hostFS     fs.FS
	roots      []string
	configured func(string) (*g2.RepoInfo, error)
}

func (d cacheMasterDiscovery) find(name string) (g2.MasterRepo, error) {
	if err := g2.ValidateRepoName(name); err != nil {
		return g2.MasterRepo{}, err
	}
	if d.configured != nil {
		info, err := d.configured(name)
		if err == nil {
			if info == nil || info.Location == "" || info.RepoName != name || !filepath.IsAbs(info.Location) {
				return g2.MasterRepo{}, fmt.Errorf("invalid configured master repository %q", name)
			}
			return d.at(name, info.Location)
		}
		if !errors.Is(err, g2.ErrRepoNotFound) {
			return g2.MasterRepo{}, fmt.Errorf("resolving configured master %q: %w", name, err)
		}
	}
	for _, root := range d.roots {
		location := filepath.Join(root, name)
		rel := strings.TrimPrefix(filepath.ToSlash(location), "/")
		if _, err := fs.Stat(d.hostFS, rel); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return g2.MasterRepo{}, fmt.Errorf("accessing master candidate %q: %w", location, err)
		}
		return d.at(name, location)
	}
	return g2.MasterRepo{}, fmt.Errorf("%w: %s", g2.ErrMasterUnavailable, name)
}

func (d cacheMasterDiscovery) at(name, location string) (g2.MasterRepo, error) {
	rel := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(location)), "/")
	repo, err := fs.Sub(d.hostFS, rel)
	if err != nil {
		return g2.MasterRepo{}, fmt.Errorf("opening master candidate %q: %w", location, err)
	}
	identity, err := fs.ReadFile(repo, "profiles/repo_name")
	if err != nil {
		return g2.MasterRepo{}, fmt.Errorf("reading master candidate identity at %q: %w", location, err)
	}
	if strings.TrimSpace(string(identity)) != name {
		return g2.MasterRepo{}, fmt.Errorf("master candidate %q identifies itself as %q, expected %q", location, strings.TrimSpace(string(identity)), name)
	}
	return g2.MasterRepo{Name: name, Path: location, FS: repo}, nil
}
