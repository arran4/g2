package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/arran4/g2"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
)

type preparedPublicationResult struct {
	installGitResult
	Paths       []string `json:"paths"`
	Base        string   `json:"base"`
	LocalCommit string   `json:"local_commit,omitempty"`
}

var publicationAtom = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]*/[A-Za-z0-9][A-Za-z0-9_.+-]*$`)

func (cfg *CmdPackageArgConfig) cmdPackagePublish(args []string) error {
	f := flag.NewFlagSet("publish", flag.ContinueOnError)
	root := f.String("repo", ".", "Existing prepared overlay checkout")
	atom := f.String("atom", "", "Exact category/package")
	backend := f.String("git-backend", "go-git", "Git transport (go-git or git)")
	tokenEnv := f.String("to-token-env", "", "Existing HTTPS token environment variable (go-git push only)")
	tokenUser := f.String("to-token-user", "", "HTTPS username (go-git push only)")
	mode := f.String("mode", "plan", "Operation: plan, commit, push")
	remote := f.String("remote", "origin", "Configured destination remote")
	branch := f.String("branch", "", "Destination branch; default current branch")
	expected := f.String("expected-base", "", "Exact local HEAD SHA; strict remote base unless retry requested")
	retry := f.Bool("retry-nonoverlap", false, "Explicitly permit at most two retries of a frozen delta on an unrelated fast-forward")
	message := f.String("message", "", "Commit message")
	format := f.String("format", "text", "Output text or json")
	if e := f.Parse(args); e != nil {
		if errors.Is(e, flag.ErrHelp) {
			return nil
		}
		return e
	}
	if f.NArg() != 0 || !publicationAtom.MatchString(*atom) || !plumbing.IsHash(*expected) || *expected == strings.Repeat("0", 40) || (*mode != "plan" && *mode != "commit" && *mode != "push") || (*format != "text" && *format != "json") || (*retry && *mode != "push") || *remote == "" || strings.HasPrefix(*remote, "-") {
		return fmt.Errorf("invalid prepared publication options; supply exact --atom and --expected-base")
	}
	if (*tokenEnv != "" || *tokenUser != "") && (*mode != "push" || *backend != "go-git") {
		return fmt.Errorf("token options require go-git push; native Git uses configured credentials")
	}
	opts := installGitOptions{preparedTokenEnv: *tokenEnv, preparedTokenUser: *tokenUser, mode: *mode, backend: *backend, remote: *remote, base: *branch, expectedBase: *expected, message: *message, prepared: true, allowRemoteAdvance: *retry, nativeRemote: *backend == "git"}
	res, e := publishPreparedPackage(*root, *atom, opts)
	if res != nil {
		if *format == "json" {
			if ee := json.NewEncoder(os.Stdout).Encode(res); ee != nil {
				return ee
			}
		} else {
			fmt.Printf("%s %s (%d paths)\n", res.State, *atom, len(res.Paths))
			for _, p := range res.Paths {
				fmt.Println(p)
			}
			if res.Commit != "" {
				fmt.Printf("commit: %s\n", res.Commit)
			}
		}
	}
	return e
}

// Only regular, literal files under the checkout are eligible; never follow
// parent symlinks or treat a directory, symlink, or submodule as package data.
func preparedFile(root, name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\\x00") {
		return nil, fmt.Errorf("unsafe package path %q", name)
	}
	target := root
	segments := strings.Split(name, "/")
	for i, segment := range segments {
		target = filepath.Join(target, segment)
		info, e := os.Lstat(target)
		if e != nil {
			return nil, e
		}
		if i == len(segments)-1 {
			if !info.Mode().IsRegular() {
				return nil, fmt.Errorf("prepared path is not a regular file: %s", name)
			}
			return info, nil
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("prepared path has a non-directory parent: %s", name)
		}
	}
	return nil, fmt.Errorf("invalid package path")
}

// Plan only the status delta from the known checked-out base. Cache ownership
// comes from actual recipe identities (including deleted old recipes), rather
// than a broad package-name prefix. A retained recipe's cache is never removed.
func planPreparedPackage(t *installGitTransaction, atom string) ([]g2.PlannedMutation, error) {
	category, pkg, _ := strings.Cut(atom, "/")
	base, e := t.git.TreeFiles(t.headSHA)
	if e != nil {
		return nil, e
	}
	status, e := t.git.Status()
	if e != nil {
		return nil, e
	}
	candidates := map[string]bool{}
	for name := range base {
		candidates[name] = true
	}
	for name, s := range status {
		if s.staged {
			return nil, fmt.Errorf("git index contains a staged change at %s", name)
		}
		if s.worktree {
			candidates[name] = true
		}
	}
	cache := map[string]bool{}
	for name := range candidates {
		if path.Dir(name) != atom || !strings.HasSuffix(name, ".ebuild") {
			continue
		}
		if _, e := g2.ValidatePackageIdentity(category, pkg, path.Base(name)); e != nil {
			return nil, e
		}
		_, e := preparedFile(t.root, name)
		retained := e == nil
		if e != nil && !os.IsNotExist(e) {
			return nil, e
		}
		if _, exists := base[name]; !exists && !retained {
			continue
		}
		for _, prefix := range []string{"metadata/md5-cache/", "metadata/cache/"} {
			cache[prefix+category+"/"+strings.TrimSuffix(path.Base(name), ".ebuild")] = retained
		}
	}
	out := []g2.PlannedMutation{}
	for name, s := range status {
		if !s.worktree {
			continue
		}
		retained, cacheOwned := cache[name]
		if !strings.HasPrefix(name, atom+"/") && !cacheOwned {
			return nil, fmt.Errorf("working tree change outside prepared package: %s", name)
		}
		info, e := preparedFile(t.root, name)
		oldMode, exists := base[name]
		if exists && !oldMode.IsRegular() {
			return nil, fmt.Errorf("base path is not regular: %s", name)
		}
		m := g2.PlannedMutation{RelPath: name, Path: filepath.Join(t.root, filepath.FromSlash(name))}
		switch {
		case os.IsNotExist(e):
			if !exists {
				return nil, fmt.Errorf("missing changed path %s", name)
			}
			if cacheOwned && retained {
				return nil, fmt.Errorf("refusing to delete cache for retained recipe: %s", name)
			}
			m.Op = g2.MutationDelete
		case e != nil:
			return nil, e
		default:
			if cacheOwned && !retained {
				return nil, fmt.Errorf("cache has no retained recipe: %s", name)
			}
			m.Op = g2.MutationWrite
			m.Mode = info.Mode().Perm()
			m.Content, e = os.ReadFile(m.Path)
			if e != nil {
				return nil, e
			}
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RelPath < out[j].RelPath })
	return out, nil
}

// Retry only in a newly cloned checkout. The caller's branch and index are
// never rebased, reset or force-updated. Original prepared work (or the first
// verified local commit) remains available even if publication fails.
func publishPreparedPackage(root, atom string, opts installGitOptions) (*preparedPublicationResult, error) {
	// A prepared publication must match its attached local branch; default to
	// that branch instead of the remote default.
	if opts.base == "" && opts.mode == "push" {
		local := opts
		local.mode = "plan"
		t, e := openInstallGitTransaction(root, local)
		if e != nil {
			return nil, e
		}
		opts.base = t.headRef
	}
	t, e := openInstallGitTransaction(root, opts)
	if e != nil {
		return nil, e
	}
	t.scope = atom
	plan, e := planPreparedPackage(t, atom)
	if e != nil {
		return nil, e
	}
	t.plan = plan
	r := &preparedPublicationResult{installGitResult: t.result, Base: t.headSHA, Paths: []string{}}
	for _, m := range plan {
		r.Paths = append(r.Paths, m.RelPath)
	}
	if len(plan) == 0 {
		if opts.mode == "push" && t.remoteSHA != t.headSHA {
			return r, fmt.Errorf("remote base changed and no prepared delta to replay")
		}
		r.State = "unchanged"
		return r, nil
	}
	if opts.mode == "plan" {
		r.State = "planned"
		return r, nil
	}
	msg := opts.message
	if msg == "" {
		msg = "Publish " + atom
	}
	if opts.mode == "commit" || t.remoteSHA == t.headSHA {
		sha, e := t.commitVerifiedPlan(msg)
		r.installGitResult = t.result
		r.LocalCommit = t.result.Commit
		if e != nil {
			return r, e
		}
		if opts.mode == "commit" {
			return r, nil
		}
		if e = t.git.Push(opts.remote, t.targetRef, t.headSHA, sha); e == nil {
			r.State = "pushed"
			return r, nil
		}
		if !opts.allowRemoteAdvance {
			return r, &installPushRejected{commit: sha, err: e}
		}
	}
	if !opts.allowRemoteAdvance {
		return r, fmt.Errorf("remote base changed; strict publication refused")
	}
	// Preserve original local commit and source snapshot across retries.
	previous := t
	for range 2 {
		var c *installRemoteCheckout
		var e error
		// Use the exact configured endpoint observed at local transaction preflight.
		switch b := t.git.(type) {
		case *nativeInstallGit:
			c, e = cloneNativeInstallTarget(b.remoteURL, t.targetRef)
		case *goInstallGit:
			c, e = cloneInstallTarget(b.remoteURL, t.targetRef, b.auth)
		}
		if e != nil {
			return r, e
		}
		defer c.close()
		ok, e := c.nonOverlappingAdvance(previous)
		if e != nil {
			return r, e
		}
		if !ok {
			return r, fmt.Errorf("remote did not advance without overlapping package changes; refusing replay")
		}
		ref, base, e := func() (string, string, error) {
			if c.native != nil {
				return c.native.Head()
			}
			b := &goInstallGit{repo: c.repo}
			return b.Head()
		}()
		if e != nil || ref != t.targetRef {
			return r, fmt.Errorf("unexpected retry checkout branch")
		}
		// A disposable clone inherits author identity from the source local config;
		// no arbitrary repo config, hooks or credential data is copied.
		if c.native != nil {
			original := t.git.(*nativeInstallGit)
			for _, key := range []string{"user.name", "user.email"} {
				if value, e := original.run("config", "--get", key); e == nil {
					if _, e = c.native.run("config", key, strings.TrimSpace(string(value))); e != nil {
						return r, e
					}
				}
			}
		} else {
			original := t.git.(*goInstallGit)
			source, e := original.repo.ConfigScoped(config.GlobalScope)
			if e != nil {
				return r, e
			}
			target, e := c.repo.Config()
			if e != nil {
				return r, e
			}
			target.User = source.User
			if e = c.repo.SetConfig(target); e != nil {
				return r, e
			}
		}
		o := opts
		if b, ok := t.git.(*goInstallGit); ok {
			// The temporary clone already has the no-redirect transport;
			// retain the already-scoped auth, not a second token lookup.
			o.auth = b.auth
			o.preparedTokenEnv = ""
			o.preparedTokenUser = ""
		}
		o.remote = "origin"
		o.expectedBase = base
		o.allowRemoteAdvance = false
		if c.native != nil {
			o.nativeRunner = c.native.runner
		}
		next, e := openInstallGitTransaction(c.root, o)
		if e != nil {
			return r, e
		}
		next.scope = atom
		next.plan = append([]g2.PlannedMutation(nil), plan...)
		for i := range next.plan {
			next.plan[i].Path = filepath.Join(c.root, filepath.FromSlash(next.plan[i].RelPath))
		}
		if _, e = g2.ApplyStagedMutations(next.plan, g2.ApplyOptions{AllowedRoots: []string{c.root}}); e != nil {
			return r, e
		}
		sha, e := next.commitVerifiedPlan(msg)
		if e != nil {
			return r, e
		}
		if e = next.git.Push(o.remote, next.targetRef, next.headSHA, sha); e == nil {
			r.installGitResult = next.result
			r.State = "pushed-replay"
			r.Base = base
			return r, nil
		}
		previous = next
	}
	return r, errors.New("bounded prepared publication retry limit reached; original checkout preserved")
}
