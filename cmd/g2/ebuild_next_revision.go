package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/arran4/g2"
)

// compareEbuilds compares two ebuild files ignoring comments and non-semantic whitespace
// while preserving Bash heredocs and quoted strings via g2.CompareEbuildContent.
func compareEbuilds(file1, file2 string) (bool, error) {
	b1, err := os.ReadFile(file1)
	if err != nil {
		return false, err
	}
	b2, err := os.ReadFile(file2)
	if err != nil {
		return false, err
	}
	return g2.CompareEbuildContent(b1, b2, g2.EbuildCompareOptions{IgnoreComments: true})
}

func sanitizeVersion(v string) string {
	for {
		changed := false
		for _, suffix := range []string{".ebuild", ".tmp", ".tbz2", ".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst"} {
			if before, ok := strings.CutSuffix(v, suffix); ok {
				v = before
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	atom := g2.ParsePackageAtom("=" + v)
	if atom.Version != "" {
		v = atom.Version
	}
	v = strings.TrimPrefix(v, "v")
	return v
}

func getNextRevision(dir, version string, inspectFile string) (string, int, error) {
	if _, err := os.ReadDir(dir); err != nil {
		return "", -1, fmt.Errorf("failed to read directory %s: %w", dir, err)
	}

	sanitized := sanitizeVersion(version)
	targetGV := g2.ParseGentooVersion(sanitized)
	var targetBase string
	if targetGV.IsValid {
		origRev := targetGV.Revision
		targetGV.Revision = 0
		targetBase = targetGV.String()
		targetGV.Revision = origRev
	} else {
		targetBase = sanitized
	}

	highestVer, highestFile, found, err := g2.FindHighestMatchingRevision(os.DirFS(dir), ".", "", targetBase)
	if err != nil {
		return "", -1, fmt.Errorf("finding highest matching revision in %s: %w", dir, err)
	}

	if !found {
		return targetBase, 0, nil
	}

	if inspectFile != "" {
		highestRevFile := filepath.Join(dir, highestFile)
		match, err := compareEbuilds(highestRevFile, inspectFile)
		if err != nil {
			return "", -1, fmt.Errorf("failed to compare ebuilds: %w", err)
		}
		if match {
			// They match. Output current highest and exit 1
			return highestVer, 1, nil
		}
	}

	nextGV := g2.ParseGentooVersion(highestVer)
	nextGV.IncrementRevision()
	return nextGV.String(), 0, nil
}

func (cfg *CmdEbuildArgConfig) cmdEbuildNextRevision(args []string) error {
	fs := flag.NewFlagSet("next-revision", flag.ExitOnError)
	inspect := fs.String("inspect", "", "File to compare against the highest existing revision. If contents match (ignoring comments and non-semantic formatting while preserving heredocs/strings), it outputs the current revision and exits 1.")

	if err := fs.Parse(args); err != nil {
		return err
	}

	if fs.NArg() != 2 {
		return fmt.Errorf("usage: g2 ebuild next-revision [--inspect <new_ebuild_file>] <ebuildDir> <version>")
	}

	dir := fs.Arg(0)
	version := fs.Arg(1)

	nextRev, exitCode, err := getNextRevision(dir, version, *inspect)
	if err != nil {
		return err
	}

	fmt.Println(nextRev)
	if exitCode == 0 {
		return nil
	}
	return &ExitError{Code: exitCode}
}
