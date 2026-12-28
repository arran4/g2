package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/arran4/g2"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

type installGitStatus struct{ staged, worktree bool }

type installGitBackend interface {
	Head() (ref, sha string, err error)
	Status() (map[string]installGitStatus, error)
	Stage(paths []string) error
	Commit(message string, paths []string) (sha string, err error)
	ChangedPaths(before, after string) ([]string, error)
	CommittedFile(sha, path string) ([]byte, error)
	TreeFiles(sha string) (map[string]fs.FileMode, error)
	RemoteBase(remote, branch string) (ref, sha string, err error)
	Push(remote, ref, before, after string) error
	PushReview(remote, baseRef, branch, before, after string) error
	VerifyReviewRefs(remote, baseRef, branch, baseSHA, reviewSHA string) error
}

type installGitOptions struct {
	mode, backend, remote, base, expectedBase, message string
	dryRun, nativeRemote                               bool
	prepared, allowRemoteAdvance                       bool
	auth                                               transport.AuthMethod
	review                                             installReviewProvider
	reviewBranch, reviewURL                            string
	nativeRunner                                       installNativeSourceRun
	preparedTokenEnv, preparedTokenUser                string
}

type installGitResult struct {
	Mode           string `json:"mode"`
	Commit         string `json:"commit,omitempty"`
	DestinationRef string `json:"destination_ref,omitempty"`
	State          string `json:"state"`
	ReviewBranch   string `json:"review_branch,omitempty"`
	ReviewURL      string `json:"review_url,omitempty"`
}

type installGitTransaction struct {
	opts                                   installGitOptions
	git                                    installGitBackend
	root                                   string
	headRef, headSHA, targetRef, remoteSHA string
	scope                                  string
	plan                                   []g2.PlannedMutation
	result                                 installGitResult
}

