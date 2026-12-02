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

	_ "github.com/arran4/g2/lints/ebuild"
)

func (cfg *CmdEbuildArgConfig) cmdEbuildInstall(args []string) error {
	fsFlags := flag.NewFlagSet("install", flag.ExitOnError)
	repoFlag := fsFlags.String("repo", ".", "Target repository name or directory")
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

	targets := fsFlags.Args()
	if len(targets) == 0 {
		return fmt.Errorf("usage: g2 ebuild install [flags] <ebuild file | - <ebuild filename>>")
	}

	var suppliedManifestContent []byte
	if *manifestFlag != "" {
		b, err := os.ReadFile(*manifestFlag)
		if err != nil {
			return fmt.Errorf("reading --manifest %s: %w", *manifestFlag, err)
		}
		suppliedManifestContent = b
	}

	var suppliedMetadataContent []byte
	if *metadataFlag != "" {
		b, err := os.ReadFile(*metadataFlag)
		if err != nil {
			return fmt.Errorf("reading --metadata %s: %w", *metadataFlag, err)
		}
		suppliedMetadataContent = b
	}

	wfs := NewOSFS("")
	opts := g2.InstallEbuildOptions{
		RepoDir:                 *repoFlag,
		Category:                *categoryFlag,
		Atom:                    *atomFlag,
		SuppliedManifestPath:    *manifestFlag,
		SuppliedManifestContent: suppliedManifestContent,
		SuppliedMetadataPath:    *metadataFlag,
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

	res, installErr := cfg.installEbuildWithFS(wfs, targets, os.Stdin, opts)

	if *formatFlag == "json" && res != nil {
		out, mErr := json.MarshalIndent(res, "", "  ")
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
	return func(repoDir, category, pkgName, pvr string, eb *g2.Ebuild, manifest *g2.Manifest, metadata *g2.PkgMetadata) ([]g2.InstallLintFinding, error) {
		pv := pvr
		if eb != nil && eb.Vars != nil && eb.Vars["PV"] != "" {
			pv = eb.Vars["PV"]
		}
		pkgData := g2.PackageData{
			Name:     pkgName,
			Category: category,
			Manifest: manifest,
			Metadata: metadata,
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
		b, err := os.ReadFile(target)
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
