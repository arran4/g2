package ebuild

import (
	"fmt"
	"strings"

	"github.com/arran4/g2"
	"github.com/arran4/g2/lints"
	"mvdan.cc/sh/v3/syntax"
)

var ruleRawImageInstall = lints.RuleMetadata{
	ID:          "RawImageInstall",
	Title:       "Raw filesystem operations on the install image",
	Description: "Prefer native EAPI installation helpers for explicit D or ED destinations in src_install. Advisory only: skips clear intra-image moves and hard links; special image transformations can be legitimate.",
	References:  []lints.RuleReference{{URL: "https://devmanual.gentoo.org/function-reference/install-functions/", Label: "Gentoo Devmanual"}},
	Severity:    lints.SeverityNotice, Source: lints.SourceG2, Tags: []string{"ebuild", "filesystem", "installation"},
}

func init() {
	lints.RegisterRuleMetadata(ruleRawImageInstall)
	lints.RegisterLintRule(&RawImageInstallLintRule{})
}

type RawImageInstallLintRule struct{}

func literalInstallWord(w *syntax.Word) string {
	if len(w.Parts) == 1 {
		switch p := w.Parts[0].(type) {
		case *syntax.Lit:
			return p.Value
		case *syntax.SglQuoted:
			return p.Value
		}
	}
	return ""
}

// Recognize only a leading, actual shell expansion. Never search strings or
// infer what an arbitrary variable (or a relative current directory) means.
func imageInstallPath(w *syntax.Word) bool {
	if len(w.Parts) == 0 {
		return false
	}
	parts := w.Parts
	if q, ok := parts[0].(*syntax.DblQuoted); ok {
		parts = q.Parts
	}
	if len(parts) == 0 {
		return false
	}
	p, ok := parts[0].(*syntax.ParamExp)
	if !ok || p.Param == nil || (p.Param.Value != "D" && p.Param.Value != "ED") {
		return false
	}
	return p.Exp == nil && p.Repl == nil && p.Slice == nil && p.Index == nil && !p.Length && !p.Excl
}

// Already-installed files can legitimately be renamed or moved in the image.
// Only suppress a move when all syntactic file operands are image-root paths.
func intraImageMove(args []*syntax.Word) bool {
	var operands []*syntax.Word
	options, targetDirectory := true, false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		v := literalInstallWord(arg)
		if options {
			switch v {
			case "--":
				options = false
				continue
			case "-t", "--target-directory":
				i++
				if i >= len(args) || !imageInstallPath(args[i]) {
					return false
				}
				targetDirectory = true
				continue
			case "-S", "--suffix":
				i++
				if i >= len(args) {
					return false
				}
				continue
			case "--backup", "--force", "--interactive", "--no-clobber", "--no-target-directory", "--strip-trailing-slashes", "--update", "--verbose":
				continue
			}
			if strings.HasPrefix(v, "--backup=") || strings.HasPrefix(v, "--suffix=") || strings.HasPrefix(v, "--update=") {
				continue
			}
			if strings.HasPrefix(v, "-") && len(v) > 1 {
				// Unknown options might consume an operand. Keep the advisory rather
				// than assuming that an image prefix identifies every source.
				if strings.ContainsFunc(v[1:], func(r rune) bool { return !strings.ContainsRune("bfinuvT", r) }) {
					return false
				}
				continue
			}
		}
		if !imageInstallPath(arg) {
			return false
		}
		operands = append(operands, arg)
	}
	if targetDirectory {
		return len(operands) > 0
	}
	if len(operands) > 1 {
		return true
	}
	if len(operands) == 1 {
		// SplitBraces changes the word; leave the cached AST untouched.
		w := *operands[0]
		return syntax.SplitBraces(&w)
	}
	return false
}

// Recognize literal short options, including grouped flags, without treating
// option values (e.g. install -m755) as further flags.
func rawInstallFlag(args []*syntax.Word, short byte, long, valueOptions string) bool {
	for i := 0; i < len(args); i++ {
		v := literalInstallWord(args[i])
		if v == "--" {
			return false
		}
		if v == long {
			return true
		}
		switch v {
		case "--target-directory", "--suffix", "--mode", "--owner", "--group":
			i++
			continue
		}
		if len(v) <= 1 || v[0] != '-' || v[1] == '-' {
			continue
		}
		for j := 1; j < len(v); j++ {
			if v[j] == short {
				return true
			}
			if strings.ContainsRune(valueOptions, rune(v[j])) {
				if j+1 == len(v) {
					i++
				}
				break
			}
		}
	}
	return false
}

