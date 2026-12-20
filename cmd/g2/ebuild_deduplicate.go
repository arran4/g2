package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/arran4/g2"
)

func (cfg *CmdEbuildArgConfig) cmdEbuildDeduplicate(args []string) error {
	fsFlags := flag.NewFlagSet("deduplicate", flag.ExitOnError)
	dryRun := fsFlags.Bool("dry-run", false, "Plan deduplication without modifying files")
	format := fsFlags.String("format", "text", "Output format: text or json")
	modeStr := fsFlags.String("mode", string(g2.CacheModeCI), "Authority resolution mode: ci or strict")
	masters := fsFlags.String("master-repo", "", "Comma-separated master repository mappings: name=path")
	reposConf := fsFlags.String("repos-conf", "", "Path to Portage repos.conf used to resolve masters")
	usePortage := fsFlags.Bool("use-portage", false, "Use Portage (portageq) to resolve dynamic SRC_URI when needed")

	if err := fsFlags.Parse(args); err != nil {
		return fmt.Errorf("parsing flags: %w", err)
	}

	if *format != "text" && *format != "json" {
		return fmt.Errorf("invalid format %q (want text or json)", *format)
	}

	policy, err := cachePolicy(*modeStr, *masters, *reposConf)
	if err != nil {
		return err
	}
	var portageCtx g2.PortageContext
	if *usePortage {
		portageCtx = policy.PortageContext
	}

	targets := fsFlags.Args()
	if len(targets) == 0 {
		targets = []string{"."}
	}

	report, dedupErr := g2.DeduplicateEbuildsWithOptions(targets, g2.DeduplicateOptions{
		DryRun:         *dryRun,
		Mode:           policy.Mode,
		ExplicitRepos:  policy.ExplicitRepos,
		ReposConfPath:  policy.ReposConfPath,
		UsePortage:     *usePortage,
		PortageContext: portageCtx,
	})

	if *format == "json" && report != nil {
		b, mErr := json.MarshalIndent(report, "", "  ")
		if mErr != nil {
			return fmt.Errorf("marshaling deduplicate report: %w", mErr)
		}
		fmt.Println(string(b))
	} else if report != nil {
		var deferredCount int
		for _, pkg := range report.Packages {
			switch pkg.Status {
			case g2.DeduplicateChanged:
				verb := "Removed"
				if *dryRun {
					verb = "Would remove"
				}
				fmt.Printf("[%s] %s (%s %d ebuild(s))\n", pkg.Package, pkg.Status, verb, len(pkg.RemovedEbuilds))
				for _, f := range pkg.AffectedFiles {
					fmt.Printf(" - %s\n", f)
				}
			case g2.DeduplicateDeferred:
				deferredCount++
				fmt.Printf("[%s] deferred (%s): %s\n", pkg.Package, pkg.Reason, pkg.Message)
			case g2.DeduplicateError:
				fmt.Fprintf(os.Stderr, "[%s] error (%s): %s\n", pkg.Package, pkg.Reason, pkg.Error)
				if pkg.ApplyReport != nil && pkg.ApplyReport.Dirty {
					fmt.Fprintf(os.Stderr, "Partial mutations applied (%d completed, %d pending). %s\n",
						len(pkg.ApplyReport.Completed), len(pkg.ApplyReport.Pending), pkg.ApplyReport.RecoveryAdvice)
				}
			}
		}
		if len(report.RemovedFiles) == 0 && deferredCount == 0 && dedupErr == nil {
			fmt.Println("No duplicates found")
		} else if len(report.RemovedFiles) == 0 && deferredCount > 0 && dedupErr == nil {
			fmt.Printf("Deduplication completed with %d deferred package(s).\n", deferredCount)
		}
		if *dryRun && strings.TrimSpace(*format) == "text" {
			fmt.Println("Dry-run: no files were modified.")
		}
	}

	if dedupErr != nil {
		return fmt.Errorf("deduplicating ebuilds: %w", dedupErr)
	}
	return nil
}
