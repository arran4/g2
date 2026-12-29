package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"

	"github.com/arran4/g2"
)

var cachePackageSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+_.-]*$`)

// scopedCacheDir walks only exact named directories. In particular, an
// unreadable or symlinked package directory is not evidence of absence.
func scopedCacheDir(fsys fs.FS, dir string) ([]fs.DirEntry, error) {
	current := "."
	for _, part := range strings.Split(dir, "/") {
		entries, err := fs.ReadDir(fsys, current)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", current, err)
		}
		found := false
		for _, entry := range entries {
			if entry.Name() != part {
				continue
			}
			if !entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
				return nil, fmt.Errorf("refusing non-directory or symlink %s", path.Join(current, part))
			}
			found = true
			break
		}
		if !found {
			return nil, nil
		}
		current = path.Join(current, part)
	}
	entries, err := fs.ReadDir(fsys, current)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", current, err)
	}
	return entries, nil
}

type scopedCacheEntry struct {
	name  string
	class string
}

// planPackageCache does not parse ebuild contents or evaluate masters/eclasses.
// The exact version filename must be unambiguously absent to remove a cache
// entry; existing recipes are retained even if their metadata is unavailable.
func planPackageCache(fsys fs.FS, target string, includeLegacy bool) ([]scopedCacheEntry, error) {
	category, pkg, ok := strings.Cut(target, "/")
	if !ok || !cachePackageSegment.MatchString(category) || !cachePackageSegment.MatchString(pkg) {
		return nil, fmt.Errorf("invalid package scope %q (want category/package)", target)
	}
	if _, err := g2.ValidatePackageIdentity(category, pkg, pkg+"-1.ebuild"); err != nil {
		return nil, err
	}

	recipes, err := scopedCacheDir(fsys, target)
	if err != nil {
		return nil, err
	}
	existing := make(map[string]bool, len(recipes))
	for _, recipe := range recipes {
		existing[recipe.Name()] = true
		if vars, err := g2.ValidatePackageIdentity(category, pkg, recipe.Name()); err == nil {
			// G2's canonical cache version can normalize an ebuild filename
			// (for example an explicit -r0). Retain that cache too.
			existing[pkg+"-"+vars["PVR"]+".ebuild"] = true
		}
	}

	dirs := []string{g2.GetCacheDir(".", "md5-dict", category)}
	if includeLegacy {
		dirs = append(dirs, path.Join(g2.GetLegacyCacheDir(".", "md5-dict"), category))
	}
	var plan []scopedCacheEntry
	for _, dir := range dirs {
		entries, err := scopedCacheDir(fsys, dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasPrefix(name, pkg+"-") {
				continue
			}
			filename := name + ".ebuild"
			vars, err := g2.ValidatePackageIdentity(category, pkg, filename)
			if err != nil || name != pkg+"-"+vars["PVR"] {
				// A sibling may share a prefix; it is never a candidate.
				plan = append(plan, scopedCacheEntry{path.Join(dir, name), "preserve ambiguous or sibling"})
				continue
			}
			if existing[filename] {
				plan = append(plan, scopedCacheEntry{path.Join(dir, name), "retain recipe present"})
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return nil, fmt.Errorf("inspecting cache entry %s: %w", path.Join(dir, name), err)
			}
			if !info.Mode().IsRegular() {
				plan = append(plan, scopedCacheEntry{path.Join(dir, name), "preserve non-regular"})
				continue
			}
			plan = append(plan, scopedCacheEntry{path.Join(dir, name), "orphan"})
		}
	}
	return plan, nil
}

func cleanPackageCache(fsys fs.FS, remove func(string) error, out io.Writer, target string, dryRun, includeLegacy bool) error {
	plan, err := planPackageCache(fsys, target, includeLegacy)
	if err != nil {
		return err
	}
	count := 0
	for _, entry := range plan {
		if _, err := fmt.Fprintf(out, "%s: %s\n", entry.class, entry.name); err != nil {
			return err
		}
		if entry.class == "orphan" {
			count++
		}
	}
	if dryRun {
		_, err := fmt.Fprintf(out, "Dry run: %d orphan cache entries for %s; no files removed.\n", count, target)
		return err
	}
	// Complete classification before applying any removal. Recheck the plan
	// before applying it; this command is intended for a quiescent checkout.
	confirmed, err := planPackageCache(fsys, target, includeLegacy)
	if err != nil {
		return err
	}
	if len(confirmed) != len(plan) {
		return fmt.Errorf("cache inventory changed; retry after repository changes finish")
	}
	for i := range plan {
		if confirmed[i] != plan[i] {
			return fmt.Errorf("cache inventory changed; retry after repository changes finish")
		}
	}
	removed := 0
	for _, entry := range plan {
		if entry.class != "orphan" {
			continue
		}
		if err := remove(entry.name); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("cache inventory changed after %d removals: %w", removed, err)
			}
			return fmt.Errorf("removing %s after %d removals: %w", entry.name, removed, err)
		}
		removed++
	}
	_, err = fmt.Fprintf(out, "Cleaned %d orphan cache entries for %s.\n", removed, target)
	return err
}
