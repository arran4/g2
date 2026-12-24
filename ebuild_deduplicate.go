package g2

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

type ebuildItem struct {
	path    string
	version string
	digest  string
	grade   string
	slot    string
}

// DeduplicateStatus classifies the outcome of deduplicating a package directory.
type DeduplicateStatus string

const (
	DeduplicateChanged   DeduplicateStatus = "changed"
	DeduplicateUnchanged DeduplicateStatus = "unchanged"
	DeduplicateDeferred  DeduplicateStatus = "deferred"
	DeduplicateError     DeduplicateStatus = "error"
)

// DeduplicateOptions configures transactional, source-authority-aware deduplication.
type DeduplicateOptions struct {
	DryRun         bool
	Mode           CacheMode
	ExplicitRepos  map[string]string
	ReposConfPath  string
	UsePortage     bool
	PortageContext PortageContext
	ApplyOptions   ApplyOptions
}

// DeduplicatePackageResult captures the structured per-package deduplication outcome.
type DeduplicatePackageResult struct {
	Package         string            `json:"package"`
	Path            string            `json:"path"`
	Status          DeduplicateStatus `json:"status"`
	Reason          string            `json:"reason,omitempty"`
	Message         string            `json:"message,omitempty"`
	RetainedEbuilds []string          `json:"retained_ebuilds,omitempty"`
	RemovedEbuilds  []string          `json:"removed_ebuilds,omitempty"`
	AffectedFiles   []string          `json:"affected_files,omitempty"`
	ApplyReport     *ApplyReport      `json:"apply_report,omitempty"`
	Error           string            `json:"error,omitempty"`
}

// DeduplicateReport summarizes outcomes across all targeted packages.
type DeduplicateReport struct {
	DryRun       bool                       `json:"dry_run"`
	Packages     []DeduplicatePackageResult `json:"packages"`
	RemovedFiles []string                   `json:"removed_files,omitempty"`
}

// getRepoRoot extracts the repository root by taking the parent of the parent directory of an ebuild.
// e.g. for /tmp/repo/app-misc/foo/foo-1.ebuild, it returns /tmp/repo.
// for app-misc/foo/foo-1.ebuild, it returns .
func getRepoRoot(ebuildPath string) string {
	pkgDir := filepath.Dir(ebuildPath)
	catDir := filepath.Dir(pkgDir)
	repoRoot := filepath.Dir(catDir)

	if repoRoot == "" {
		return "."
	}
	return filepath.ToSlash(filepath.Clean(repoRoot))
}

// DeduplicateEbuilds scans the given targets (directories or files) for ebuilds,
// groups them by SLOT and version grade, removes duplicates based on content digest
// (ignoring `# Generated via:` lines), keeps the highest version within each grade,
// and cleans up obsolete Manifest and cache entries safely before deleting anything.
// Packages with uncertain retained sources are deferred without modifying any files.
func DeduplicateEbuilds(targets []string) ([]string, error) {
	report, err := DeduplicateEbuildsWithOptions(targets, DeduplicateOptions{})
	if report == nil {
		return nil, err
	}
	return report.RemovedFiles, err
}

func resolveEclassesForSrcURI(resolver *EclassResolver, names []string) (bool, error) {
	if resolver == nil || len(names) == 0 {
		return false, nil
	}
	seen := make(map[string]bool)
	visiting := make(map[string]bool)
	var visit func(string) (bool, error)
	visit = func(name string) (bool, error) {
		if seen[name] || visiting[name] {
			return true, nil
		}
		visiting[name] = true
		_, repo, err := resolver.resolve(name)
		if err != nil {
			if len(resolver.MissingMasters()) > 0 && strings.Contains(err.Error(), "unavailable masters") {
				return false, nil
			}
			return false, err
		}
		parsed, err := ParseEbuild(repo.FS, path.Join("eclass", name+".eclass"), ParseFull)
		if err != nil {
			return false, err
		}
		if parsed.SrcUriUncertain || parsed.UncertainVars["SRC_URI"] || parsed.Vars["SRC_URI"] != "" {
			return false, nil
		}
		for child := range strings.FieldsSeq(parsed.Vars["INHERITED"]) {
			ok, err := visit(child)
			if err != nil || !ok {
				return ok, err
			}
		}
		visiting[name] = false
		seen[name] = true
		return true, nil
	}
	for _, name := range names {
		ok, err := visit(name)
		if err != nil || !ok {
			return ok, err
		}
	}
	return true, nil
}

type repoAuthorityContext struct {
	repoName       string
	eclassResolver *EclassResolver
}