func openInstallGitTransaction(root string, opts installGitOptions) (*installGitTransaction, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(filepath.Join(root, ".git")); err != nil || !info.IsDir() && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("git installation destination must be an existing checkout root")
	}
	// Refuse to continue an ongoing merge, cherry-pick or rebase.
	// For linked worktrees the native backend handles gitdir indirection.
	var backend installGitBackend
	switch opts.backend {
	case "", "go-git":
		if info, err := os.Stat(filepath.Join(root, ".git")); err != nil || !info.IsDir() {
			return nil, fmt.Errorf("go-git backend requires a standard checkout directory; use explicit native Git for commit")
		}
		repo, err := git.PlainOpen(root)
		if err != nil {
			return nil, err
		}
		w, err := repo.Worktree()
		if err != nil {
			return nil, err
		}
		cfg, err := repo.ConfigScoped(config.GlobalScope)
		if err != nil {
			return nil, err
		}
		if commitSigningConfigured(cfg) {
			return nil, fmt.Errorf("commit signing configured; explicitly select --git-backend git")
		}
		if err := (&git.CommitOptions{}).Validate(repo); err != nil {
			return nil, fmt.Errorf("git commit identity unavailable: %w", err)
		}
		g := &goInstallGit{repo: repo, worktree: w, auth: opts.auth}
		if opts.prepared && opts.mode == "push" && (opts.preparedTokenEnv != "" || opts.preparedTokenUser != "") {
			remote, err := repo.Remote(opts.remote)
			if err != nil || len(remote.Config().URLs) != 1 || remote.Config().Mirror {
				return nil, fmt.Errorf("prepared token requires one configured non-mirror HTTPS remote")
			}
			token, err := readInstallToken(opts.preparedTokenEnv, os.LookupEnv)
			if err != nil {
				return nil, err
			}
			g.authURL = remote.Config().URLs[0]
			if _, selected, err := installGitURL("git:" + g.authURL); err != nil || !selected {
				return nil, fmt.Errorf("prepared token requires a credential-free HTTPS remote")
			}
			g.auth, err = installHTTPSAuth(g.authURL, opts.preparedTokenUser, token)
			if err != nil {
				return nil, err
			}
		}
		backend = g
		// Git metadata should be a regular directory for this backend.
		for _, state := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer"} {
			if _, err := os.Lstat(filepath.Join(root, ".git", state)); err == nil {
				return nil, fmt.Errorf("checkout has an in-progress Git operation (%s)", state)
			} else if !os.IsNotExist(err) {
				return nil, err
			}
		}
	case "git":
		if (opts.mode == "push" || opts.mode == "pr") && !opts.nativeRemote {
			return nil, fmt.Errorf("native publication requires an explicit git-cli: remote destination")
		}
		native := &nativeInstallGit{root: root}
		if opts.nativeRemote {
			native.runner = opts.nativeRunner
			if native.runner == nil {
				native.runner = nativeInstallSourceRunner(os.Environ())
			}
		}
		for _, state := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer"} {
			value, err := native.run("rev-parse", "--git-path", state)
			if err != nil {
				return nil, err
			}
			filename := strings.TrimSpace(string(value))
			if !filepath.IsAbs(filename) {
				filename = filepath.Join(root, filename)
			}
			if _, err := os.Lstat(filename); err == nil {
				return nil, fmt.Errorf("checkout has an in-progress Git operation (%s)", state)
			} else if !os.IsNotExist(err) {
				return nil, err
			}
		}
		if _, err := native.run("var", "GIT_AUTHOR_IDENT"); err != nil {
			return nil, err
		}
		if _, err := native.run("var", "GIT_COMMITTER_IDENT"); err != nil {
			return nil, err
		}
		backend = native
	default:
		return nil, fmt.Errorf("invalid Git backend %q (want go-git or git)", opts.backend)
	}
	tx := &installGitTransaction{opts: opts, git: backend, root: root, result: installGitResult{Mode: opts.mode, State: "pending"}}
	ref, sha, err := backend.Head()
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(ref, "refs/heads/") {
		return nil, fmt.Errorf("git installation requires an attached local branch")
	}
	if opts.expectedBase != "" && opts.expectedBase != sha {
		return nil, fmt.Errorf("destination HEAD does not equal expected base %s", opts.expectedBase)
	}
	tx.headRef, tx.headSHA = ref, sha
	if opts.mode == "pr" && opts.review == nil {
		return nil, fmt.Errorf("missing review provider")
	}
	if opts.mode == "push" || opts.mode == "pr" {
		ref, base, err := backend.RemoteBase(opts.remote, opts.base)
		if err != nil {
			return nil, err
		}
		if base != sha && !opts.allowRemoteAdvance {
			return nil, fmt.Errorf("local HEAD is not the current remote destination base; update the checkout before installation")
		}
		if opts.mode == "pr" && opts.nativeRemote {
			native, ok := backend.(*nativeInstallGit)
			// The provider operates on the requested repository, not an
			// unrelated repository chosen by native Git URL rewriting.
			if !ok || opts.reviewURL == "" || !sameInstallGitLocation(opts.reviewURL, native.remoteURL) {
				return nil, fmt.Errorf("native Git endpoint does not identify the hosted review repository")
			}
		}
		if opts.mode == "pr" && opts.reviewBranch != "" {
			if _, err := installReviewBranch(opts.reviewBranch, ref, "", ""); err != nil {
				return nil, err
			}
		}
		tx.targetRef = ref
		tx.remoteSHA = base
		if opts.prepared && tx.headRef != ref {
			return nil, fmt.Errorf("prepared checkout branch does not match target branch")
		}
		tx.result.DestinationRef = ref
	}
	// Check the index immediately, and again once package ownership is known.
	if err := tx.validateStatus(nil, false); err != nil {
		return nil, err
	}
	return tx, nil
}

func (t *installGitTransaction) checkHead() error {
	ref, sha, err := t.git.Head()
	if err != nil {
		return err
	}
	if ref != t.headRef || sha != t.headSHA {
		return fmt.Errorf("destination branch or HEAD changed during installation")
	}
	return nil
}

func commitSigningConfigured(cfg *config.Config) bool {
	section := cfg.Raw.Section("commit")
	if !section.HasOption("gpgsign") {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(section.Option("gpgsign"))) {
	case "false", "no", "off", "0":
		return false
	default:
		return true
	}
}

