package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/arran4/g2"
	"github.com/arran4/g2/lints"
	"github.com/go-git/go-git/v5/plumbing/transport"

	_ "github.com/arran4/g2/lints/ebuild"
)

func (cfg *CmdEbuildArgConfig) cmdEbuildInstall(args []string) error {
	fsFlags := flag.NewFlagSet("install", flag.ExitOnError)
	repoFlag := fsFlags.String("repo", "", "Legacy target directory (alias for --to)")
	fromFlag := fsFlags.String("from", "", "Source ebuild file, package directory, local repository (name or directory), Git repository URL or - (stdin); file:, dir:, repo:, git:, git-cli: selectors")
	fromRef := fsFlags.String("from-ref", "", "Remote source branch, tag or exact commit (default remote HEAD)")
	toFlag := fsFlags.String("to", "", "Target local repository name or directory, or Git repository URL (repo:, dir:, git:, git-cli: selectors)")
	modeFlag := fsFlags.String("mode", "apply", "Installation mode (apply for local, pr for supported remote; commit or push explicit)")
	fromTokenEnv := fsFlags.String("from-token-env", "", "Existing environment variable containing the source HTTPS token")
	fromTokenUser := fsFlags.String("from-token-user", "", "Source HTTPS username (default for github.com/gitlab.com)")
	toTokenEnv := fsFlags.String("to-token-env", "", "Existing environment variable containing destination HTTPS or hosted review API token")
	toTokenUser := fsFlags.String("to-token-user", "", "Destination HTTPS username (default for GitHub/GitLab)")
	toBranch := fsFlags.String("to-branch", "", "New review branch (--mode pr only; default unique generated name)")
	toProvider := fsFlags.String("to-provider", "", "Review provider (github or gitlab); explicitly select gitlab for self-hosted")
	gitBackend := fsFlags.String("git-backend", "go-git", "Git backend for commit/push/review (go-git, or explicitly opt in to git for local commit; git-cli: selects native remote transport)")
	gitMessage := fsFlags.String("message", "", "Commit message")
	toRemote := fsFlags.String("to-remote", "origin", "Configured destination remote")
	toBase := fsFlags.String("to-base", "", "Remote destination branch (default remote default branch)")
	expectedBase := fsFlags.String("to-expected-base", "", "Expected destination base commit (full SHA)")
	liveFlag := fsFlags.Bool("include-live", false, "Include live 9999 versions in source selection")
	var fileFlags installFileFlags
	fsFlags.Var(&fileFlags, "file", "AUX source path, optionally source=relative-target (repeatable)")
	atomFlag := fsFlags.String("atom", "", "Explicit target package atom (e.g. category/package)")
	categoryFlag := fsFlags.String("category", "", "Explicit target category")
	manifestFlag := fsFlags.String("manifest", "", "Path to Gentoo Manifest file supplying precomputed DIST artifact facts")
	metadataFlag := fsFlags.String("metadata", "", "Path to package metadata.xml to validate and install")
	verifyContentFlag := fsFlags.String("verify-content", string(g2.VerifyContentNone), "Remote artifact content verification mode: none, new, or all")
	overwriteFlag := fsFlags.Bool("overwrite", false, "Explicitly overwrite highest matching existing ebuild revision in place")
	overwriteIfInvalidFlag := fsFlags.Bool("overwrite-if-invalid", false, "Overwrite highest matching existing ebuild revision only if its Bash syntax is demonstrably invalid")
	cacheModeFlag := fsFlags.String("cache-mode", string(g2.InstallCacheCI), "Package-scoped md5-cache mode: ci, strict, or none")
	resolveEclassesFlag := fsFlags.Bool("resolve-eclasses", false, "Resolve inherited eclasses from explicit masters or local Portage configuration")
	mastersFlag := fsFlags.String("master-repo", "", "Comma-separated master repository mappings: name=path")
	reposConfFlag := fsFlags.String("repos-conf", "", "Path to Portage repos.conf used to resolve masters")
	noRepoDiscoveryFlag := fsFlags.Bool("no-repo-discovery", false, "Disable optimistic /etc/portage/repos.conf discovery")
	usePortageFlag := fsFlags.Bool("use-portage", false, "Explicitly opt in to staged Portage (portageq) metadata evaluation")
	dryRunFlag := fsFlags.Bool("dry-run", false, "Validate and plan changes without modifying destination files")
	formatFlag := fsFlags.String("format", "text", "Output format: text or json")

	if err := fsFlags.Parse(args); err != nil {
		return fmt.Errorf("parsing flags: %w", err)
	}

	if *formatFlag != "text" && *formatFlag != "json" {
		return fmt.Errorf("invalid format %q (want text or json)", *formatFlag)
	}

	verifyMode, err := g2.ParseVerifyContentMode(*verifyContentFlag)
	if err != nil {
		return err
	}
	cacheMode, err := g2.ParseInstallCacheMode(*cacheModeFlag)
	if err != nil {
		return err
	}
	overwritePolicy, err := g2.ParseOverwritePolicy(*overwriteFlag, *overwriteIfInvalidFlag)
	if err != nil {
		return err
	}

	explicitRepos := make(map[string]string)
	if *mastersFlag != "" {
		for mapping := range strings.SplitSeq(*mastersFlag, ",") {
			name, location, ok := strings.Cut(mapping, "=")
			if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(location) == "" {
				return fmt.Errorf("invalid --master-repo mapping %q (want name=path)", mapping)
			}
			explicitRepos[strings.TrimSpace(name)] = strings.TrimSpace(location)
		}
	}

	switch *modeFlag {
	case "apply", "commit", "push", "pr":
	default:
		return fmt.Errorf("unsupported installation mode %q", *modeFlag)
	}
	if *repoFlag != "" && *toFlag != "" {
		return fmt.Errorf("--to and --repo cannot both be supplied")
	}
	loc := installLocations{reposConf: *reposConfFlag, noDiscovery: *noRepoDiscoveryFlag}
	dest := *toFlag
	legacy := *repoFlag != ""
	if legacy {
		dest = *repoFlag
	}
	if dest == "" {
		dest = "."
	}
	destinationURL, remoteDestination, err := installGitURL(dest)
	if err != nil {
		return err
	}
	nativeDestination := strings.HasPrefix(dest, "git-cli:")
	var modeExplicit, backendExplicit bool
	fsFlags.Visit(func(f *flag.Flag) {
		if f.Name == "mode" {
			modeExplicit = true
		}
		if f.Name == "git-backend" {
			backendExplicit = true
		}
	})
	if remoteDestination && !modeExplicit {
		*modeFlag = "pr"
	}
	if nativeDestination {
		if *modeFlag != "push" && *modeFlag != "pr" {
			return fmt.Errorf("git-cli: destination requires remote push or hosted review mode")
		}
		if backendExplicit && *gitBackend != "git" {
			return fmt.Errorf("git-cli: destination conflicts with --git-backend %s", *gitBackend)
		}
		if *toTokenUser != "" || (*modeFlag == "push" && *toTokenEnv != "") {
			return fmt.Errorf("git-cli: uses configured native Git credentials; --to-token-env is supported only for the hosted review API and --to-token-user requires the git: selector")
		}
		*gitBackend = "git"
	}
	if *modeFlag == "apply" && (*gitBackend != "go-git" || *gitMessage != "" || *toRemote != "origin" || *toBase != "" || *expectedBase != "" || *toTokenEnv != "" || *toTokenUser != "") {
		return fmt.Errorf("git destination options require an explicit publication mode")
	}
	if *modeFlag == "commit" && (*toRemote != "origin" || *toBase != "" || *toTokenEnv != "" || *toTokenUser != "") {
		return fmt.Errorf("remote selection requires --mode push or pr")
	}
	if *modeFlag != "pr" && (*toBranch != "" || *toProvider != "") {
		return fmt.Errorf("--to-branch and --to-provider require --mode pr")
	}
	var review installReviewProvider
	var destAuth transport.AuthMethod
	if remoteDestination {
		token, err := readInstallToken(*toTokenEnv, os.LookupEnv)
		if err != nil {
			return err
		}
		user := *toTokenUser
		if *modeFlag == "pr" {
			provider, err := newInstallHostedReview(destinationURL, *toProvider, token)
			if err != nil {
				return err
			}
			review = provider
			if user == "" && provider.provider == "gitlab" {
				user = "oauth2"
			}
			if *toBranch != "" {
				if _, err := installReviewBranch(*toBranch, "refs/heads/"+strings.TrimPrefix(*toBase, "refs/heads/"), "", ""); err != nil {
					return err
				}
			}
		}
		// In native review mode, the named token authorizes provider API
		// operations only. Git uses its caller-configured credentials.
		if !nativeDestination {
			destAuth, err = installHTTPSAuth(destinationURL, user, token)
			if err != nil {
				return err
			}
		}
	} else if *modeFlag == "pr" || *toTokenEnv != "" || *toTokenUser != "" {
		return fmt.Errorf("review mode and explicit destination HTTPS authentication require a remote --to URL")
	}
	var targetRepo installLocation
	if remoteDestination {
		if legacy || (*modeFlag != "push" && *modeFlag != "pr") || (*gitBackend != "go-git" && !nativeDestination) || *toRemote != "origin" {
			return fmt.Errorf("remote destination requires --to, --mode push or pr, a compatible Git selector and origin")
		}
	} else {
		targetRepo, err = loc.resolve(dest, false, legacy)
		if err != nil {
			return err
		}
	}

	targets := fsFlags.Args()
	sourceAtom := *atomFlag
	var packageDir string
	var sourceSnapshot *installSourceSnapshot
	if (*fromRef != "" || *fromTokenEnv != "" || *fromTokenUser != "") && (*fromFlag == "" || *fromFlag == "-") {
		return fmt.Errorf("source Git options require a Git repository source")
	}
	if *fromFlag != "" {
		if *fromFlag == "-" {
			if *fromRef != "" {
				return fmt.Errorf("source Git options require a Git repository source")
			}
			if len(targets) != 1 {
				return fmt.Errorf("--from - requires an ebuild filename")
			}
			targets = append([]string{"-"}, targets...)
		} else {
			remoteURL, remote, err := installGitURL(*fromFlag)
			if err != nil {
				return err
			}
			var source installLocation
			if remote {
				if remoteDestination && sameInstallGitLocation(remoteURL, destinationURL) {
					return fmt.Errorf("source and destination repositories must differ")
				}
				var root string
				var snapshot *installSourceSnapshot
				var cleanup func()
				if strings.HasPrefix(*fromFlag, "git-cli:") {
					if *fromTokenEnv != "" || *fromTokenUser != "" {
						return fmt.Errorf("git-cli: sources use native Git credentials; --from-token-env and --from-token-user require the git: selector")
					}
					root, snapshot, cleanup, err = checkoutNativeInstallSource(remoteURL, *fromRef, nativeInstallSourceRunner(os.Environ()))
				} else {
					token, tokenErr := readInstallToken(*fromTokenEnv, os.LookupEnv)
					if tokenErr != nil {
						return tokenErr
					}
					auth, authErr := installHTTPSAuth(remoteURL, *fromTokenUser, token)
					if authErr != nil {
						return authErr
					}
					root, snapshot, cleanup, err = checkoutInstallSource(remoteURL, *fromRef, auth)
				}
				if err != nil {
					return err
				}
				defer cleanup()
				sourceSnapshot, source = snapshot, installLocation{Path: root}
			} else {
				if *fromRef != "" || *fromTokenEnv != "" || *fromTokenUser != "" {
					return fmt.Errorf("source Git options require a Git repository source")
				}
				source, err = loc.resolve(*fromFlag, true, false)
				if err != nil {
					return err
				}
			}
			if source.File {
				if len(targets) != 0 {
					return fmt.Errorf("unexpected positional arguments with file source")
				}
				targets = []string{source.Path}
			} else {
				if *atomFlag != "" {
					return fmt.Errorf("--atom is only supported for file or stdin sources; use a positional package atom for directory sources")
				}
				sourceRoot, candidate, atom, err := selectLocalDirectoryInstallCandidate(source, targets, *liveFlag)
				if err != nil {
					return err
				}
				sourceAtom, targets = atom, []string{candidate}
				packageDir = filepath.Dir(candidate)
				srcRoot, err := filepath.Abs(sourceRoot)
				if err != nil {
					return err
				}
				dstRoot, err := filepath.Abs(targetRepo.Path)
				if err != nil {
					return err
				}
				if resolved, err := filepath.EvalSymlinks(srcRoot); err == nil {
					srcRoot = resolved
				}
				if resolved, err := filepath.EvalSymlinks(dstRoot); err == nil {
					dstRoot = resolved
				}
				if !remoteDestination && srcRoot == dstRoot {
					return fmt.Errorf("source and destination repositories must differ")
				}
			}
		}
	}
	if len(targets) == 0 || (targets[0] == "-" && len(targets) != 2) || (targets[0] != "-" && len(targets) != 1) {
		return fmt.Errorf("usage: g2 ebuild install [flags] <ebuild file | - <ebuild filename>>")
	}
	manifestPath, suppliedManifestContent, err := readInstallSidecar(*manifestFlag, targets[0], "Manifest")
	if err != nil {
		return err
	}
	metadataPath, suppliedMetadataContent, err := readInstallSidecar(*metadataFlag, targets[0], "metadata.xml")
	if err != nil {
		return err
	}
	auxFiles, err := readInstallAuxFiles(fileFlags, packageDir)
	if err != nil {
		return err
	}

	wfs := NewOSFS("")
	opts := g2.InstallEbuildOptions{
		RepoDir:                 targetRepo.Path,
		Category:                *categoryFlag,
		Atom:                    sourceAtom,
		SuppliedManifestPath:    manifestPath,
		SuppliedManifestContent: suppliedManifestContent,
		SuppliedMetadataPath:    metadataPath,
		AuxFiles:                auxFiles,
		SuppliedMetadataContent: suppliedMetadataContent,
		VerifyContent:           verifyMode,
		OverwritePolicy:         overwritePolicy,
		CacheMode:               cacheMode,
		ResolveEclasses:         *resolveEclassesFlag,
		ExplicitRepos:           explicitRepos,
		ReposConfPath:           *reposConfFlag,
		NoRepoDiscovery:         *noRepoDiscoveryFlag,
		UsePortage:              *usePortageFlag,
		ManifestFetcher:         manifestFetcher,
		DryRun:                  *dryRunFlag,
		LintFunc:                defaultInstallLintFunc(cacheMode),
	}
	var publication *installGitTransaction
	gitOpts := installGitOptions{
		mode: *modeFlag, backend: *gitBackend, message: *gitMessage, remote: *toRemote, base: *toBase, expectedBase: *expectedBase, dryRun: *dryRunFlag, auth: destAuth, review: review, reviewBranch: *toBranch,
		nativeRemote: nativeDestination,
	}
	if *modeFlag != "apply" && !remoteDestination {
		publication, err = openInstallGitTransaction(targetRepo.Path, gitOpts)
		if err != nil {
			return err
		}
		opts.BeforeApply = publication.BeforeApply
	}

	var res *g2.InstallEbuildResult
	var installErr error
	var gitResult *installGitResult
	if remoteDestination {
		opts.CandidateFilename, opts.CandidateSourcePath, opts.CandidateContent, err = readInstallCandidate(wfs, targets, os.Stdin)
		if err != nil {
			return err
		}
		res, gitResult, installErr = installRemoteDestination(destinationURL, opts, gitOpts)
	} else {
		res, installErr = cfg.installEbuildWithFS(wfs, targets, os.Stdin, opts)
		if publication != nil {
			gitResult = &publication.result
			if installErr == nil {
				installErr = publication.finish(res)
			}
		}
	}
	if res != nil && installErr != nil {
		res.Status = "error"
		res.Error = installErr.Error()
	}

	if *formatFlag == "json" && res != nil {
		type output struct {
			*g2.InstallEbuildResult
			Git    *installGitResult      `json:"git,omitempty"`
			Source *installSourceSnapshot `json:"source,omitempty"`
		}
		o := output{InstallEbuildResult: res, Source: sourceSnapshot}
		o.Git = gitResult
		out, mErr := json.MarshalIndent(o, "", "  ")
		if mErr != nil {
			return fmt.Errorf("marshaling install result: %w", mErr)
		}
		fmt.Println(string(out))
	} else if res != nil && installErr == nil {
		verb := strings.ToUpper(string(res.Action))
		if *dryRunFlag {
			verb = "DRY-RUN " + verb
		}
		fmt.Printf("%s %s/%s-%s -> %s (validation=%s, manifest=%s, metadata=%s, cache=%s)\n",
			verb, res.Category, res.Package, res.TargetVersion, res.TargetEbuildPath,
			res.ValidationStatus, res.ManifestStatus, res.MetadataStatus, res.CacheStatus)
		if sourceSnapshot != nil {
			fmt.Printf("  source commit: %s\n", sourceSnapshot.Commit)
		}
		if gitResult != nil {
			fmt.Printf("  git: %s %s\n", gitResult.State, gitResult.Commit)
			if gitResult.ReviewURL != "" {
				fmt.Printf("  review: %s\n", gitResult.ReviewURL)
			}
		}
		for _, r := range res.DeferredReasons {
			fmt.Printf("  deferred: %s\n", r)
		}
	} else if res != nil && res.ApplyReport != nil && res.ApplyReport.Dirty {
		fmt.Fprintf(os.Stderr, "Partial apply failure (%d completed, %d pending). %s\n",
			len(res.ApplyReport.Completed), len(res.ApplyReport.Pending), res.ApplyReport.RecoveryAdvice)
	}

	return installErr
}