func buildRepoAuthorityContext(repoRoot string, opts DeduplicateOptions) (*repoAuthorityContext, error) {
	if repoRoot == "" || repoRoot == "/" {
		return &repoAuthorityContext{}, nil
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "metadata")); err != nil {
		if len(opts.ExplicitRepos) == 0 && opts.ReposConfPath == "" {
			return &repoAuthorityContext{}, nil
		}
	}
	mode := opts.Mode
	if mode == "" {
		mode = CacheModeCI
	}
	policy := NewCachePolicy(mode)
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	policy.ExplicitRepos = opts.ExplicitRepos
	policy.ReposConfPath = opts.ReposConfPath
	policy.PortageContext = opts.PortageContext

	cfs := NewOsCacheFS(repoRoot)
	var lc *LayoutConf
	layoutPath := filepath.ToSlash(filepath.Join("metadata", "layout.conf"))
	if f, err := cfs.Open(layoutPath); err == nil {
		lc, err = ParseLayoutConfFromReader(f)
		_ = f.Close()
		if err != nil {
			return nil, fmt.Errorf("parsing layout.conf: %w", err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("opening layout.conf: %w", err)
	}

	repoName, err := ResolveRepoName(cfs, ".", lc)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("resolving repository name: %w", err)
	}

	resolver, err := BuildEclassResolver(cfs, ".", policy)
	if err != nil {
		return nil, fmt.Errorf("building eclass resolver: %w", err)
	}
	return &repoAuthorityContext{
		repoName:       repoName,
		eclassResolver: resolver,
	}, nil
}

func resolveRetainedEbuildSources(
	pkgDir, repoRoot, category, pkgName string,
	item ebuildItem,
	authCtx *repoAuthorityContext,
	opts DeduplicateOptions,
) ([]URIEntry, bool, string, error) {
	base := filepath.Base(item.path)
	e, err := ParseEbuild(os.DirFS(pkgDir), base, ParseFull)
	if err != nil {
		return nil, false, "parse-error", fmt.Errorf("parsing retained ebuild %s: %w", item.path, err)
	}
	if e.IsSrcUriAuthoritative() {
		return e.SrcUri, true, "", nil
	}

	// If only eclasses caused non-authority, try resolving eclasses statically without uncertainty.
	if e.Vars["INHERITED"] != "" && !e.SrcUriUncertain && len(e.ParseWarnings) == 0 && authCtx != nil && authCtx.eclassResolver != nil {
		ok, err := resolveEclassesForSrcURI(authCtx.eclassResolver, strings.Fields(e.Vars["INHERITED"]))
		if err == nil && ok {
			return e.SrcUri, true, "", nil
		}
	}

	// Optional explicit Portage evaluation when requested.
	if opts.UsePortage && opts.PortageContext != nil && authCtx != nil && authCtx.repoName != "" && category != "" && pkgName != "" {
		resolved, qErr := opts.PortageContext.QueryMetadata(authCtx.repoName, category, pkgName, item.version, []string{"SRC_URI"})
		if qErr == nil {
			uris, uncertain := ParseSrcURI(resolved["SRC_URI"])
			if !uncertain {
				return uris, true, "", nil
			}
		} else if !errors.Is(qErr, ErrPortageUnavailable) || opts.Mode == CacheModeStrict {
			return nil, false, "portage-error", fmt.Errorf("evaluating %s with Portage: %w", item.path, qErr)
		}
	}

	if opts.Mode == CacheModeStrict {
		return nil, false, "source-uncertain", fmt.Errorf("retained ebuild %s has uncertain SRC_URI in strict mode", item.path)
	}
	return nil, false, "source-uncertain", nil
}