func (t *installGitTransaction) ownsPath(name string) bool {
	if strings.HasPrefix(name, t.scope+"/") {
		return true
	}
	for _, prefix := range []string{"metadata/md5-cache/", "metadata/cache/"} {
		if rel, ok := strings.CutPrefix(name, prefix); ok {
			vars := g2.ParseEbuildVariables(filepath.Base(rel) + ".ebuild")
			return vars != nil && filepath.ToSlash(filepath.Dir(rel))+"/"+vars["PN"] == t.scope
		}
	}
	return false
}

func (t *installGitTransaction) validateStatus(expected map[string]bool, afterStage bool) error {
	status, err := t.git.Status()
	if err != nil {
		return err
	}
	for name, s := range status {
		if s.staged && (!afterStage || !expected[name]) {
			return fmt.Errorf("git index contains an unrelated staged change at %s", name)
		}
		if s.worktree && t.scope != "" && (t.opts.prepared || t.ownsPath(name)) &&
			!expected[name] {
			return fmt.Errorf("destination package has an unrelated working-tree change at %s", name)
		}
	}
	if afterStage {
		for name := range expected {
			if !status[name].staged || status[name].worktree {
				return fmt.Errorf("expected exact staged change for %s", name)
			}
		}
	}
	return nil
}

func (t *installGitTransaction) BeforeApply(category, pkg string, plan []g2.PlannedMutation) error {
	t.scope = category + "/" + pkg
	if err := t.checkHead(); err != nil {
		return err
	}
	if err := t.validateStatus(nil, false); err != nil {
		return err
	}
	// Only paths from the actual installer, never an arbitrary prepared checkout.
	for _, m := range plan {
		if m.Op != g2.MutationWrite || m.RelPath == "" || !t.ownsPath(m.RelPath) {
			return fmt.Errorf("installation mutation is outside package scope: %s", m.RelPath)
		}
	}
	t.plan = plan
	return nil
}

func (t *installGitTransaction) finish(result *g2.InstallEbuildResult) error {
	if t.opts.dryRun {
		t.result.State = "dry-run"
		return nil
	}
	if len(t.plan) == 0 {
		t.result.State = "unchanged"
		return nil
	}
	if result == nil || result.ApplyReport == nil || len(result.ApplyReport.Completed) != len(t.plan) {
		return fmt.Errorf("installation did not complete; refusing Git operation")
	}
	msg := t.opts.message
	if msg == "" {
		msg = fmt.Sprintf("Install %s/%s-%s", result.Category, result.Package, result.TargetVersion)
	}
	sha, err := t.commitVerifiedPlan(msg)
	if err != nil {
		return err
	}
	if t.opts.mode == "pr" {
		branch, err := installReviewBranch(t.opts.reviewBranch, t.targetRef, t.scope, sha)
		if err != nil {
			return err
		}
		t.result.ReviewBranch = branch
		t.result.State = "review-branch-pending"
		// Do not create a branch already known to be based on stale state.
		_, currentBase, err := t.git.RemoteBase(t.opts.remote, t.targetRef)
		if err != nil || currentBase != t.headSHA {
			return fmt.Errorf("primary base changed before review branch creation; review not opened")
		}
		// Create (not update) the branch atomically at the verified base. If
		// a writer already owns that name, the provider must refuse it.
		if err := t.opts.review.CreateBranch(branch, t.headSHA); err != nil {
			return fmt.Errorf("creating review branch %s: %w", branch, err)
		}
		t.result.State = "review-branch-created"
		if err := t.git.PushReview(t.opts.remote, t.targetRef, branch, t.headSHA, sha); err != nil {
			return fmt.Errorf("review branch %s created, but push failed: %w", branch, err)
		}
		t.result.State = "review-branch-pushed"
		if err := t.git.VerifyReviewRefs(t.opts.remote, t.targetRef, branch, t.headSHA, sha); err != nil {
			return fmt.Errorf("review branch %s pushed, but unable to confirm the unchanged primary base and review commit; review not opened: %w", branch, err)
		}
		link, err := t.opts.review.OpenReview(branch, strings.TrimPrefix(t.targetRef, "refs/heads/"), msg)
		if err != nil {
			return fmt.Errorf("review branch %s pushed; review creation failed: %w", branch, err)
		}
		t.result.ReviewURL, t.result.State = link, "review-opened"
	}
	if t.opts.mode == "push" {
		if err := t.git.Push(t.opts.remote, t.targetRef, t.headSHA, sha); err != nil {
			return &installPushRejected{commit: sha, err: err}
		}
		t.result.State = "pushed"
	}
	return nil
}

