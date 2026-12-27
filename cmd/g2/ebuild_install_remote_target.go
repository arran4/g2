package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/arran4/g2"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

// Detect equivalent explicit Git endpoints before cloning. Local aliases are
// resolved through symlinks; URL schemes and users do not change repository
// identity on the same standard host. Distinct explicit ports remain distinct.
func sameInstallGitLocation(a, b string) bool {
	key := func(raw string) string {
		if filepath.IsAbs(raw) {
			if canonical, err := filepath.EvalSymlinks(raw); err == nil {
				raw = canonical
			}
			return filepath.Clean(raw)
		}
		if strings.HasPrefix(raw, "git@") && !strings.Contains(raw, "://") {
			raw = "ssh://" + strings.Replace(raw, ":", "/", 1)
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return raw
		}
		port := u.Port()
		if (u.Scheme == "https" && port == "443") || (u.Scheme == "ssh" && port == "22") {
			port = ""
		}
		return strings.ToLower(u.Hostname()) + ":" + port + "/" + strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	}
	return key(a) == key(b)
}

type installRemoteCheckout struct {
	root   string
	repo   *git.Repository
	native *nativeInstallGit
}

func cloneInstallTarget(url, branch string, auth transport.AuthMethod) (*installRemoteCheckout, error) {
	root, err := os.MkdirTemp("", "g2-install-target-")
	if err != nil {
		return nil, err
	}
	opts := &git.CloneOptions{URL: installAuthenticatedURL(url, auth), Auth: auth}
	if branch != "" {
		if !strings.HasPrefix(branch, "refs/heads/") {
			branch = "refs/heads/" + branch
		}
		opts.ReferenceName = plumbing.ReferenceName(branch)
		if err := opts.ReferenceName.Validate(); err != nil {
			_ = os.RemoveAll(root)
			return nil, err
		}
	}
	repo, err := git.PlainClone(root, false, opts)
	if err != nil {
		_ = os.RemoveAll(root)
		return nil, fmt.Errorf("opening destination repository: %w", err)
	}
	return &installRemoteCheckout{root: root, repo: repo}, nil
}

// Resolve configured URL rewrites without network access before a native
// hosted review clone. The review provider and transport must identify the
// same repository; refuse HTTPS redirects and embedded credentials.
func nativeInstallReviewRunner(root, raw string, run installNativeSourceRun) (installNativeSourceRun, error) {
	out, err := run(root, "ls-remote", "--get-url", "--", raw)
	if err != nil {
		return nil, err
	}
	effective := strings.TrimSpace(string(out))
	if !sameInstallGitLocation(raw, effective) {
		return nil, fmt.Errorf("native Git endpoint does not identify the hosted review repository")
	}
	if _, selected, err := installGitURL("git:" + effective); err != nil || !selected {
		return nil, fmt.Errorf("native hosted review requires a supported credential-free transport URL")
	}
	u, err := url.Parse(effective)
	if err != nil || u.Scheme != "https" {
		// Native SSH or explicit local fixture transport needs no HTTP
		// redirect override.
		return run, nil
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("native hosted review requires a credential-free HTTPS transport URL")
	}
	return func(dir string, args ...string) ([]byte, error) {
		// Also set the URL-specific key, which takes precedence over a
		// general http.followRedirects setting from caller configuration.
		options := []string{"-c", "http.followRedirects=false", "-c", "http." + effective + ".followRedirects=false"}
		return run(dir, append(options, args...)...)
	}, nil
}

func cloneNativeInstallTarget(url, branch string, review ...bool) (*installRemoteCheckout, error) {
	root, err := os.MkdirTemp("", "g2-install-target-")
	if err != nil {
		return nil, err
	}
	run := nativeInstallSourceRunner(os.Environ())
	if len(review) != 0 && review[0] {
		run, err = nativeInstallReviewRunner(root, url, run)
		if err != nil {
			_ = os.RemoveAll(root)
			return nil, err
		}
	}
	g := &nativeInstallGit{root: root, runner: run}
	args := []string{"clone", "--no-local", "--no-recurse-submodules"}
	if branch != "" {
		branch = strings.TrimPrefix(branch, "refs/heads/")
		if err := plumbing.NewBranchReferenceName(branch).Validate(); err != nil {
			_ = os.RemoveAll(root)
			return nil, err
		}
		args = append(args, "--branch="+branch)
	}
	args = append(args, "--", url, root)
	if _, err := g.run(args...); err != nil {
		_ = os.RemoveAll(root)
		return nil, err
	}
	return &installRemoteCheckout{root: root, native: g}, nil
}

func (c *installRemoteCheckout) close() { _ = os.RemoveAll(c.root) }

