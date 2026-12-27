package ebuild

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/arran4/g2"
	"github.com/arran4/g2/lints"
)

var ruleOrphanedManifest = lints.RuleMetadata{
	ID:          "OrphanedManifest",
	Title:       "Orphaned Manifest files and lines",
	Description: "Checks for files that are listed in the Manifest but not used by any ebuild, or not present in the package directory.",
	Severity:    lints.SeverityError,
	Source:      lints.SourceG2,
	Tags:        []string{"ebuild", "manifest"},
}

func init() {
	lints.RegisterRuleMetadata(ruleOrphanedManifest)
	lints.RegisterLintRule(&OrphanedManifestLintRule{})
}

type OrphanedManifestLintRule struct{}

func (r *OrphanedManifestLintRule) Lint(repoDir string, pkg *g2.PackageData) []lints.LintResult {
	return r.LintWithQA(repoDir, pkg, nil)
}

func (r *OrphanedManifestLintRule) LintWithQA(repoDir string, pkg *g2.PackageData, qa *g2.QAPolicy) []lints.LintResult {
	var results []lints.LintResult

	if pkg.Manifest == nil || len(pkg.Manifest.Entries) == 0 {
		return results
	}

	usedFiles := make(map[string]bool)
	for name := range pkg.RetainedDistOwnership.Files {
		usedFiles[name] = true
	}
	parseFailed := pkg.RetainedDistOwnership.Uncertain

	if len(pkg.Versions) > 0 {
		for _, ver := range pkg.Versions {
			if ver.Ebuild != nil {
				// An unresolved SRC_URI (including eclass-generated distfiles such
				// as CARGO_CRATE_URIS) means the set of source files is incomplete.
				// Do not assert that a Manifest DIST entry is orphaned.
				if ver.Ebuild.SrcUriUncertain {
					parseFailed = true
				}
				for _, uri := range ver.Ebuild.SrcUri {
					if uri.Filename != "" {
						usedFiles[uri.Filename] = true
					} else if uri.URL != "" {
						usedFiles[filepath.Base(uri.URL)] = true
					}
				}
			}
		}
	} else if ctx := lints.GetRepoContext(repoDir); ctx != nil && ctx.FS != nil {
		pkgDir := filepath.ToSlash(filepath.Join(ctx.RepoDirInFS, pkg.Category, pkg.Name))
		if entries, err := fs.ReadDir(ctx.FS, pkgDir); err == nil {
			for _, entry := range entries {
				if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".ebuild") {
					parsedEbuild, err := g2.ParseEbuild(ctx.FS, filepath.ToSlash(filepath.Join(pkgDir, entry.Name())), g2.ParseFull)
					if err == nil {
						if parsedEbuild.SrcUriUncertain {
							parseFailed = true
						}
						for _, uri := range parsedEbuild.SrcUri {
							usedFiles[uri.Filename] = true
						}
					} else {
						parseFailed = true
					}
				}
			}
		}
	} else {
		pkgDir := filepath.Join(repoDir, pkg.Category, pkg.Name)
		entries, err := os.ReadDir(pkgDir)
		if err == nil {
			for _, entry := range entries {
				if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".ebuild") {
					parsedEbuild, err := g2.ParseEbuild(os.DirFS(pkgDir), entry.Name(), g2.ParseFull)
					if err == nil {
						if parsedEbuild.SrcUriUncertain {
							parseFailed = true
						}
						for _, uri := range parsedEbuild.SrcUri {
							usedFiles[uri.Filename] = true
						}
					} else {
						parseFailed = true
					}
				}
			}
		}
	}

	for _, entry := range pkg.Manifest.Entries {
		switch entry.Type {
		case "DIST":
			if !parseFailed && !usedFiles[entry.Filename] {
				res := lints.LintResult{
					RuleMetadata: ruleOrphanedManifest,
					Message:      fmt.Sprintf("[%s] Manifest entry for unused DIST file '%s'", ruleOrphanedManifest.Severity, entry.Filename),
					Package:      pkg.Category + "/" + pkg.Name,
				}
				results = append(results, res)
			}
		}
	}

	return results
}