// commitVerifiedPlan is shared by installation and prepared publication.
// It stages exactly the frozen delta, verifies direct parent, paths and bytes,
// and preserves the resulting local commit if later publication is rejected.
func (t *installGitTransaction) commitVerifiedPlan(message string) (string, error) {
	if err := t.checkHead(); err != nil {
		return "", err
	}
	expected := make(map[string]bool, len(t.plan))
	paths := make([]string, 0, len(t.plan))
	for _, m := range t.plan {
		if m.Op == g2.MutationDelete {
			if _, e := os.Lstat(filepath.Join(t.root, filepath.FromSlash(m.RelPath))); !os.IsNotExist(e) {
				return "", fmt.Errorf("planned deletion %s is no longer absent", m.RelPath)
			}
		} else {
			contents, e := os.ReadFile(filepath.Join(t.root, filepath.FromSlash(m.RelPath)))
			if e != nil {
				return "", e
			}
			if !bytes.Equal(contents, m.Content) {
				return "", fmt.Errorf("planned %s changed before staging", m.RelPath)
			}
			if t.opts.prepared {
				info, e := os.Lstat(filepath.Join(t.root, filepath.FromSlash(m.RelPath)))
				if e != nil || !info.Mode().IsRegular() || gitExecutable(info.Mode()) != gitExecutable(m.Mode) {
					return "", fmt.Errorf("planned file mode changed: %s", m.RelPath)
				}
			}
		}
		expected[m.RelPath] = true
		paths = append(paths, m.RelPath)
	}
	sort.Strings(paths)
	if e := t.validateStatus(expected, false); e != nil {
		return "", e
	}
	if e := t.git.Stage(paths); e != nil {
		return "", fmt.Errorf("staging package (inspect index before retrying): %w", e)
	}
	if e := t.checkHead(); e != nil {
		return "", e
	}
	if e := t.validateStatus(expected, true); e != nil {
		return "", e
	}
	sha, e := t.git.Commit(message, paths)
	if e != nil {
		return "", fmt.Errorf("committing package (inspect index before retrying): %w", e)
	}
	t.result.Commit, t.result.State = sha, "committed"
	changed, e := t.git.ChangedPaths(t.headSHA, sha)
	if e != nil {
		return "", e
	}
	sort.Strings(changed)
	if strings.Join(changed, "\x00") != strings.Join(paths, "\x00") {
		return "", fmt.Errorf("commit %s contains unexpected paths; refusing push", sha)
	}
	var modes map[string]fs.FileMode
	if t.opts.prepared {
		modes, e = t.git.TreeFiles(sha)
		if e != nil {
			return "", e
		}
	}
	for _, m := range t.plan {
		if m.Op == g2.MutationDelete {
			if _, exists := modes[m.RelPath]; exists {
				return "", fmt.Errorf("commit %s still contains deleted path %s", sha, m.RelPath)
			}
			continue
		}
		data, e := t.git.CommittedFile(sha, m.RelPath)
		if e != nil {
			return "", e
		}
		if !bytes.Equal(data, m.Content) {
			return "", fmt.Errorf("commit %s has unexpected contents at %s; refusing push", sha, m.RelPath)
		}
		if t.opts.prepared {
			mode, ok := modes[m.RelPath]
			if !ok || !mode.IsRegular() || gitExecutable(mode) != gitExecutable(m.Mode) {
				return "", fmt.Errorf("commit %s has unexpected mode at %s", sha, m.RelPath)
			}
		}
	}
	if t.opts.prepared {
		if e := t.validateStatus(map[string]bool{}, true); e != nil {
			return "", e
		}
	}
	return sha, nil
}
func gitExecutable(mode fs.FileMode) bool { return mode&0100 != 0 }

