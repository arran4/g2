package profiles

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/arran4/g2"
	"github.com/arran4/g2/lints"
)

var ruleEuseLocalDescCompatibility = lints.RuleMetadata{
	ID: "EuseLocalDescCompatibility", Title: "Gentoolkit euse local flag discovery",
	Description: "Gentoolkit euse can skip valid local USE descriptions when use.desc is absent or empty. This is a compatibility advisory, not a repository format violation.",
	References:  []lints.RuleReference{{URL: "https://github.com/gentoo/gentoolkit/blob/master/bin/euse", Label: "Gentoolkit euse get_useflaglist"}},
	Severity:    lints.SeverityNotice, Source: lints.SourceG2, Tags: []string{"profiles", "site-quality", "use"},
}

func init() {
	lints.RegisterRuleMetadata(ruleEuseLocalDescCompatibility)
	lints.RegisterRepoLintRule(&EuseLocalDescLintRule{})
}

type EuseLocalDescLintRule struct{}

func (*EuseLocalDescLintRule) LintRepo(repoDir string, site *g2.SiteData) []lints.LintResult {
	if ctx := lints.GetRepoContext(repoDir); ctx != nil && ctx.FS != nil {
		f, err := fs.Sub(ctx.FS, filepath.ToSlash(ctx.RepoDirInFS))
		if err != nil {
			return nil
		}
		return euseLocalDescCompatibility(f)
	}
	return euseLocalDescCompatibility(os.DirFS(repoDir))
}
func euseLocalDescCompatibility(f fs.FS) []lints.LintResult {
	local, err := fs.ReadFile(f, "profiles/use.local.desc")
	if err != nil {
		return nil
	}
	parsed, err := g2.ParseUseLocalDesc(bytes.NewReader(local))
	if err != nil || len(parsed.Flags) == 0 {
		return nil
	}
	global, err := fs.ReadFile(f, "profiles/use.desc")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	// euse checks file size, not whether it contains actual flags.
	if len(global) > 0 {
		return nil
	}
	return []lints.LintResult{{RuleMetadata: ruleEuseLocalDescCompatibility, File: "profiles/use.desc", Message: "[Notice] Gentoolkit euse may skip profiles/use.local.desc because profiles/use.desc is missing or empty. A nonempty comment-only use.desc can preserve local-only flag discovery; do not invent global flags. Portage can recognize local IUSE independently."}}
}
