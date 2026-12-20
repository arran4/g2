package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing/fstest"

	"github.com/arran4/g2"
)

func (cfg *CmdEbuildArgConfig) cmdEbuildUpsert(args []string) error {
	fsFlags := flag.NewFlagSet("upsert", flag.ExitOnError)
	dirFlag := fsFlags.String("dir", "", "Directory of the ebuilds")
	pkgFlag := fsFlags.String("package", "", "Package name")
	verFlag := fsFlags.String("version", "", "Base version")
	ignoreComments := fsFlags.Bool("ignore-comments", false, "Ignore comments when comparing")
	overwrite := fsFlags.Bool("overwrite", false, "Explicitly overwrite existing highest revision in place")
	overwriteIfInvalid := fsFlags.Bool("overwrite-if-invalid", false, "Overwrite existing highest revision in place only if its Bash syntax is demonstrably invalid")

	if err := fsFlags.Parse(args); err != nil {
		return err
	}

	policy, err := g2.ParseOverwritePolicy(*overwrite, *overwriteIfInvalid)
	if err != nil {
		return err
	}

	var newVersionOrBumpType string
	var inputContent []byte
	filename := "-"

	if fsFlags.NArg() > 0 {
		if fsFlags.NArg() >= 2 {
			newVersionOrBumpType = fsFlags.Arg(0)
			filename = fsFlags.Arg(1)
		} else if fsFlags.NArg() == 1 {
			filename = fsFlags.Arg(0)
		}
	}
	var readErr error
	if filename == "-" {
		inputContent, readErr = io.ReadAll(os.Stdin)
	} else {
		inputContent, readErr = os.ReadFile(filename)
	}
	if readErr != nil {
		return fmt.Errorf("failed to read input: %w", readErr)
	}

	var versionToUse string
	if *verFlag != "" {
		versionToUse = *verFlag
	} else {
		parsedVars := g2.ParseEbuildVariablesFromReader(bytes.NewReader(inputContent))
		if parsedVars != nil && parsedVars["PV"] != "" {
			versionToUse = parsedVars["PV"]
		}
	}

	if *dirFlag == "" || *pkgFlag == "" || versionToUse == "" {
		return fmt.Errorf("usage: g2 ebuild upsert --dir <ebuildDir> --package <pkgName> [--version <version>] [--ignore-comments] [--overwrite] [--overwrite-if-invalid] [new version|version bump type] [filename|-]")
	}

	var explicitVersion string
	if newVersionOrBumpType != "" && !isBumpType(newVersionOrBumpType) {
		explicitVersion = newVersionOrBumpType
	}

	var dirFS fs.FS
	if _, statErr := os.Stat(*dirFlag); statErr != nil {
		if !os.IsNotExist(statErr) {
			return fmt.Errorf("failed to stat directory %s: %w", *dirFlag, statErr)
		}
		dirFS = fstest.MapFS{}
	} else {
		dirFS = os.DirFS(*dirFlag)
	}

	decision, err := g2.SelectEbuildRevision(g2.SelectEbuildRevisionRequest{
		FS:              dirFS,
		PkgDir:          ".",
		PackageName:     *pkgFlag,
		BaseVersion:     versionToUse,
		OverwritePolicy: policy,
		CompareOptions: g2.EbuildCompareOptions{
			IgnoreComments: *ignoreComments,
		},
		CandidateContent: inputContent,
		ExplicitVersion:  explicitVersion,
	})
	if err != nil {
		return fmt.Errorf("selecting ebuild revision: %w", err)
	}

	targetFile := filepath.Join(*dirFlag, decision.TargetFilename)
	if decision.Action == g2.RevisionActionUnchanged {
		fmt.Println(targetFile)
		return nil
	}

	if err := os.MkdirAll(*dirFlag, 0755); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", *dirFlag, err)
	}

	if err := os.WriteFile(targetFile, inputContent, 0644); err != nil {
		return fmt.Errorf("failed to write ebuild file %s: %w", targetFile, err)
	}

	fmt.Println(targetFile)
	return nil
}

func isBumpType(s string) bool {
	return s == "major" || s == "minor" || s == "patch" || s == "revision"
}