type goInstallGit struct {
	repo      *git.Repository
	worktree  *git.Worktree
	remote    *git.Remote
	remoteURL string
	authURL   string // exact configured HTTPS endpoint for selected prepared token
	auth      transport.AuthMethod
}

func (g *goInstallGit) Head() (string, string, error) {
	h, err := g.repo.Head()
	if err != nil {
		return "", "", err
	}
	return h.Name().String(), h.Hash().String(), nil
}
func (g *goInstallGit) Status() (map[string]installGitStatus, error) {
	status, err := g.worktree.StatusWithOptions(git.StatusOptions{Strategy: git.Preload})
	if err != nil {
		return nil, err
	}
	result := map[string]installGitStatus{}
	for path, s := range status {
		result[path] = installGitStatus{staged: s.Staging != git.Unmodified && s.Staging != git.Untracked, worktree: s.Worktree != git.Unmodified}
	}
	return result, nil
}
func (g *goInstallGit) Stage(paths []string) error {
	for _, p := range paths {
		if _, err := g.worktree.Add(p); err != nil {
			return err
		}
	}
	return nil
}
func (g *goInstallGit) Commit(message string, _ []string) (string, error) {
	cfg, err := g.repo.ConfigScoped(config.GlobalScope)
	if err != nil {
		return "", err
	}
	if commitSigningConfigured(cfg) {
		return "", fmt.Errorf("commit signing configured; explicitly select --git-backend git")
	}
	result, err := g.worktree.Commit(message, &git.CommitOptions{})
	return result.String(), err
}
func (g *goInstallGit) ChangedPaths(before, after string) ([]string, error) {
	a, err := g.repo.CommitObject(plumbing.NewHash(before))
	if err != nil {
		return nil, err
	}
	b, err := g.repo.CommitObject(plumbing.NewHash(after))
	if err != nil {
		return nil, err
	}
	if len(b.ParentHashes) != 1 || b.ParentHashes[0] != a.Hash {
		return nil, fmt.Errorf("unexpected install commit parent")
	}
	at, err := a.Tree()
	if err != nil {
		return nil, err
	}
	bt, err := b.Tree()
	if err != nil {
		return nil, err
	}
	diff, err := object.DiffTree(at, bt)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, c := range diff {
		if c.From.Name != "" && c.From.Name != c.To.Name {
			out = append(out, c.From.Name)
		}
		if c.To.Name != "" {
			out = append(out, c.To.Name)
		}
	}
	return out, nil
}
func (g *goInstallGit) remoteRefs(remote string) (*git.Remote, []*plumbing.Reference, error) {
	r, err := g.repo.Remote(remote)
	if err != nil {
		return nil, nil, err
	}
	if len(r.Config().URLs) != 1 || r.Config().Mirror {
		return nil, nil, fmt.Errorf("guarded push requires a single configured remote URL")
	}
	if g.remote != nil && (remote != g.remote.Config().Name || r.Config().URLs[0] != g.remoteURL) {
		return nil, nil, fmt.Errorf("remote configuration changed since installation preflight")
	}
	raw := r.Config().URLs[0]
	if g.authURL != "" {
		if raw != g.authURL {
			return nil, nil, fmt.Errorf("prepared token endpoint changed before publication")
		}
		// Use the existing credential-scoped no-redirect transport without
		// rewriting the user's configured remote.
		c := *r.Config()
		c.URLs = []string{installAuthenticatedURL(raw, g.auth)}
		r = git.NewRemote(g.repo.Storer, &c)
	}
	refs, err := r.List(&git.ListOptions{Timeout: 30, Auth: g.auth})
	if err == nil && g.authURL != "" {
		g.remoteURL = raw
	}
	return r, refs, err
}