func defaultInstallLintFunc(cacheMode g2.InstallCacheMode) g2.InstallLintFunc {
	return func(repoDir, category, pkgName, pvr string, eb *g2.Ebuild, manifest *g2.Manifest, metadata *g2.PkgMetadata, retained g2.ManifestDistOwnership) ([]g2.InstallLintFinding, error) {
		pv := pvr
		if eb != nil && eb.Vars != nil && eb.Vars["PV"] != "" {
			pv = eb.Vars["PV"]
		}
		pkgData := g2.PackageData{
			Name:                  pkgName,
			Category:              category,
			Manifest:              manifest,
			Metadata:              metadata,
			RetainedDistOwnership: retained,
			Versions: []g2.VersionData{{
				Version: pv,
				PVR:     pvr,
				Ebuild:  eb,
			}},
		}
		// Detect whether repository has initialized metadata/profiles so RepoNameMissing
		// is enforced for real overlays and strict mode without breaking minimal uninitialized dirs.
		hasRepoMarkers := false
		if _, err := os.Stat(filepath.Join(repoDir, "metadata", "layout.conf")); err == nil {
			hasRepoMarkers = true
		} else if _, err := os.Stat(filepath.Join(repoDir, "profiles", "repo_name")); err == nil {
			hasRepoMarkers = true
		}

		raw := lints.PerformLintingResults(repoDir, &pkgData)
		findings := make([]g2.InstallLintFinding, 0, len(raw))
		for _, r := range raw {
			if r.RuleMetadata.ID == "RepoNameMissing" && !hasRepoMarkers && cacheMode != g2.InstallCacheStrict {
				continue
			}
			// Manifest is reconciled by install itself; metadata.xml is optional unless supplied.
			if r.RuleMetadata.ID == "MissingManifest" || r.RuleMetadata.ID == "MissingMetadata" ||
				strings.Contains(r.Message, "Missing or unparsable Manifest file") ||
				(metadata == nil && strings.Contains(r.Message, "Missing metadata.xml")) {
				continue
			}
			findings = append(findings, g2.InstallLintFinding{
				RuleID:   string(r.RuleMetadata.ID),
				Severity: string(r.RuleMetadata.Severity),
				Message:  r.Message,
				File:     r.File,
			})
		}
		return findings, nil
	}
}