// Verify the newly cloned destination is an advancement of the previous base,
// and that no file in the package (including package-specific cache) changed.
// Check scope rather than only the previous planned filenames: the new commit
// might have introduced another version or new AUX file.
func (c *installRemoteCheckout) nonOverlappingAdvance(previous *installGitTransaction) (bool, error) {
	if c.native != nil {
		ref, sha, err := c.native.Head()
		if err != nil || ref != previous.targetRef || sha == previous.headSHA {
			return false, err
		}
		if _, err := c.native.run("merge-base", "--is-ancestor", previous.headSHA, sha); err != nil {
			return false, nil
		}
		out, err := c.native.run("diff", "--name-only", "-z", "--no-renames", previous.headSHA, sha, "--")
		if err != nil {
			return false, err
		}
		for name := range strings.SplitSeq(string(out), "\x00") {
			if previous.ownsPath(name) {
				return false, nil
			}
		}
		return true, nil
	}
	head, err := c.repo.Head()
	if err != nil {
		return false, err
	}
	if head.Name().String() != previous.targetRef || head.Hash().String() == previous.headSHA {
		return false, nil
	}
	old, err := c.repo.CommitObject(plumbing.NewHash(previous.headSHA))
	if err != nil {
		return false, err
	}
	newCommit, err := c.repo.CommitObject(head.Hash())
	if err != nil {
		return false, err
	}
	ancestor, err := old.IsAncestor(newCommit)
	if err != nil || !ancestor {
		return false, err
	}
	before, err := old.Tree()
	if err != nil {
		return false, err
	}
	after, err := newCommit.Tree()
	if err != nil {
		return false, err
	}
	diff, err := object.DiffTree(before, after)
	if err != nil {
		return false, err
	}
	for _, d := range diff {
		if previous.ownsPath(d.From.Name) || previous.ownsPath(d.To.Name) {
			return false, nil
		}
	}
	return true, nil
}

type installPushRejected struct {
	commit string
	err    error
}

func (e *installPushRejected) Error() string {
	return fmt.Sprintf("push rejected; local commit %s preserved: %v", e.commit, e.err)
}
func (e *installPushRejected) Unwrap() error { return e.err }

// An isolated destination has no user working tree to rewrite. Re-clone at
// most twice for a non-overlapping advancement; all changes are recalculated
// from the original immutable source bytes. An explicit expected base forbids
// retries. Every attempt uses exact base protection and can only fast-forward.
func installRemoteDestination(url string, opts g2.InstallEbuildOptions, gitOpts installGitOptions) (*g2.InstallEbuildResult, *installGitResult, error) {
	if gitOpts.mode == "pr" {
		gitOpts.reviewURL = url
	}
	var previous *installGitTransaction
	var previousPushError error
	var res *g2.InstallEbuildResult
	var gitResult *installGitResult
	beforeApply := opts.BeforeApply
	for range 3 {
		branch := gitOpts.base
		if previous != nil {
			branch = previous.targetRef
		}
		var c *installRemoteCheckout
		var err error
		if gitOpts.nativeRemote {
			c, err = cloneNativeInstallTarget(url, branch, gitOpts.mode == "pr")
		} else {
			c, err = cloneInstallTarget(url, branch, gitOpts.auth)
		}
		if err != nil {
			return res, gitResult, err
		}
		defer c.close()
		if c.native != nil {
			gitOpts.nativeRunner = c.native.runner
		}
		if previous != nil {
			ok, err := c.nonOverlappingAdvance(previous)
			if err != nil {
				return res, gitResult, fmt.Errorf("checking remote advancement: %w", err)
			}
			if !ok {
				return res, gitResult, fmt.Errorf("remote base did not advance without overlapping package changes; no retry: %w", previousPushError)
			}
		}
		tx, err := openInstallGitTransaction(c.root, gitOpts)
		if err != nil {
			return res, gitResult, err
		}
		if previous != nil && tx.targetRef != previous.targetRef {
			return res, gitResult, fmt.Errorf("remote default branch changed during installation")
		}
		opts.RepoDir = c.root
		opts.BeforeApply = func(category, pkg string, plan []g2.PlannedMutation) error {
			if err := tx.BeforeApply(category, pkg, plan); err != nil {
				return err
			}
			if beforeApply != nil {
				return beforeApply(category, pkg, plan)
			}
			return nil
		}
		res, err = g2.InstallEbuild(opts)
		if res != nil {
			if report := res.ApplyReport; report != nil {
				for i := range report.Completed {
					report.Completed[i].Path = url + "#" + tx.targetRef + ":" + report.Completed[i].RelPath
				}
				for i := range report.Pending {
					report.Pending[i].Path = url + "#" + tx.targetRef + ":" + report.Pending[i].RelPath
				}
				if report.Failed != nil {
					report.Failed.Path = url + "#" + tx.targetRef + ":" + report.Failed.RelPath
				}
				if report.Dirty {
					report.RecoveryAdvice = "Temporary checkout discarded; remote destination was not modified."
				}
			}
			for _, dest := range []*string{&res.TargetEbuildPath, &res.ExistingEbuildPath} {
				if *dest != "" {
					if rel, relErr := filepath.Rel(c.root, *dest); relErr == nil {
						*dest = url + "#" + tx.targetRef + ":" + filepath.ToSlash(rel)
					}
				}
			}
		}
		gitResult = &tx.result
		if err != nil {
			return res, gitResult, err
		}
		err = tx.finish(res)
		if err == nil {
			return res, gitResult, nil
		}
		var rejected *installPushRejected
		if !errors.As(err, &rejected) {
			return res, gitResult, err
		}
		// The local commit existed exclusively in the temporary checkout;
		// don't imply that it remains accessible after return.
		gitResult.State = "not-pushed"
		if gitOpts.expectedBase != "" {
			return res, gitResult, fmt.Errorf("guarded remote push rejected; explicit expected base forbids retry: %w", rejected.err)
		}
		previous, previousPushError = tx, rejected.err
	}
	return res, gitResult, fmt.Errorf("remote base changed repeatedly; bounded installation retry limit reached")
}