func (g *goInstallGit) RemoteBase(remote, branch string) (string, string, error) {
	r, refs, err := g.remoteRefs(remote)
	if err != nil {
		return "", "", err
	}
	ref := branch
	if ref == "" {
		for _, r := range refs {
			if r.Name() == plumbing.HEAD && r.Type() == plumbing.SymbolicReference {
				ref = r.Target().String()
				break
			}
		}
	}
	if ref == "" {
		return "", "", fmt.Errorf("remote default branch unavailable; specify --to-base")
	}
	if !strings.HasPrefix(ref, "refs/heads/") {
		ref = "refs/heads/" + ref
	}
	if err := plumbing.ReferenceName(ref).Validate(); err != nil {
		return "", "", err
	}
	for _, candidate := range refs {
		if candidate.Name().String() == ref {
			g.remote = r
			if g.authURL == "" {
				g.remoteURL = r.Config().URLs[0]
			}
			return ref, candidate.Hash().String(), nil
		}
	}
	return "", "", fmt.Errorf("remote destination branch %s does not exist", ref)
}

func (g *goInstallGit) VerifyReviewRefs(remote, baseRef, branch, baseSHA, reviewSHA string) error {
	_, refs, err := g.remoteRefs(remote)
	if err != nil {
		return err
	}
	got := map[string]string{}
	for _, r := range refs {
		got[r.Name().String()] = r.Hash().String()
	}
	return verifyInstallReviewRefs(got, baseRef, branch, baseSHA, reviewSHA)
}

func verifyInstallReviewRefs(got map[string]string, baseRef, branch, baseSHA, reviewSHA string) error {
	if got[baseRef] != baseSHA || got["refs/heads/"+branch] != reviewSHA {
		return fmt.Errorf("primary base or review branch changed")
	}
	return nil
}
func (g *goInstallGit) Push(remote, ref, before, after string) error {
	current, err := g.repo.Remote(remote)
	if err != nil {
		return err
	}
	if g.remote == nil || len(current.Config().URLs) != 1 || current.Config().URLs[0] != g.remoteURL || current.Config().Mirror {
		return fmt.Errorf("remote configuration changed since installation preflight")
	}
	return g.remote.Push(&git.PushOptions{RemoteName: remote, Auth: g.auth, RefSpecs: []config.RefSpec{config.RefSpec(after + ":" + ref)}, RequireRemoteRefs: []config.RefSpec{config.RefSpec(before + ":" + ref)}})
}

func (g *goInstallGit) PushReview(remote, baseRef, branch, before, after string) error {
	current, err := g.repo.Remote(remote)
	if err != nil {
		return err
	}
	if g.remote == nil || len(current.Config().URLs) != 1 || current.Config().URLs[0] != g.remoteURL || current.Config().Mirror {
		return fmt.Errorf("remote configuration changed since installation preflight")
	}
	ref := "refs/heads/" + branch
	// Guard the primary branch as well as the newly created review branch;
	// neither can be silently advanced or rewritten by the operation.
	return g.remote.Push(&git.PushOptions{RemoteName: remote, Auth: g.auth,
		RefSpecs:          []config.RefSpec{config.RefSpec(after + ":" + ref)},
		RequireRemoteRefs: []config.RefSpec{config.RefSpec(before + ":" + baseRef), config.RefSpec(before + ":" + ref)}})
}

func (g *goInstallGit) CommittedFile(sha, path string) ([]byte, error) {
	commit, err := g.repo.CommitObject(plumbing.NewHash(sha))
	if err != nil {
		return nil, err
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil, err
	}
	file, err := tree.File(path)
	if err != nil {
		return nil, err
	}
	data, err := file.Contents()
	return []byte(data), err
}

func (g *goInstallGit) TreeFiles(sha string) (map[string]fs.FileMode, error) {
	c, e := g.repo.CommitObject(plumbing.NewHash(sha))
	if e != nil {
		return nil, e
	}
	tree, e := c.Tree()
	if e != nil {
		return nil, e
	}
	out := map[string]fs.FileMode{}
	iter := tree.Files()
	defer iter.Close()
	e = iter.ForEach(func(f *object.File) error {
		mode, e := f.Mode.ToOSFileMode()
		if e != nil {
			return e
		}
		out[f.Name] = mode
		return nil
	})
	return out, e
}