func rawInstallDestination(c *syntax.CallExpr) (*syntax.Word, string) {
	if len(c.Args) < 2 {
		return nil, ""
	}
	name := literalInstallWord(c.Args[0])
	switch name {
	case "mkdir", "chmod", "chown", "chgrp":
		helper := "dodir"
		if name == "chmod" {
			helper = "fperms"
		}
		if name == "chown" || name == "chgrp" {
			helper = "fowners"
		}
		for _, arg := range c.Args[1:] {
			if imageInstallPath(arg) {
				return arg, helper
			}
		}
	case "cp", "mv", "install", "ln":
		helper := "insinto/doins or exeinto/doexe"
		if name == "mv" {
			if intraImageMove(c.Args[1:]) {
				return nil, ""
			}
			helper = "doins/doexe with staging outside the image"
		}
		if name == "ln" {
			// Hard links are not interchangeable with symbolic links.
			if !rawInstallFlag(c.Args[1:], 's', "--symbolic", "tS") {
				return nil, ""
			}
			helper = "dosym"
		}
		if name == "install" && rawInstallFlag(c.Args[1:], 'd', "--directory", "mogtS") {
			for _, arg := range c.Args[1:] {
				if imageInstallPath(arg) {
					return arg, "dodir (with diropts for custom modes)"
				}
			}
			return nil, ""
		}
		// Explicit target directory (-t) overrides the last positional operand.
		for i, arg := range c.Args[1:] {
			v := literalInstallWord(arg)
			if v == "-t" || v == "--target-directory" {
				j := i + 2
				if j < len(c.Args) && imageInstallPath(c.Args[j]) {
					return c.Args[j], helper
				}
				return nil, ""
			}
			if strings.HasPrefix(v, "--target-directory=") || strings.HasPrefix(v, "-t") {
				return nil, ""
			}
		}
		dest := c.Args[len(c.Args)-1]
		if imageInstallPath(dest) {
			return dest, helper
		}
	}
	return nil, ""
}
func (r *RawImageInstallLintRule) Lint(repoDir string, pkg *g2.PackageData) []lints.LintResult {
	return r.LintWithQA(repoDir, pkg, nil)
}
func (r *RawImageInstallLintRule) LintWithQA(repoDir string, pkg *g2.PackageData, qa *g2.QAPolicy) []lints.LintResult {
	rule := ruleRawImageInstall
	if qa != nil {
		switch qa.Policies[rule.ID] {
		case "ignore":
			return nil
		case "warning":
			rule.Severity = lints.SeverityWarning
		case "error":
			rule.Severity = lints.SeverityError
		}
	}
	var results []lints.LintResult
	for _, ver := range pkg.Versions {
		if ver.Ebuild == nil {
			continue
		}
		f, err := ver.Ebuild.ParsedSyntax()
		if err != nil || f == nil {
			continue
		}
		funcs := map[string]*syntax.FuncDecl{}
		syntax.Walk(f, func(n syntax.Node) bool {
			if fn, ok := n.(*syntax.FuncDecl); ok {
				funcs[fn.Name.Value] = fn
				return false
			}
			return true
		})
		seen := map[string]bool{}
		var visit func(string)
		visit = func(name string) {
			if seen[name] || funcs[name] == nil {
				return
			}
			seen[name] = true
			syntax.Walk(funcs[name].Body, func(n syntax.Node) bool {
				switch c := n.(type) {
				case *syntax.FuncDecl, *syntax.CmdSubst, *syntax.ProcSubst:
					return false
				case *syntax.CallExpr:
					if len(c.Args) == 0 {
						return true
					}
					called := literalInstallWord(c.Args[0])
					if fn := funcs[called]; fn != nil {
						if !strings.HasPrefix(called, "src_") && !strings.HasPrefix(called, "pkg_") {
							visit(called)
						}
						return false
					}
					dest, helper := rawInstallDestination(c)
					if dest != nil {
						var w strings.Builder
						if syntax.NewPrinter().Print(&w, dest) != nil {
							return false
						}
						results = append(results, lints.LintResult{RuleMetadata: rule, Package: pkg.Category + "/" + pkg.Name, File: ver.Ebuild.Path, Line: int(c.Pos().Line()), Message: fmt.Sprintf("[%s] %s in src_install (%s) targets %s; prefer %s where applicable (review special image transformations).", rule.Severity, called, name, w.String(), helper)})
					}
					return false
				}
				return true
			})
		}
		visit("src_install")
	}
	return results
}