// DeduplicateEbuildsWithOptions plans, source-checks, and executes package-scoped ebuild
// deduplication using bounded staged mutations and structured reporting.
func DeduplicateEbuildsWithOptions(targets []string, opts DeduplicateOptions) (*DeduplicateReport, error) {
	if len(targets) == 0 {
		targets = []string{"."}
	}
	if opts.Mode == "" {
		opts.Mode = CacheModeCI
	}
	if err := NewCachePolicy(opts.Mode).Validate(); err != nil {
		return nil, err
	}

	var ebuildFiles []string
	seenFiles := make(map[string]bool)
	for _, target := range targets {
		info, err := os.Stat(target)
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", target, err)
		}
		if !info.IsDir() {
			if strings.HasSuffix(target, ".ebuild") {
				clean := filepath.Clean(target)
				if !seenFiles[clean] {
					seenFiles[clean] = true
					ebuildFiles = append(ebuildFiles, target)
				}
			}
			continue
		}

		err = filepath.Walk(target, func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if !info.IsDir() && strings.HasSuffix(p, ".ebuild") {
				clean := filepath.Clean(p)
				if !seenFiles[clean] {
					seenFiles[clean] = true
					ebuildFiles = append(ebuildFiles, p)
				}
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("walking %s: %w", target, err)
		}
	}
	sort.Strings(ebuildFiles)

	packages := make(map[string]map[string]map[string][]ebuildItem) // pkgDir -> slot -> grade -> items
	readErrors := make(map[string]error)

	for _, ebuildPath := range ebuildFiles {
		pkgDir := filepath.Dir(ebuildPath)
		base := filepath.Base(ebuildPath)

		vars := ParseEbuildVariables(base)
		if vars == nil {
			continue
		}
		version := vars["PVR"]
		if version == "" {
			version = vars["PV"]
		}

		contentBytes, err := os.ReadFile(ebuildPath)
		if err != nil {
			readErrors[pkgDir] = fmt.Errorf("reading %s: %w", ebuildPath, err)
			continue
		}

		lines := strings.Split(string(contentBytes), "\n")
		hasher := md5.New()
		slot := "0"
		for i, line := range lines {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "# Generated via:") {
				continue
			}
			if i > 0 {
				_, _ = io.WriteString(hasher, "\n")
			}
			_, _ = io.WriteString(hasher, line)

			if strings.HasPrefix(trimmed, "SLOT=") {
				parts := strings.SplitN(trimmed, "=", 2)
				if len(parts) == 2 {
					slot = strings.Trim(parts[1], `"'`)
				}
			}
		}
		digest := hex.EncodeToString(hasher.Sum(nil))

		grade := "release"
		vLower := strings.ToLower(version)
		if strings.Contains(vLower, "9999") {
			grade = "9999"
		} else {
			for _, tag := range []string{"alpha", "beta", "rc", "pre", "test"} {
				if strings.Contains(vLower, tag) {
					grade = tag
					break
				}
			}
		}

		item := ebuildItem{
			path:    ebuildPath,
			version: version,
			digest:  digest,
			grade:   grade,
			slot:    slot,
		}

		if packages[pkgDir] == nil {
			packages[pkgDir] = make(map[string]map[string][]ebuildItem)
		}
		if packages[pkgDir][slot] == nil {
			packages[pkgDir][slot] = make(map[string][]ebuildItem)
		}
		packages[pkgDir][slot][grade] = append(packages[pkgDir][slot][grade], item)
	}

	// Ensure packages that only had read errors are still reported.
	pkgDirSet := make(map[string]bool)
	for pkgDir := range packages {
		pkgDirSet[pkgDir] = true
	}
	for pkgDir := range readErrors {
		pkgDirSet[pkgDir] = true
	}
	pkgDirs := make([]string, 0, len(pkgDirSet))
	for pkgDir := range pkgDirSet {
		pkgDirs = append(pkgDirs, pkgDir)
	}
	sort.Strings(pkgDirs)

	report := &DeduplicateReport{DryRun: opts.DryRun}
	repoCtxCache := make(map[string]*repoAuthorityContext)
	var firstErr error

	for _, pkgDir := range pkgDirs {
		category := filepath.Base(filepath.Dir(pkgDir))
		pkgName := filepath.Base(pkgDir)
		pkgIdent := pkgName
		if category != "" && category != "." && category != "/" {
			pkgIdent = category + "/" + pkgName
		}

		pkgRes := DeduplicatePackageResult{
			Package: pkgIdent,
			Path:    pkgDir,
			Status:  DeduplicateUnchanged,
		}

		if rErr, hasReadErr := readErrors[pkgDir]; hasReadErr {
			pkgRes.Status = DeduplicateError
			pkgRes.Reason = "preflight-read-error"
			pkgRes.Error = rErr.Error()
			pkgRes.Message = rErr.Error()
			report.Packages = append(report.Packages, pkgRes)
			if firstErr == nil {
				firstErr = rErr
			}
			continue
		}

		slots := packages[pkgDir]
		var toRemove []ebuildItem
		var retained []ebuildItem

		for _, grades := range slots {
			for _, items := range grades {
				digestGroups := make(map[string][]ebuildItem)
				var digests []string
				for _, item := range items {
					if _, ok := digestGroups[item.digest]; !ok {
						digests = append(digests, item.digest)
					}
					digestGroups[item.digest] = append(digestGroups[item.digest], item)
				}
				sort.Strings(digests)

				var keptItems []ebuildItem
				for _, dg := range digests {
					dgItems := digestGroups[dg]
					sort.Slice(dgItems, func(i, j int) bool {
						return CompareVersions(dgItems[i].version, dgItems[j].version) < 0
					})
					if len(dgItems) > 1 {
						toRemove = append(toRemove, dgItems[:len(dgItems)-1]...)
					}
					keptItems = append(keptItems, dgItems[len(dgItems)-1])
				}

				sort.Slice(keptItems, func(i, j int) bool {
					return CompareVersions(keptItems[i].version, keptItems[j].version) < 0
				})
				if len(keptItems) > 1 {
					toRemove = append(toRemove, keptItems[:len(keptItems)-1]...)
					retained = append(retained, keptItems[len(keptItems)-1])
				} else if len(keptItems) == 1 {
					retained = append(retained, keptItems[0])
				}
			}
		}

		sort.Slice(retained, func(i, j int) bool { return retained[i].path < retained[j].path })
		sort.Slice(toRemove, func(i, j int) bool { return toRemove[i].path < toRemove[j].path })
		for _, r := range retained {
			pkgRes.RetainedEbuilds = append(pkgRes.RetainedEbuilds, filepath.Base(r.path))
		}

		if len(toRemove) == 0 {
			pkgRes.Status = DeduplicateUnchanged
			pkgRes.Message = "no superseded or duplicate ebuilds"
			report.Packages = append(report.Packages, pkgRes)
			continue
		}

		// Preflight Manifest before deleting anything.
		manifestPath := filepath.Join(pkgDir, "Manifest")
		manifestExists := false
		var origManifestBytes []byte
		var manifest *Manifest
		if info, statErr := os.Stat(manifestPath); statErr == nil && !info.IsDir() {
			manifestExists = true
			var readMErr error
			origManifestBytes, readMErr = os.ReadFile(manifestPath)
			if readMErr != nil {
				err := fmt.Errorf("reading manifest %s: %w", manifestPath, readMErr)
				pkgRes.Status = DeduplicateError
				pkgRes.Reason = "preflight-manifest-error"
				pkgRes.Error = err.Error()
				report.Packages = append(report.Packages, pkgRes)
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			var parseMErr error
			manifest, parseMErr = ParseManifestContent(string(origManifestBytes))
			if parseMErr != nil {
				err := fmt.Errorf("parsing manifest %s: %w", manifestPath, parseMErr)
				pkgRes.Status = DeduplicateError
				pkgRes.Reason = "preflight-manifest-error"
				pkgRes.Error = err.Error()
				report.Packages = append(report.Packages, pkgRes)
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
		} else if statErr != nil && !os.IsNotExist(statErr) {
			err := fmt.Errorf("stat manifest %s: %w", manifestPath, statErr)
			pkgRes.Status = DeduplicateError
			pkgRes.Reason = "preflight-manifest-error"
			pkgRes.Error = err.Error()
			report.Packages = append(report.Packages, pkgRes)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		repoRoot := getRepoRoot(filepath.Join(pkgDir, "dummy.ebuild"))
		authCtx, ok := repoCtxCache[repoRoot]
		if !ok {
			var ctxErr error
			authCtx, ctxErr = buildRepoAuthorityContext(repoRoot, opts)
			if ctxErr != nil {
				pkgRes.Status = DeduplicateError
				pkgRes.Reason = "preflight-context-error"
				pkgRes.Error = ctxErr.Error()
				report.Packages = append(report.Packages, pkgRes)
				if firstErr == nil {
					firstErr = ctxErr
				}
				continue
			}
			repoCtxCache[repoRoot] = authCtx
		}

		// Source authority gate across ALL retained ebuilds before any mutation.
		foundFiles := make(map[string]bool)
		deferred := false
		var gateErr error
		var gateReason string
		for _, ret := range retained {
			foundFiles[filepath.Base(ret.path)] = true
			uris, auth, reason, srcErr := resolveRetainedEbuildSources(pkgDir, repoRoot, category, pkgName, ret, authCtx, opts)
			if srcErr != nil {
				gateErr = srcErr
				gateReason = reason
				break
			}
			if !auth {
				deferred = true
				gateReason = reason
				break
			}
			for _, u := range uris {
				foundFiles[u.Filename] = true
			}
		}

		if gateErr != nil {
			pkgRes.Status = DeduplicateError
			pkgRes.Reason = gateReason
			pkgRes.Error = gateErr.Error()
			pkgRes.Message = gateErr.Error()
			report.Packages = append(report.Packages, pkgRes)
			if firstErr == nil {
				firstErr = gateErr
			}
			continue
		}
		if deferred {
			pkgRes.Status = DeduplicateDeferred
			pkgRes.Reason = gateReason
			pkgRes.Message = fmt.Sprintf("deferred %s: retained ebuild sources cannot be resolved authoritatively", pkgIdent)
			log.Printf("DeduplicateEbuilds: %s", pkgRes.Message)
			report.Packages = append(report.Packages, pkgRes)
			continue
		}

		// Plan bounded deletions and Manifest reconciliation.
		var plan []PlannedMutation
		allowedRoots := []string{pkgDir}
		allowedRootSeen := map[string]bool{filepath.Clean(pkgDir): true}
		addAllowedRoot := func(r string) {
			c := filepath.Clean(r)
			if !allowedRootSeen[c] {
				allowedRootSeen[c] = true
				allowedRoots = append(allowedRoots, r)
			}
		}

		for _, rem := range toRemove {
			plan = append(plan, PlannedMutation{
				Op:      MutationDelete,
				Path:    rem.path,
				RelPath: filepath.Base(rem.path),
				Kind:    "ebuild",
			})
			pkgRes.RemovedEbuilds = append(pkgRes.RemovedEbuilds, filepath.Base(rem.path))
			pkgRes.AffectedFiles = append(pkgRes.AffectedFiles, rem.path)

			if repoRoot != "" && repoRoot != "/" {
				for _, cachePath := range []string{
					GetCachePath(repoRoot, "md5-dict", category, pkgName, rem.version),
					filepath.ToSlash(filepath.Join(repoRoot, "metadata", "cache", category, fmt.Sprintf("%s-%s", pkgName, rem.version))),
				} {
					if cachePath == "" {
						continue
					}
					if _, statErr := os.Stat(cachePath); statErr == nil {
						addAllowedRoot(filepath.Dir(cachePath))
						plan = append(plan, PlannedMutation{
							Op:                   MutationDelete,
							Path:                 cachePath,
							RelPath:              cachePath,
							Kind:                 "cache",
							AllowMissingOnDelete: true,
						})
						pkgRes.AffectedFiles = append(pkgRes.AffectedFiles, cachePath)
					}
				}
			}
		}

		if manifestExists && manifest != nil {
			var obsolete []string
			for _, entry := range manifest.Entries {
				if (entry.Type == "DIST" || entry.Type == "EBUILD") && !foundFiles[entry.Filename] {
					obsolete = append(obsolete, entry.Filename)
				}
			}
			if len(obsolete) > 0 {
				for _, fn := range obsolete {
					manifest.Remove(fn)
				}
				manifest.Sort()
				newBytes := []byte(manifest.String())
				if string(newBytes) != string(origManifestBytes) {
					plan = append(plan, PlannedMutation{
						Op:                MutationWrite,
						Path:              manifestPath,
						RelPath:           "Manifest",
						Kind:              "manifest",
						Content:           newBytes,
						Mode:              0644,
						ExpectedPreSHA256: sha256Hex(origManifestBytes),
					})
					pkgRes.AffectedFiles = append(pkgRes.AffectedFiles, manifestPath)
				}
			}
		}

		applyOpts := opts.ApplyOptions
		applyOpts.AllowedRoots = allowedRoots
		applyOpts.DryRun = opts.DryRun
		if applyOpts.WriteFileFunc == nil && atomicWriteManifestTestHook != nil {
			mSnapshot := manifest
			applyOpts.WriteFileFunc = func(p string, data []byte, perm os.FileMode) error {
				if filepath.Base(p) == "Manifest" && atomicWriteManifestTestHook != nil {
					return atomicWriteManifestTestHook(p, mSnapshot)
				}
				return AtomicWriteFile(p, data, perm)
			}
		}

		applyRep, applyErr := ApplyStagedMutations(plan, applyOpts)
		pkgRes.ApplyReport = applyRep
		if applyRep != nil {
			for _, rec := range applyRep.Completed {
				if rec.Kind == "ebuild" && rec.Op == MutationDelete {
					report.RemovedFiles = append(report.RemovedFiles, rec.Path)
				}
			}
		}
		if applyErr != nil {
			pkgRes.Status = DeduplicateError
			pkgRes.Reason = "apply-failed"
			pkgRes.Error = applyErr.Error()
			pkgRes.Message = applyErr.Error()
			report.Packages = append(report.Packages, pkgRes)
			return report, fmt.Errorf("deduplicate %s: %w", pkgIdent, applyErr)
		}

		pkgRes.Status = DeduplicateChanged
		pkgRes.Message = fmt.Sprintf("deduplicated %d ebuild(s)", len(pkgRes.RemovedEbuilds))
		report.Packages = append(report.Packages, pkgRes)
	}

	return report, firstErr
}