type nativeInstallGit struct {
	root              string
	runner            installNativeSourceRun
	remote, remoteURL string
}

func (g *nativeInstallGit) run(args ...string) ([]byte, error) {
	if g.runner != nil {
		return g.runner(g.root, args...)
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = g.root
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_LITERAL_PATHSPECS=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s failed: %w (%s)", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
func (g *nativeInstallGit) Head() (string, string, error) {
	ref, err := g.run("symbolic-ref", "HEAD")
	if err != nil {
		return "", "", err
	}
	sha, err := g.run("rev-parse", "HEAD")
	return strings.TrimSpace(string(ref)), strings.TrimSpace(string(sha)), err
}
func (g *nativeInstallGit) Status() (map[string]installGitStatus, error) {
	out, err := g.run("status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames")
	if err != nil {
		return nil, err
	}
	result := map[string]installGitStatus{}
	for entry := range strings.SplitSeq(string(out), "\x00") {
		if entry == "" {
			continue
		}
		if len(entry) < 4 {
			return nil, fmt.Errorf("invalid git status output")
		}
		result[entry[3:]] = installGitStatus{staged: entry[0] != ' ' && entry[0] != '?', worktree: entry[1] != ' '}
	}
	return result, nil
}
func (g *nativeInstallGit) Stage(paths []string) error {
	_, err := g.run(append([]string{"add", "--"}, paths...)...)
	return err
}
func (g *nativeInstallGit) Commit(message string, paths []string) (string, error) {
	// --only ensures the commit remains scoped even if another caller stages unrelated paths.
	_, err := g.run(append([]string{"commit", "--only", "-m", message, "--"}, paths...)...)
	if err != nil {
		return "", err
	}
	_, sha, err := g.Head()
	return sha, err
}
func (g *nativeInstallGit) ChangedPaths(before, after string) ([]string, error) {
	parent, err := g.run("rev-list", "--parents", "-n", "1", after)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(parent)) != after+" "+before {
		return nil, fmt.Errorf("unexpected install commit parent")
	}
	out, err := g.run("diff", "--name-only", "-z", "--no-renames", before, after, "--")
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), nil
}
func (g *nativeInstallGit) TreeFiles(sha string) (map[string]fs.FileMode, error) {
	out, e := g.run("ls-tree", "-r", "-z", sha)
	if e != nil {
		return nil, e
	}
	files := map[string]fs.FileMode{}
	for item := range strings.SplitSeq(string(out), "\x00") {
		if item == "" {
			continue
		}
		header, name, ok := strings.Cut(item, "\t")
		fields := strings.Fields(header)
		if !ok || len(fields) != 3 {
			return nil, fmt.Errorf("invalid git tree record")
		}
		raw, e := strconv.ParseUint(fields[0], 8, 32)
		if e != nil {
			return nil, e
		}
		mode, e := filemode.FileMode(raw).ToOSFileMode()
		if e != nil {
			return nil, e
		}
		files[name] = mode
	}
	return files, nil
}
func (g *nativeInstallGit) CommittedFile(sha, path string) ([]byte, error) {
	return g.run("show", sha+":"+path)
}

// A native remote must resolve to the same single fetch and push endpoint.
// Keep any rewritten URL confined to memory (it may include credential data).
func (g *nativeInstallGit) remoteIdentity(remote string) (string, error) {
	fetch, err := g.run("remote", "get-url", "--all", remote)
	if err != nil {
		return "", err
	}
	push, err := g.run("remote", "get-url", "--push", "--all", remote)
	if err != nil {
		return "", err
	}
	url := strings.TrimSpace(string(fetch))
	if url == "" || strings.ContainsAny(url, "\r\n") || url != strings.TrimSpace(string(push)) {
		return "", fmt.Errorf("native guarded push requires one identical fetch and push endpoint")
	}
	return url, nil
}
func (g *nativeInstallGit) remoteRefs(remote string) (string, string, map[string]string, error) {
	url, err := g.remoteIdentity(remote)
	if err != nil {
		return "", "", nil, err
	}
	if g.remote != "" && (remote != g.remote || url != g.remoteURL) {
		return "", "", nil, fmt.Errorf("remote configuration changed since installation preflight")
	}
	out, err := g.run("ls-remote", "--symref", remote, "HEAD", "refs/heads/*")
	if err != nil {
		return "", "", nil, err
	}
	var defaultRef string
	refs := map[string]string{}
	for line := range strings.SplitSeq(string(out), "\n") {
		value, name, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		if name == "HEAD" && strings.HasPrefix(value, "ref: ") {
			defaultRef = strings.TrimPrefix(value, "ref: ")
		}
		if strings.HasPrefix(name, "refs/heads/") && plumbing.IsHash(value) {
			refs[name] = value
		}
	}
	return url, defaultRef, refs, nil
}

