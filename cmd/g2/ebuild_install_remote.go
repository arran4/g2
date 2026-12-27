package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

// Git selectors deliberately do not treat bare directory paths as remote repos.
func installGitURL(value string) (string, bool, error) {
	name, typed := strings.CutPrefix(value, "git:")
	if native, ok := strings.CutPrefix(value, "git-cli:"); ok {
		name, typed = native, true
	}
	if !typed && !strings.Contains(name, "://") && !strings.HasPrefix(name, "git@") {
		return "", false, nil
	}
	if typed && filepath.IsAbs(name) && !strings.Contains(name, "://") {
		return name, true, nil
	}
	if typed && (strings.HasPrefix(name, "./") || strings.HasPrefix(name, "../")) {
		abs, err := filepath.Abs(name)
		return abs, true, err
	}
	if strings.HasPrefix(name, "git@") && strings.Contains(name, ":") && !strings.Contains(name, "://") {
		return name, true, nil
	}
	u, err := url.Parse(name)
	if err != nil || u == nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "ssh") || u.RawQuery != "" || u.Fragment != "" {
		return "", true, fmt.Errorf("git locations require HTTPS, SSH or an explicitly selected local repository")
	}
	if !typed && strings.HasSuffix(u.Path, ".ebuild") {
		return "", true, fmt.Errorf("direct ebuild URLs are not supported; download the file or select a Git repository")
	}
	if u.User != nil {
		if _, hasPassword := u.User.Password(); hasPassword || u.Scheme == "https" {
			return "", true, fmt.Errorf("git location must not contain embedded credentials")
		}
	}
	return name, true, nil
}

type installSourceSnapshot struct {
	URL    string `json:"url"`
	Commit string `json:"commit"`
}

// Materialize a read-only source snapshot in a private temporary checkout.
// Never check out an arbitrary revision expression: the selector is a branch,
// tag, fully-qualified ref or exact commit hash.
func checkoutInstallSource(sourceURL, ref string, auth ...transport.AuthMethod) (root string, snapshot *installSourceSnapshot, cleanup func(), err error) {
	root, err = os.MkdirTemp("", "g2-install-source-")
	if err != nil {
		return "", nil, nil, err
	}
	// Capture the path in cleanup independently of named return values.
	dir := root
	cleanup = func() { _ = os.RemoveAll(dir) }
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	cloneOpts := &git.CloneOptions{URL: sourceURL, NoCheckout: true, Tags: git.AllTags}
	if len(auth) != 0 {
		cloneOpts.Auth = auth[0]
		cloneOpts.URL = installAuthenticatedURL(sourceURL, auth[0])
	}
	repo, err := git.PlainClone(root, false, cloneOpts)
	if err != nil {
		return "", nil, nil, fmt.Errorf("opening source repository: %w", err)
	}
	head, err := repo.Head()
	if err != nil {
		return "", nil, nil, err
	}
	hash := head.Hash()
	if ref != "" {
		hash, err = installSourceRef(repo, ref)
		if err != nil {
			return "", nil, nil, err
		}
	}
	w, err := repo.Worktree()
	if err != nil {
		return "", nil, nil, err
	}
	if err = w.Checkout(&git.CheckoutOptions{Hash: hash}); err != nil {
		return "", nil, nil, fmt.Errorf("materializing source commit: %w", err)
	}
	return root, &installSourceSnapshot{URL: sourceURL, Commit: hash.String()}, cleanup, nil
}

func installSourceRef(repo *git.Repository, ref string) (plumbing.Hash, error) {
	if plumbing.IsHash(ref) {
		hash := plumbing.NewHash(ref)
		if _, err := repo.CommitObject(hash); err != nil {
			return plumbing.ZeroHash, fmt.Errorf("source commit not found: %w", err)
		}
		return hash, nil
	}
	candidates := installSourceRefCandidates(ref)
	var found *plumbing.Hash
	for _, candidate := range candidates {
		if err := candidate.Validate(); err != nil {
			return plumbing.ZeroHash, fmt.Errorf("invalid source reference %q", ref)
		}
		if _, err := repo.Reference(candidate, true); err != nil {
			continue
		}
		if found != nil {
			return plumbing.ZeroHash, fmt.Errorf("ambiguous source reference %q; use refs/heads/ or refs/tags/", ref)
		}
		resolved, err := repo.ResolveRevision(plumbing.Revision(candidate))
		if err != nil {
			return plumbing.ZeroHash, err
		}
		found = resolved
	}
	if found == nil {
		return plumbing.ZeroHash, fmt.Errorf("source reference %q was not found", ref)
	}
	if _, err := repo.CommitObject(*found); err != nil {
		return plumbing.ZeroHash, err
	}
	return *found, nil
}

func installSourceRefCandidates(ref string) []plumbing.ReferenceName {
	var candidates []plumbing.ReferenceName
	switch {
	case strings.HasPrefix(ref, "refs/heads/"):
		candidates = []plumbing.ReferenceName{plumbing.NewRemoteReferenceName("origin", strings.TrimPrefix(ref, "refs/heads/"))}
	case strings.HasPrefix(ref, "refs/tags/"):
		candidates = []plumbing.ReferenceName{plumbing.ReferenceName(ref)}
	default:
		candidates = []plumbing.ReferenceName{plumbing.NewRemoteReferenceName("origin", ref), plumbing.NewTagReferenceName(ref)}
	}
	return candidates
}