func readInstallCandidate(wfs WritableFS, targets []string, stdin io.Reader) (filename string, sourcePath string, content []byte, err error) {
	if len(targets) == 0 {
		return "", "", nil, fmt.Errorf("usage: g2 ebuild install [flags] <ebuild file | - <ebuild filename>>")
	}
	target := targets[0]
	if target == "-" {
		if len(targets) < 2 {
			return "", "", nil, fmt.Errorf("when using stdin, provide the ebuild filename as the second argument")
		}
		b, err := io.ReadAll(stdin)
		if err != nil {
			return "", "", nil, fmt.Errorf("reading stdin: %w", err)
		}
		return filepath.Base(targets[1]), "-", b, nil
	}
	if _, isOSFS := wfs.(*OSFS); isOSFS || wfs == nil {
		b, err := readRegularInstallFile(target)
		if err != nil {
			return "", "", nil, fmt.Errorf("reading file %s: %w", target, err)
		}
		return filepath.Base(target), target, b, nil
	}
	b, err := fs.ReadFile(wfs, filepath.ToSlash(target))
	if err != nil {
		return "", "", nil, fmt.Errorf("reading file %s: %w", target, err)
	}
	return filepath.Base(target), target, b, nil
}

// InstallEbuild provides backwards-compatible programmatic access for callers/tests
// using a WritableFS (including in-memory MockFS).
func (cfg *CmdEbuildArgConfig) InstallEbuild(wfs WritableFS, targets []string, repoDir string, stdin io.Reader) error {
	_, err := cfg.installEbuildWithFS(wfs, targets, stdin, g2.InstallEbuildOptions{
		RepoDir:  repoDir,
		LintFunc: defaultInstallLintFunc(g2.InstallCacheCI),
	})
	return err
}