func (g *nativeInstallGit) RemoteBase(remote, branch string) (string, string, error) {
	url, defaultRef, refs, err := g.remoteRefs(remote)
	if err != nil {
		return "", "", err
	}
	ref := branch
	if ref == "" {
		ref = defaultRef
	}
	if ref == "" {
		return "", "", fmt.Errorf("remote default branch unavailable; specify --to-base")
	}
	if !strings.HasPrefix(ref, "refs/heads/") {
		ref = "refs/heads/" + ref
	}
	if err := plumbing.ReferenceName(ref).Validate(); err != nil {
		return "", "", err
	}
	sha, ok := refs[ref]
	if !ok {
		return "", "", fmt.Errorf("remote destination branch %s does not exist", ref)
	}
	g.remote, g.remoteURL = remote, url
	return ref, sha, nil
}

func (g *nativeInstallGit) VerifyReviewRefs(remote, baseRef, branch, baseSHA, reviewSHA string) error {
	_, _, refs, err := g.remoteRefs(remote)
	if err != nil {
		return err
	}
	return verifyInstallReviewRefs(refs, baseRef, branch, baseSHA, reviewSHA)
}
func (g *nativeInstallGit) Push(remote, ref, before, after string) error {
	if !plumbing.IsHash(before) || !plumbing.IsHash(after) || before == after ||
		!strings.HasPrefix(ref, "refs/heads/") || plumbing.ReferenceName(ref).Validate() != nil {
		return fmt.Errorf("native guarded push requires exact distinct SHA values and a full branch ref")
	}
	if _, err := g.ChangedPaths(before, after); err != nil {
		return err
	}
	url, err := g.remoteIdentity(remote)
	if err != nil {
		return err
	}
	if remote != g.remote || url != g.remoteURL {
		return fmt.Errorf("remote configuration changed since installation preflight")
	}
	// The explicit lease is compare-and-swap against the receiver's old
	// SHA; direct-parent proof above precludes a history rewrite.
	out, err := g.run("-c", "remote."+remote+".mirror=false", "-c", "push.pushOption=", "push",
		"--porcelain", "--no-follow-tags", "--recurse-submodules=no",
		"--force-with-lease="+ref+":"+before, remote, after+":"+ref)
	if err != nil {
		return err
	}
	updates := 0
	for line := range strings.SplitSeq(string(out), "\n") {
		flag, rest, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		spec, _, ok := strings.Cut(rest, "\t")
		if !ok || flag != " " || spec != after+":"+ref {
			return fmt.Errorf("native Git did not report the exact fast-forward update")
		}
		updates++
	}
	if updates != 1 {
		return fmt.Errorf("native Git did not report one fast-forward update")
	}
	return nil
}

// Native Git cannot atomically assert an unrelated primary ref alongside the
// review-ref lease. Verify the primary directly before the push; the common
// transaction rechecks both refs before asking the provider to open a review.
func (g *nativeInstallGit) PushReview(remote, baseRef, branch, before, after string) error {
	ref := "refs/heads/" + branch
	if baseRef == ref {
		return fmt.Errorf("native review branch cannot be the primary branch")
	}
	if err := g.VerifyReviewRefs(remote, baseRef, branch, before, before); err != nil {
		return fmt.Errorf("unable to confirm primary and review refs before native review push: %w", err)
	}
	return g.Push(remote, ref, before, after)
}
