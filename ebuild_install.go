package g2

import (
	"bytes"
	"crypto/md5"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing/fstest"
	"time"
)

// InstallCacheMode controls package-scoped metadata cache updates during ebuild install.
type InstallCacheMode string

const (
	InstallCacheCI     InstallCacheMode = "ci"
	InstallCacheStrict InstallCacheMode = "strict"
	InstallCacheNone   InstallCacheMode = "none"
)

// ParseInstallCacheMode validates a --cache-mode value.
func ParseInstallCacheMode(s string) (InstallCacheMode, error) {
	switch InstallCacheMode(strings.TrimSpace(s)) {
	case "", InstallCacheCI:
		return InstallCacheCI, nil
	case InstallCacheStrict:
		return InstallCacheStrict, nil
	case InstallCacheNone:
		return InstallCacheNone, nil
	default:
		return "", fmt.Errorf("invalid cache-mode %q (want ci, strict, or none)", s)
	}
}

// InstallLintFinding represents a static validation finding produced during install preflight.
type InstallLintFinding struct {
	RuleID   string `json:"rule_id"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	File     string `json:"file,omitempty"`
}

// ManifestDistOwnership records known DIST filenames and unresolved source
// references from retained package versions during staged candidate validation.
type ManifestDistOwnership struct {
	Files     map[string]bool
	Uncertain bool
}

// InstallLintFunc validates a staged candidate package without mutating destination files.
type InstallLintFunc func(repoDir, category, pkgName, pvr string, ebuild *Ebuild, manifest *Manifest, metadata *PkgMetadata, retained ManifestDistOwnership) ([]InstallLintFinding, error)

// InstallEbuildOptions configures transactional, package-scoped ebuild installation.
type InstallEbuildOptions struct {
	RepoDir             string
	BaseFS              fs.FS
	Category            string
	PackageName         string
	Atom                string
	CandidateFilename   string
	CandidateSourcePath string
	CandidateContent    []byte
	// AuxFiles maps paths relative to the package files/ directory to file contents.
	AuxFiles                map[string][]byte
	SuppliedManifestPath    string
	SuppliedManifestContent []byte
	SuppliedMetadataPath    string
	SuppliedMetadataContent []byte
	VerifyContent           VerifyContentMode
	OverwritePolicy         OverwritePolicy
	CacheMode               InstallCacheMode
	ResolveEclasses         bool
	ExplicitRepos           map[string]string
	ReposConfPath           string
	NoRepoDiscovery         bool
	UsePortage              bool
	// RequirePortageMetadata opts into Portage metadata for every installed
	// revision in cache-managed repositories; UsePortage must also be set.
	RequirePortageMetadata bool
	PortageContext         PortageContext
	ManifestFetcher        ManifestFetcher
	Hashes                 []string
	DryRun                 bool
	LintFunc               InstallLintFunc
	ApplyOptions           ApplyOptions
	// BeforeApply can validate a complete mutation plan before any destination writes.
	BeforeApply func(category, pkg string, plan []PlannedMutation) error
}

// InstallEbuildResult captures the complete preflight, reconciliation, cache, and apply outcome.
type InstallEbuildResult struct {
	Status             string                   `json:"status"`
	Action             RevisionAction           `json:"action"`
	Category           string                   `json:"category"`
	Package            string                   `json:"package"`
	TargetVersion      string                   `json:"target_version"`
	TargetEbuildPath   string                   `json:"target_ebuild_path"`
	ExistingEbuildPath string                   `json:"existing_ebuild_path,omitempty"`
	ValidationStatus   string                   `json:"validation_status"`
	ManifestStatus     string                   `json:"manifest_status"`
	MetadataStatus     string                   `json:"metadata_status"`
	CacheStatus        string                   `json:"cache_status"`
	DeferredReasons    []string                 `json:"deferred_reasons,omitempty"`
	Findings           []InstallLintFinding     `json:"findings,omitempty"`
	ManifestResult     *ManifestReconcileResult `json:"manifest_result,omitempty"`
	ApplyReport        *ApplyReport             `json:"apply_report,omitempty"`
	Error              string                   `json:"error,omitempty"`
}

// overlayCacheFS combines a read-only base fs.FS with in-memory staged overrides so
// Manifest and cache calculation never touch the destination repository during preflight.
type overlayCacheFS struct {
	base      fs.FS
	overrides map[string][]byte
	written   map[string][]byte
}

func newOverlayCacheFS(base fs.FS) *overlayCacheFS {
	return &overlayCacheFS{
		base:      base,
		overrides: make(map[string][]byte),
		written:   make(map[string][]byte),
	}
}

func cleanOverlayPath(name string) string {
	p := filepath.ToSlash(path.Clean(strings.TrimPrefix(name, "/")))
	if p == "" {
		return "."
	}
	return p
}

func (o *overlayCacheFS) setOverride(relPath string, data []byte) {
	o.overrides[cleanOverlayPath(relPath)] = append([]byte(nil), data...)
}

func (o *overlayCacheFS) Open(name string) (fs.File, error) {
	cp := cleanOverlayPath(name)
	if data, ok := o.overrides[cp]; ok {
		return fstest.MapFS{cp: &fstest.MapFile{Data: data, Mode: 0644}}.Open(cp)
	}
	if data, ok := o.written[cp]; ok {
		return fstest.MapFS{cp: &fstest.MapFile{Data: data, Mode: 0644}}.Open(cp)
	}
	if o.base == nil {
		return nil, fs.ErrNotExist
	}
	return o.base.Open(cp)
}

func (o *overlayCacheFS) ReadDir(name string) ([]fs.DirEntry, error) {
	cp := cleanOverlayPath(name)
	byName := make(map[string]fs.DirEntry)
	if o.base != nil {
		if entries, err := fs.ReadDir(o.base, cp); err == nil {
			for _, e := range entries {
				byName[e.Name()] = e
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	prefix := ""
	if cp != "." {
		prefix = cp + "/"
	}
	collectMap := func(m map[string][]byte) {
		for k, v := range m {
			if !strings.HasPrefix(k, prefix) {
				continue
			}
			rest := strings.TrimPrefix(k, prefix)
			if rest == "" {
				continue
			}
			seg, _, hasSlash := strings.Cut(rest, "/")
			if hasSlash {
				byName[seg] = &overlayDirEntry{name: seg, isDir: true}
			} else {
				byName[seg] = &overlayDirEntry{name: seg, size: int64(len(v))}
			}
		}
	}
	collectMap(o.overrides)
	collectMap(o.written)

	if len(byName) == 0 && cp != "." {
		// Check whether directory exists in base.
		if o.base != nil {
			if _, err := fs.Stat(o.base, cp); err != nil {
				return nil, err
			}
		} else {
			return nil, fs.ErrNotExist
		}
	}
	names := make([]string, 0, len(byName))
	for k := range byName {
		names = append(names, k)
	}
	sort.Strings(names)
	res := make([]fs.DirEntry, 0, len(names))
	for _, n := range names {
		res = append(res, byName[n])
	}
	return res, nil
}

func (o *overlayCacheFS) Stat(name string) (fs.FileInfo, error) {
	cp := cleanOverlayPath(name)
	if data, ok := o.overrides[cp]; ok {
		return fstest.MapFS{cp: &fstest.MapFile{Data: data, Mode: 0644}}.Stat(cp)
	}
	if data, ok := o.written[cp]; ok {
		return fstest.MapFS{cp: &fstest.MapFile{Data: data, Mode: 0644}}.Stat(cp)
	}
	if o.base == nil {
		return nil, fs.ErrNotExist
	}
	return fs.Stat(o.base, cp)
}

func (o *overlayCacheFS) MkdirAll(string, os.FileMode) error { return nil }

type overlayWriteCloser struct {
	buf    bytes.Buffer
	target string
	fs     *overlayCacheFS
}

func (w *overlayWriteCloser) Write(p []byte) (int, error) { return w.buf.Write(p) }
func (w *overlayWriteCloser) Close() error {
	w.fs.written[cleanOverlayPath(w.target)] = append([]byte(nil), w.buf.Bytes()...)
	return nil
}

func (o *overlayCacheFS) Create(name string) (io.WriteCloser, error) {
	return &overlayWriteCloser{target: name, fs: o}, nil
}

func (o *overlayCacheFS) Remove(name string) error {
	cp := cleanOverlayPath(name)
	delete(o.overrides, cp)
	delete(o.written, cp)
	return nil
}

func (o *overlayCacheFS) RemoveAll(name string) error { return o.Remove(name) }
func (o *overlayCacheFS) Walk(root string, fn fs.WalkDirFunc) error {
	return fs.WalkDir(o, cleanOverlayPath(root), fn)
}

type overlayDirEntry struct {
	name  string
	isDir bool
	size  int64
}

func (d *overlayDirEntry) Name() string { return d.name }
func (d *overlayDirEntry) IsDir() bool  { return d.isDir }
func (d *overlayDirEntry) Type() fs.FileMode {
	if d.isDir {
		return fs.ModeDir
	}
	return 0
}

type overlayFileInfo struct {
	name  string
	isDir bool
	size  int64
}

func (fi *overlayFileInfo) Name() string { return fi.name }
func (fi *overlayFileInfo) Size() int64  { return fi.size }
func (fi *overlayFileInfo) Mode() fs.FileMode {
	if fi.isDir {
		return fs.ModeDir | 0755
	}
	return 0644
}
func (fi *overlayFileInfo) ModTime() time.Time { return time.Time{} }
func (fi *overlayFileInfo) IsDir() bool        { return fi.isDir }
func (fi *overlayFileInfo) Sys() any           { return nil }

func (d *overlayDirEntry) Info() (fs.FileInfo, error) {
	return &overlayFileInfo{name: d.name, isDir: d.isDir, size: d.size}, nil
}

func parseCandidateInMem(filename string, content []byte) (*Ebuild, error) {
	mem := fstest.MapFS{
		filename: &fstest.MapFile{Data: content, Mode: 0644},
	}
	return ParseEbuild(mem, filename, ParseFull)
}

func isFindingError(sev string) bool {
	return strings.EqualFold(strings.TrimSpace(sev), "error")
}

func inferCategoryFromSourcePath(srcPath string) string {
	if srcPath == "" || srcPath == "-" {
		return ""
	}
	abs, err := filepath.Abs(srcPath)
	if err != nil {
		return ""
	}
	pkgDir := filepath.Dir(abs)
	catDir := filepath.Dir(pkgDir)
	cat := filepath.Base(catDir)
	if !isSafeNameSegment(cat) || cat == "tmp" || cat == "var" || cat == "home" || cat == "workspace" {
		return ""
	}
	// Only infer when parent looks like <category>/<pkg>/<pkg>-<ver>.ebuild.
	if !strings.Contains(cat, "-") && cat != "virtual" && cat != "acct" {
		return ""
	}
	return cat
}

func findAnyUncertainOtherEbuild(pkgFS fs.FS, pkgDir, skipFilename string) ([]string, map[string]bool) {
	retainedDist := make(map[string]bool)
	var uncertain []string
	entries, err := fs.ReadDir(pkgFS, pkgDir)
	if err != nil {
		return nil, retainedDist
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".ebuild") || entry.Name() == skipFilename {
			continue
		}
		ebPath := path.Join(pkgDir, entry.Name())
		e, err := ParseEbuild(pkgFS, ebPath, ParseFull)
		if err != nil {
			uncertain = append(uncertain, entry.Name())
			continue
		}
		if !e.IsSrcUriAuthoritative() {
			uncertain = append(uncertain, entry.Name())
		}
		for _, u := range e.SrcUri {
			retainedDist[u.Filename] = true
		}
	}
	return uncertain, retainedDist
}

func copyDirContents(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0644)
	})
}

// stagedPortageContext evaluates a staged candidate ebuild via portageq without
// writing into the destination repository.
type stagedPortageContext struct {
	repoDir       string
	repoName      string
	category      string
	pkgName       string
	ebuildName    string
	ebuildBytes   []byte
	manifestBytes []byte
	auxFiles      map[string][]byte
	mainRepo      string
	policy        *CachePolicy
}

func (s *stagedPortageContext) QueryMetadata(repo, category, pkg, pvr string, keys []string) (map[string]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	tmpRoot, err := os.MkdirTemp("", "g2-portage-stage-*")
	if err != nil {
		return nil, fmt.Errorf("creating portage staging dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpRoot) }()
	// Portage drops privileges to the portage user during depend phase; directories
	// must be traversable and files readable by non-root portage.
	if err := os.Chmod(tmpRoot, 0755); err != nil {
		return nil, fmt.Errorf("chmod portage staging dir: %w", err)
	}

	stageRepo := filepath.Join(tmpRoot, "repo")
	pkgStage := filepath.Join(stageRepo, s.category, s.pkgName)
	if err := os.MkdirAll(pkgStage, 0755); err != nil {
		return nil, fmt.Errorf("creating staged package dir: %w", err)
	}
	for _, sub := range []string{"metadata", "profiles", "eclass"} {
		srcSub := filepath.Join(s.repoDir, sub)
		if info, statErr := os.Stat(srcSub); statErr == nil && info.IsDir() {
			if copyErr := copyDirContents(srcSub, filepath.Join(stageRepo, sub)); copyErr != nil {
				return nil, fmt.Errorf("staging %s: %w", sub, copyErr)
			}
		}
	}
	// A staged verification must query the staged ebuild, never a committed
	// overlay cache. Otherwise a stale entry can report its own stale values.
	if s.policy.RequirePortageMetadata {
		for _, cacheDir := range []string{"md5-cache", "md5-dict", "cache", "pms"} {
			if err := os.RemoveAll(filepath.Join(stageRepo, "metadata", cacheDir)); err != nil {
				return nil, fmt.Errorf("excluding committed cache from staged Portage query: %w", err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(pkgStage, s.ebuildName), s.ebuildBytes, 0644); err != nil {
		return nil, fmt.Errorf("writing staged ebuild for portage: %w", err)
	}
	if len(s.manifestBytes) > 0 {
		if err := os.WriteFile(filepath.Join(pkgStage, "Manifest"), s.manifestBytes, 0644); err != nil {
			return nil, fmt.Errorf("writing staged Manifest for portage: %w", err)
		}
	}

	for rel, data := range s.auxFiles {
		filename := filepath.Join(pkgStage, "files", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filename, data, 0644); err != nil {
			return nil, err
		}
	}

	var reposConf strings.Builder
	if s.mainRepo != "" {
		fmt.Fprintf(&reposConf, "[DEFAULT]\nmain-repo = %s\n\n", s.mainRepo)
	}
	fmt.Fprintf(&reposConf, "[%s]\nlocation = %s\n", s.repoName, stageRepo)
	for mName, mLoc := range s.policy.ExplicitRepos {
		if mName == s.repoName {
			continue
		}
		fmt.Fprintf(&reposConf, "[%s]\nlocation = %s\n", mName, mLoc)
	}
	if s.policy.ReposConfPath != "" {
		if existingRepos, err := ListConfiguredRepos(s.policy.ReposConfPath); err == nil {
			for _, r := range existingRepos {
				rName := r.RepoName
				if rName == "" {
					rName = r.Name
				}
				if rName == "" || rName == s.repoName || s.policy.ExplicitRepos[rName] != "" {
					continue
				}
				fmt.Fprintf(&reposConf, "[%s]\nlocation = %s\n", rName, r.Location)
			}
		}
	}
	runner := &envCmdRunner{
		inner: &OSExecRunner{},
		env:   []string{"PORTAGE_REPOSITORIES=" + reposConf.String()},
	}
	ctx := &OSExecPortageContext{Runner: runner}
	return ctx.QueryMetadata(repo, category, pkg, pvr, keys)
}

type envCmdRunner struct {
	inner *OSExecRunner
	env   []string
}

func (r *envCmdRunner) Run(name string, args ...string) ([]byte, []byte, error) {
	// Use OSExecPortageContext's availability detection and pass PORTAGE_REPOSITORIES via process env.
	for _, kv := range r.env {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			prev, hadPrev := os.LookupEnv(k)
			_ = os.Setenv(k, v)
			defer func(key, old string, had bool) {
				if had {
					_ = os.Setenv(key, old)
				} else {
					_ = os.Unsetenv(key)
				}
			}(k, prev, hadPrev)
		}
	}
	return r.inner.Run(name, args...)
}

func isEclassPortageError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "canonical cache metadata requires Portage evaluation")
}

func computePortageFallbackCache(
	cfs CacheFS,
	ident CacheIdentity,
	ebuild *Ebuild,
	policy *CachePolicy,
	eclassResolver *EclassResolver,
) (string, CacheResultStatus, error) {
	if policy == nil || policy.PortageContext == nil || ident.RepoName == "" {
		if policy != nil && policy.Mode == CacheModeStrict {
			if ident.RepoName == "" {
				return "", CacheError, fmt.Errorf("ebuild %s requires Portage evaluation but repository name is not defined in layout.conf or profiles/repo_name", ident.EbuildPath)
			}
			return "", CacheError, fmt.Errorf("ebuild %s requires Portage evaluation but Portage context is unavailable in strict mode", ident.EbuildPath)
		}
		return "", CacheSkipped, nil
	}

	queryKeys := []string{
		"BDEPEND", "DEPEND", "DESCRIPTION", "EAPI", "HOMEPAGE",
		"IDEPEND", "INHERITED", "IUSE", "KEYWORDS", "LICENSE", "PDEPEND",
		"PROPERTIES", "RDEPEND", "REQUIRED_USE",
		"RESTRICT", "SLOT", "SRC_URI", "DEFINED_PHASES",
	}
	resolvedVars, err := policy.PortageContext.QueryMetadata(ident.RepoName, ident.Category, ident.Package, ident.PVR, queryKeys)
	if err != nil {
		if errors.Is(err, ErrPortageUnavailable) {
			if policy.Mode == CacheModeCI {
				return "", CacheSkipped, nil
			}
			return "", CacheError, fmt.Errorf("ebuild %s requires Portage evaluation but Portage capability unavailable in strict mode: %w", ident.EbuildPath, err)
		}
		return "", CacheError, fmt.Errorf("evaluating ebuild %s with portage: %w", ident.EbuildPath, err)
	}
	for _, key := range queryKeys {
		if _, ok := resolvedVars[key]; !ok {
			return "", CacheError, fmt.Errorf("ebuild %s authoritative evaluation missing requested key %s", ident.EbuildPath, key)
		}
	}

	var eclassParts []string
	if inherited := resolvedVars["INHERITED"]; inherited != "" {
		closureResult, err := eclassClosureAuthoritative(eclassResolver, strings.Fields(inherited))
		if err != nil {
			if policy.Mode == CacheModeCI && len(eclassResolver.MissingMasters()) > 0 && strings.Contains(err.Error(), "unavailable masters") {
				return "", CacheSkipped, nil
			}
			return "", CacheError, fmt.Errorf("resolving required eclass metadata for %s: %w", ident.EbuildPath, err)
		}
		resolvedVars["INHERITED"] = strings.Join(closureResult.Inherited, " ")
		eclassParts = closureResult.Eclasses
	}

	var keys []string
	for k := range resolvedVars {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var expectedContent strings.Builder
	for _, k := range keys {
		v := resolvedVars[k]
		if v == "" || !isCacheVariable(k) {
			continue
		}
		if isListVariable(k) {
			v = strings.Join(strings.Fields(v), " ")
		} else if strings.Contains(v, "\n") {
			return "", CacheError, fmt.Errorf("ebuild %s contains unsupported multiline scalar value for %s", ident.EbuildPath, k)
		}
		fmt.Fprintf(&expectedContent, "%s=%s\n", k, v)
	}

	ebuildContent, err := fs.ReadFile(cfs, filepath.ToSlash(ident.EbuildPath))
	if err != nil {
		return "", CacheError, fmt.Errorf("failed to read ebuild file %s: %w", ident.EbuildPath, err)
	}
	fmt.Fprintf(&expectedContent, "_md5_=%x\n", md5.Sum(ebuildContent))
	if len(eclassParts) > 0 {
		fmt.Fprintf(&expectedContent, "_eclasses_=%s\n", strings.Join(eclassParts, "\t"))
	}
	return expectedContent.String(), CacheDrift, nil
}

// InstallEbuild performs preflight validation, safe revision selection, package-scoped
// Manifest reconciliation, optional metadata/cache updates, and bounded staged apply.
func InstallEbuild(opts InstallEbuildOptions) (*InstallEbuildResult, error) {
	result := &InstallEbuildResult{
		Status:           "error",
		ValidationStatus: "failed",
		ManifestStatus:   "error",
		MetadataStatus:   "preserved",
		CacheStatus:      "skipped",
	}
	fail := func(err error) (*InstallEbuildResult, error) {
		result.Status = "error"
		result.Error = err.Error()
		return result, err
	}

	repoDir := opts.RepoDir
	if repoDir == "" {
		repoDir = "."
	}
	verifyMode := opts.VerifyContent
	if verifyMode == "" {
		verifyMode = VerifyContentNone
	}
	if _, err := ParseVerifyContentMode(string(verifyMode)); err != nil {
		return fail(err)
	}
	cacheMode := opts.CacheMode
	if cacheMode == "" {
		cacheMode = InstallCacheCI
	}
	if opts.RequirePortageMetadata && (!opts.UsePortage || cacheMode == InstallCacheNone) {
		return fail(fmt.Errorf("requiring Portage metadata needs UsePortage and an enabled cache mode"))
	}
	if _, err := ParseInstallCacheMode(string(cacheMode)); err != nil {
		return fail(err)
	}
	overwritePolicy := opts.OverwritePolicy
	if overwritePolicy == "" {
		overwritePolicy = OverwriteNever
	}

	candFilename := filepath.Base(opts.CandidateFilename)
	if opts.CandidateFilename == "" || candFilename != opts.CandidateFilename || !strings.HasSuffix(candFilename, ".ebuild") {
		return fail(fmt.Errorf("candidate ebuild filename %q must end in .ebuild without directory traversal", opts.CandidateFilename))
	}

	// Validate candidate syntax and parse natively in memory before touching destination.
	candSyntax := ValidateEbuildSyntax(opts.CandidateContent, candFilename)
	if !candSyntax.Valid {
		return fail(fmt.Errorf("candidate ebuild %s has invalid Bash syntax: %w", candFilename, candSyntax.Err))
	}
	parsedCandidate, err := parseCandidateInMem(candFilename, opts.CandidateContent)
	if err != nil {
		return fail(fmt.Errorf("parsing candidate ebuild %s: %w", candFilename, err))
	}

	candFileVars := ParseEbuildVariables(candFilename)
	if candFileVars == nil || candFileVars["PN"] == "" || candFileVars["PV"] == "" {
		return fail(fmt.Errorf("could not parse PN and PV from ebuild filename %s", candFilename))
	}

	category := strings.TrimSpace(opts.Category)
	pkgName := strings.TrimSpace(opts.PackageName)
	if opts.Atom != "" {
		atom := ParsePackageAtom(opts.Atom)
		if atom.Category == "" || atom.Name == "" {
			return fail(fmt.Errorf("invalid --atom %q (expected category/package)", opts.Atom))
		}
		if category != "" && category != atom.Category {
			return fail(fmt.Errorf("--category %q conflicts with --atom category %q", category, atom.Category))
		}
		if pkgName != "" && pkgName != atom.Name {
			return fail(fmt.Errorf("package %q conflicts with --atom package %q", pkgName, atom.Name))
		}
		category = atom.Category
		pkgName = atom.Name
	}
	if pkgName == "" {
		pkgName = candFileVars["PN"]
	}
	if category == "" {
		category = strings.TrimSpace(parsedCandidate.Vars["CATEGORY"])
	}
	if category == "" {
		category = inferCategoryFromSourcePath(opts.CandidateSourcePath)
	}
	if category == "" {
		return fail(fmt.Errorf("could not determine category for ebuild %s (supply --atom or --category)", candFilename))
	}
	if _, err := ValidatePackageIdentity(category, pkgName, candFilename); err != nil {
		return fail(err)
	}
	result.Category = category
	result.Package = pkgName

	baseFS := opts.BaseFS
	if baseFS == nil {
		if _, statErr := os.Stat(repoDir); statErr == nil {
			baseFS = os.DirFS(repoDir)
		} else if errors.Is(statErr, fs.ErrNotExist) {
			baseFS = fstest.MapFS{}
		} else {
			return fail(fmt.Errorf("accessing repository %s: %w", repoDir, statErr))
		}
	}

	// Validate every package directory component under an existing repository root.
	// A package-scoped plan must not follow links to other packages or outside the repo.
	if opts.BaseFS == nil {
		for _, relative := range []string{category, path.Join(category, pkgName)} {
			info, err := os.Lstat(filepath.Join(repoDir, filepath.FromSlash(relative)))
			if err == nil && !info.IsDir() {
				return fail(fmt.Errorf("package path %s is not a regular directory", relative))
			}
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fail(err)
			}
		}
	}

	// Read repository layout.conf if present.
	var lc *LayoutConf
	if f, err := baseFS.Open("metadata/layout.conf"); err == nil {
		var parseErr error
		lc, parseErr = ParseLayoutConfFromReader(f)
		_ = f.Close()
		if parseErr != nil {
			return fail(fmt.Errorf("parsing metadata/layout.conf: %w", parseErr))
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fail(fmt.Errorf("opening metadata/layout.conf: %w", err))
	}

	effectiveHashes := opts.Hashes
	if len(effectiveHashes) == 0 && lc != nil {
		if mh := lc.GetValuesAsSlice("manifest-hashes"); len(mh) > 0 {
			effectiveHashes = mh
		}
	}
	if len(effectiveHashes) == 0 {
		effectiveHashes = []string{HashBlake2b, HashSha512}
	}

	// Validate supplied --manifest <path> structurally independent of content verification.
	var suppliedManifest *Manifest
	if opts.SuppliedManifestPath != "" || len(opts.SuppliedManifestContent) > 0 {
		m, err := ParseManifestContent(string(opts.SuppliedManifestContent))
		if err != nil {
			return fail(fmt.Errorf("parsing supplied manifest %s: %w", opts.SuppliedManifestPath, err))
		}
		if dups := findDuplicatesInManifest(m); len(dups) > 0 {
			return fail(fmt.Errorf("supplied manifest %s: %s", opts.SuppliedManifestPath, dups[0].Message))
		}
		if issues := ValidateManifest(m, effectiveHashes); len(issues) > 0 {
			return fail(fmt.Errorf("validating supplied manifest %s: %s", opts.SuppliedManifestPath, issues[0].Message))
		}
		suppliedManifest = m
	}

	// Validate supplied --metadata <path> if provided.
	var suppliedMetadata *PkgMetadata
	if opts.SuppliedMetadataPath != "" || len(opts.SuppliedMetadataContent) > 0 {
		parsedMD, err := ParseMetadataFromReader(bytes.NewReader(opts.SuppliedMetadataContent))
		if err != nil {
			result.MetadataStatus = "error"
			return fail(fmt.Errorf("parsing supplied metadata.xml %s: %w", opts.SuppliedMetadataPath, err))
		}
		pkgMD, ok := parsedMD.(*PkgMetadata)
		if !ok || pkgMD == nil {
			result.MetadataStatus = "error"
			return fail(fmt.Errorf("supplied metadata %s must be <pkgmetadata>", opts.SuppliedMetadataPath))
		}
		suppliedMetadata = pkgMD
	}

	pkgRelDir := path.Join(category, pkgName)
	manifestRelPath := path.Join(pkgRelDir, "Manifest")
	metadataRelPath := path.Join(pkgRelDir, "metadata.xml")

	// Read existing Manifest if present.
	var existingManifest *Manifest
	var existingManifestBytes []byte
	existingManifestExists := false
	if b, err := fs.ReadFile(baseFS, manifestRelPath); err == nil {
		existingManifestExists = true
		existingManifestBytes = b
		m, parseErr := ParseManifestContent(string(b))
		if parseErr != nil {
			return fail(fmt.Errorf("parsing existing manifest %s: %w", manifestRelPath, parseErr))
		}
		existingManifest = m
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fail(fmt.Errorf("reading existing manifest %s: %w", manifestRelPath, err))
	}

	// Read existing metadata.xml if present and no replacement supplied.
	var existingMetadataBytes []byte
	existingMetadataExists := false
	effectiveMetadata := suppliedMetadata
	if b, err := fs.ReadFile(baseFS, metadataRelPath); err == nil {
		existingMetadataExists = true
		existingMetadataBytes = b
		if effectiveMetadata == nil {
			if parsedMD, err := ParseMetadataFromReader(bytes.NewReader(b)); err == nil {
				if pkgMD, ok := parsedMD.(*PkgMetadata); ok {
					effectiveMetadata = pkgMD
				}
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fail(fmt.Errorf("reading existing metadata.xml %s: %w", metadataRelPath, err))
	}

	// Check artifact evidence change against existing matching revision (if any).
	artifactEvidenceChanged := false
	if _, highestExisting, found, err := FindHighestMatchingRevision(baseFS, pkgRelDir, pkgName, candFileVars["PV"]); err == nil && found {
		if existingManifest != nil && suppliedManifest != nil {
			// If candidate uses a filename already in suppliedManifest and existingManifest has a
			// different entry (and that entry isn't shared with a retained ebuild, which will be rejected as a conflict),
			// or if suppliedManifest provides updated artifact facts for candidate distfiles:
			for _, u := range parsedCandidate.SrcUri {
				se := suppliedManifest.GetEntry(u.Filename)
				ee := existingManifest.GetEntry(u.Filename)
				if se != nil && ee != nil && ManifestEntriesConflict(ee, se) {
					artifactEvidenceChanged = true
					break
				}
			}
			_ = highestExisting
		}
	} else if err != nil {
		return fail(err)
	}

	// Select revision using #614 consolidated decision engine.
	revDecision, err := SelectEbuildRevision(SelectEbuildRevisionRequest{
		FS:                      baseFS,
		PkgDir:                  pkgRelDir,
		Category:                category,
		PackageName:             pkgName,
		BaseVersion:             candFileVars["PV"],
		CandidateFilename:       candFilename,
		CandidateContent:        opts.CandidateContent,
		ArtifactEvidenceChanged: artifactEvidenceChanged,
		OverwritePolicy:         overwritePolicy,
		CompareOptions:          EbuildCompareOptions{IgnoreGeneratedHeader: true},
	})
	if err != nil {
		return fail(err)
	}

	result.Action = revDecision.Action
	result.TargetVersion = revDecision.TargetVersion
	targetEbuildRelPath := path.Join(pkgRelDir, revDecision.TargetFilename)
	result.TargetEbuildPath = filepath.Join(repoDir, category, pkgName, revDecision.TargetFilename)
	if revDecision.ExistingFilename != "" {
		result.ExistingEbuildPath = filepath.Join(repoDir, category, pkgName, revDecision.ExistingFilename)
	}

	// Re-parse candidate under the chosen TargetFilename so PMS ${PF}/${PVR} resolve accurately.
	parsedTargetCandidate, err := parseCandidateInMem(revDecision.TargetFilename, opts.CandidateContent)
	if err != nil {
		return fail(fmt.Errorf("parsing candidate as %s: %w", revDecision.TargetFilename, err))
	}

	// Determine retained distfiles from all OTHER ebuilds in the package directory.
	skipForRetained := ""
	if revDecision.Action == RevisionActionRepair || revDecision.Action == RevisionActionOverwrite || revDecision.Action == RevisionActionUnchanged {
		skipForRetained = revDecision.TargetFilename
	}
	uncertainRetained, retainedDistFiles := findAnyUncertainOtherEbuild(baseFS, pkgRelDir, skipForRetained)

	retained := ManifestDistOwnership{Files: retainedDistFiles, Uncertain: len(uncertainRetained) > 0}

	// Run static G2 ebuild validation (normal error-severity findings fail without --strict).
	if opts.LintFunc != nil {
		lintManifest := existingManifest
		if lintManifest == nil {
			lintManifest = suppliedManifest
		}
		findings, lintErr := opts.LintFunc(repoDir, category, pkgName, revDecision.TargetVersion, parsedTargetCandidate, lintManifest, effectiveMetadata, retained)
		if lintErr != nil {
			return fail(fmt.Errorf("running ebuild validation: %w", lintErr))
		}
		result.Findings = findings
		var lintErrors []string
		for _, f := range findings {
			if isFindingError(f.Severity) {
				lintErrors = append(lintErrors, f.Message)
			}
		}
		if len(lintErrors) > 0 {
			return fail(fmt.Errorf("ebuild validation failed: %s", strings.Join(lintErrors, "; ")))
		}
	}
	result.ValidationStatus = "passed"

	// Stage candidate files in memory so Manifest reconciliation and cache generation never mutate disk.
	stagedFS := newOverlayCacheFS(baseFS)
	stagedFS.setOverride(targetEbuildRelPath, opts.CandidateContent)
	if suppliedMetadata != nil {
		stagedFS.setOverride(metadataRelPath, opts.SuppliedMetadataContent)
	}

	// Stage auxiliary files alongside the candidate. Do not replace different
	// existing content: retained recipes may still reference the old file.
	var auxMutations []PlannedMutation
	auxNames := make([]string, 0, len(opts.AuxFiles))
	for rel := range opts.AuxFiles {
		auxNames = append(auxNames, rel)
	}
	sort.Strings(auxNames)
	for _, rel := range auxNames {
		if !isSafeManifestFilename("AUX", rel) || strings.ContainsAny(rel, " \t\r\n") || strings.Contains(rel, ":") {
			return fail(fmt.Errorf("invalid AUX filename %q", rel))
		}
		relPath := path.Join(pkgRelDir, "files", rel)
		// Validate the real relative path, including parents, before any destination reads.
		if opts.BaseFS == nil {
			for current := filepath.Join(repoDir, filepath.FromSlash(relPath)); current != filepath.Join(repoDir, filepath.FromSlash(pkgRelDir)); current = filepath.Dir(current) {
				info, err := os.Lstat(current)
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					return fail(err)
				}
				if err == nil && (info.Mode()&os.ModeSymlink != 0 || (current == filepath.Join(repoDir, filepath.FromSlash(relPath)) && !info.Mode().IsRegular()) || (current != filepath.Join(repoDir, filepath.FromSlash(relPath)) && !info.IsDir())) {
					return fail(fmt.Errorf("invalid AUX destination path %s", current))
				}
			}
		}
		data := opts.AuxFiles[rel]
		old, err := fs.ReadFile(baseFS, relPath)
		if err == nil {
			if !bytes.Equal(old, data) {
				return fail(fmt.Errorf("AUX file %s differs from an existing file; choose a new filename", rel))
			}
		} else if errors.Is(err, fs.ErrNotExist) {
			auxMutations = append(auxMutations, PlannedMutation{Op: MutationWrite, Path: filepath.Join(repoDir, filepath.FromSlash(relPath)), RelPath: relPath, Kind: "aux", Content: data, Mode: 0644, ExpectedMissing: true})
		} else {
			return fail(fmt.Errorf("reading AUX file %s: %w", relPath, err))
		}
		stagedFS.setOverride(relPath, data)
	}

	candidateDistFiles := make(map[string]bool)
	for _, u := range parsedTargetCandidate.SrcUri {
		candidateDistFiles[u.Filename] = true
	}

	// Reconcile Manifest scoped to the target package.
	// Build a package-view FS containing the target ebuild (and any other non-uncertain retained
	// ebuilds whose DIST entries matter), while preserving existing Manifest entries via Clean: false.
	pkgStageMap := fstest.MapFS{
		revDecision.TargetFilename: &fstest.MapFile{Data: opts.CandidateContent, Mode: 0644},
	}
	manifestRes, recErr := ReconcileManifest(ReconcileManifestOptions{
		FS:                           pkgStageMap,
		Dir:                          ".",
		ExistingManifest:             existingManifest,
		SuppliedFacts:                suppliedManifest,
		RetainedDistFiles:            retainedDistFiles,
		CandidateDistFiles:           candidateDistFiles,
		Hashes:                       effectiveHashes,
		VerifyContent:                verifyMode,
		Fix:                          true,
		Clean:                        false,
		AllowFixWithUncertainSources: !parsedTargetCandidate.SrcUriUncertain || suppliedManifest != nil,
		FailOnContentMismatch:        true,
		Fetcher:                      opts.ManifestFetcher,
	})
	result.ManifestResult = manifestRes
	if recErr != nil {
		return fail(fmt.Errorf("manifest reconciliation: %w", recErr))
	}

	// Keep explicit thick Manifest policy and already tracked local entries coherent.
	// Thin Manifests continue to contain only DIST facts supplied by the source.
	installedBytes := opts.CandidateContent
	if revDecision.Action == RevisionActionUnchanged {
		installedBytes, err = fs.ReadFile(baseFS, targetEbuildRelPath)
		if err != nil {
			return fail(err)
		}
	}
	if err := reconcileInstallLocalManifest(manifestRes, existingManifest, lc, effectiveHashes,
		revDecision.TargetFilename, installedBytes, opts.SuppliedMetadataContent,
		suppliedMetadata != nil, opts.AuxFiles); err != nil {
		return fail(err)
	}

	// Determine exact target Manifest content.
	var newManifestBytes []byte
	manifestNeedsWrite := false
	if manifestRes != nil && manifestRes.Manifest != nil {
		newManifestBytes = []byte(manifestRes.Manifest.String())
		if !existingManifestExists {
			if len(manifestRes.Manifest.Entries) > 0 {
				manifestNeedsWrite = true
			}
		} else if manifestRes.Modified && string(newManifestBytes) != string(existingManifestBytes) {
			manifestNeedsWrite = true
		}
	}
	if manifestNeedsWrite {
		result.ManifestStatus = "updated"
		stagedFS.setOverride(manifestRelPath, newManifestBytes)
	} else {
		result.ManifestStatus = "unchanged"
	}

	// Package-scoped cache calculation.
	var cacheTargetRelPath string
	var cacheTargetBytes []byte
	cacheNeedsWrite := false

	if cacheMode == InstallCacheNone {
		result.CacheStatus = "skipped"
	} else {
		policyMode := CacheModeCI
		if cacheMode == InstallCacheStrict {
			policyMode = CacheModeStrict
		}
		policy := NewCachePolicy(policyMode)
		policy.RequirePortageMetadata = opts.RequirePortageMetadata
		maps.Copy(policy.ExplicitRepos, opts.ExplicitRepos)
		policy.ReposConfPath = opts.ReposConfPath
		if opts.ResolveEclasses && policy.ReposConfPath == "" && !opts.NoRepoDiscovery {
			if _, statErr := os.Stat("/etc/portage/repos.conf"); statErr == nil {
				policy.ReposConfPath = "/etc/portage/repos.conf"
			}
		}

		eclassResolver, err := BuildEclassResolver(stagedFS, ".", policy)
		if err != nil {
			result.CacheStatus = "error"
			return fail(fmt.Errorf("building eclass resolver: %w", err))
		}

		if opts.UsePortage {
			if opts.PortageContext != nil {
				policy.PortageContext = opts.PortageContext
			} else {
				repoName, _ := ResolveRepoName(stagedFS, ".", lc)
				if repoName != "" {
					mainRepo := repoName
					if lc != nil {
						if masters := lc.Masters(); len(masters) > 0 {
							mainRepo = masters[0]
						}
					}
					var stagedManifest []byte
					if manifestRes != nil && manifestRes.Manifest != nil && len(manifestRes.Manifest.Entries) > 0 {
						stagedManifest = []byte(manifestRes.Manifest.String())
					}
					policy.PortageContext = &stagedPortageContext{
						repoDir:       repoDir,
						repoName:      repoName,
						category:      category,
						pkgName:       pkgName,
						ebuildName:    revDecision.TargetFilename,
						ebuildBytes:   opts.CandidateContent,
						manifestBytes: stagedManifest,
						auxFiles:      opts.AuxFiles,
						mainRepo:      mainRepo,
						policy:        policy,
					}
				}
			}
		}

		cacheFormats := []string{"md5-dict"}
		if lc != nil && lc.HasKey("cache-formats") {
			cacheFormats = lc.GetValuesAsSlice("cache-formats")
		}
		repoName, rnErr := ResolveRepoName(stagedFS, ".", lc)
		if rnErr != nil && !errors.Is(rnErr, fs.ErrNotExist) {
			result.CacheStatus = "error"
			return fail(fmt.Errorf("resolving repository name: %w", rnErr))
		}

		for _, format := range cacheFormats {
			if format != "md5-dict" {
				continue
			}
			verData := VersionData{
				Version: candFileVars["PV"],
				PVR:     revDecision.TargetVersion,
				Ebuild:  parsedTargetCandidate,
			}
			ident := GetCacheIdentity(".", repoName, format, category, pkgName, verData)
			expectedCache, status, cacheErr := GetExpectedCacheContent(stagedFS, ident, parsedTargetCandidate, policy, eclassResolver)
			if cacheErr != nil && !opts.RequirePortageMetadata && isEclassPortageError(cacheErr) {
				if opts.UsePortage {
					expectedCache, status, cacheErr = computePortageFallbackCache(stagedFS, ident, parsedTargetCandidate, policy, eclassResolver)
				} else if policy.Mode == CacheModeCI {
					status = CacheSkipped
					cacheErr = nil
				}
			}
			if cacheErr != nil {
				result.CacheStatus = "error"
				return fail(fmt.Errorf("computing cache metadata for %s: %w", ident.EbuildPath, cacheErr))
			}
			if status == CacheSkipped {
				result.CacheStatus = "deferred"
				if len(eclassResolver.MissingMasters()) > 0 {
					result.DeferredReasons = append(result.DeferredReasons, fmt.Sprintf("unavailable masters (%s)", strings.Join(eclassResolver.MissingMasters(), ", ")))
				} else if !opts.UsePortage {
					result.DeferredReasons = append(result.DeferredReasons, "Portage metadata evaluation disabled (enable --use-portage)")
				} else {
					result.DeferredReasons = append(result.DeferredReasons, "Portage metadata evaluation unavailable in ci mode")
				}
				continue
			}

			cacheTargetRelPath = ident.CachePath
			existingCache, readErr := fs.ReadFile(baseFS, cacheTargetRelPath)
			if readErr == nil && string(existingCache) == expectedCache {
				result.CacheStatus = "unchanged"
			} else if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
				result.CacheStatus = "error"
				return fail(fmt.Errorf("reading existing cache entry %s: %w", cacheTargetRelPath, readErr))
			} else {
				cacheTargetBytes = []byte(expectedCache)
				cacheNeedsWrite = true
				result.CacheStatus = "updated"
			}
		}
	}

	// Build bounded staged apply plan.
	var plan []PlannedMutation
	pkgAbsRoot := filepath.Join(repoDir, category, pkgName)
	allowedRoots := []string{pkgAbsRoot}

	if revDecision.Action != RevisionActionUnchanged {
		mut := PlannedMutation{
			Op:      MutationWrite,
			Path:    result.TargetEbuildPath,
			RelPath: targetEbuildRelPath,
			Kind:    "ebuild",
			Content: opts.CandidateContent,
			Mode:    0644,
		}
		if revDecision.Action == RevisionActionCreate || revDecision.Action == RevisionActionRevision {
			mut.ExpectedMissing = true
		} else if existingBytes, err := fs.ReadFile(baseFS, targetEbuildRelPath); err == nil {
			mut.ExpectedPreSHA256 = sha256Hex(existingBytes)
		}
		plan = append(plan, mut)
	}

	plan = append(plan, auxMutations...)
	if manifestNeedsWrite {
		mut := PlannedMutation{
			Op:      MutationWrite,
			Path:    filepath.Join(repoDir, category, pkgName, "Manifest"),
			RelPath: manifestRelPath,
			Kind:    "manifest",
			Content: newManifestBytes,
			Mode:    0644,
		}
		if existingManifestExists {
			mut.ExpectedPreSHA256 = sha256Hex(existingManifestBytes)
		}
		plan = append(plan, mut)
	}

	if suppliedMetadata != nil {
		if !existingMetadataExists || !bytes.Equal(existingMetadataBytes, opts.SuppliedMetadataContent) {
			mut := PlannedMutation{
				Op:      MutationWrite,
				Path:    filepath.Join(repoDir, category, pkgName, "metadata.xml"),
				RelPath: metadataRelPath,
				Kind:    "metadata",
				Content: opts.SuppliedMetadataContent,
				Mode:    0644,
			}
			if existingMetadataExists {
				mut.ExpectedPreSHA256 = sha256Hex(existingMetadataBytes)
			}
			plan = append(plan, mut)
			result.MetadataStatus = "updated"
		} else {
			result.MetadataStatus = "unchanged"
		}
	}

	if cacheNeedsWrite && cacheTargetRelPath != "" {
		cacheAbsPath := filepath.Join(repoDir, filepath.FromSlash(cacheTargetRelPath))
		allowedRoots = append(allowedRoots, filepath.Dir(cacheAbsPath))
		plan = append(plan, PlannedMutation{
			Op:      MutationWrite,
			Path:    cacheAbsPath,
			RelPath: cacheTargetRelPath,
			Kind:    "cache",
			Content: cacheTargetBytes,
			Mode:    0644,
		})
	}

	if opts.BeforeApply != nil {
		if err := opts.BeforeApply(category, pkgName, plan); err != nil {
			return fail(err)
		}
	}
	if len(plan) == 0 {
		result.Status = "unchanged"
		result.ApplyReport = &ApplyReport{DryRun: opts.DryRun}
		return result, nil
	}

	applyOpts := opts.ApplyOptions
	applyOpts.AllowedRoots = allowedRoots
	applyOpts.DryRun = opts.DryRun
	applyReport, applyErr := ApplyStagedMutations(plan, applyOpts)
	result.ApplyReport = applyReport
	if applyErr != nil {
		return fail(fmt.Errorf("applying staged install: %w", applyErr))
	}

	result.Status = "changed"
	return result, nil
}