func (cfg *CmdEbuildArgConfig) installEbuildWithFS(wfs WritableFS, targets []string, stdin io.Reader, opts g2.InstallEbuildOptions) (*g2.InstallEbuildResult, error) {
	filename, sourcePath, content, err := readInstallCandidate(wfs, targets, stdin)
	if err != nil {
		return nil, err
	}
	opts.CandidateFilename = filename
	opts.CandidateSourcePath = sourcePath
	opts.CandidateContent = content

	// When using a non-OS WritableFS (e.g. MockFS in tests), bridge reads and writes through wfs.
	if _, isOSFS := wfs.(*OSFS); !isOSFS && wfs != nil {
		repoClean := filepath.ToSlash(filepath.Clean(opts.RepoDir))
		if sub, subErr := fs.Sub(wfs, repoClean); subErr == nil {
			opts.BaseFS = sub
		} else {
			opts.BaseFS = wfs
		}
		if opts.ApplyOptions.WriteFileFunc == nil {
			cwd, _ := os.Getwd()
			opts.ApplyOptions.WriteFileFunc = func(absTarget string, data []byte, perm fs.FileMode) error {
				rel := absTarget
				if cwd != "" {
					if r, relErr := filepath.Rel(cwd, absTarget); relErr == nil {
						rel = r
					}
				}
				return wfs.WriteFile(filepath.ToSlash(rel), data, perm)
			}
		}
		if opts.ApplyOptions.RemoveFileFunc == nil {
			cwd, _ := os.Getwd()
			opts.ApplyOptions.RemoveFileFunc = func(absTarget string) error {
				rel := absTarget
				if cwd != "" {
					if r, relErr := filepath.Rel(cwd, absTarget); relErr == nil {
						rel = r
					}
				}
				return wfs.Remove(filepath.ToSlash(rel))
			}
		}
	}

	return g2.InstallEbuild(opts)
}
