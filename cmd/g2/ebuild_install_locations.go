package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/arran4/g2"
)

type installLocation struct {
	Path       string
	File       bool
	Repository bool
}

type installLocations struct {
	reposConf   string
	noDiscovery bool
}

func hasDirectoryComponent(value string) bool {
	return strings.ContainsAny(value, "/\\") || value == "." || value == ".."
}

// resolve distinguishes explicitly typed locations from bare local paths and configured repository names.
func (l installLocations) resolve(value string, source, legacy bool) (installLocation, error) {
	kind, name := "", value
	configuredRepo := false
	for _, prefix := range []string{"file:", "dir:", "repo:", "git:"} {
		if after, ok := strings.CutPrefix(value, prefix); ok {
			kind, name = strings.TrimSuffix(prefix, ":"), after
			break
		}
	}
	if name == "" {
		return installLocation{}, fmt.Errorf("empty install location %q", value)
	}
	if kind == "git" || strings.Contains(name, "://") || strings.HasPrefix(name, "git@") {
		return installLocation{}, fmt.Errorf("remote Git install location %q is not supported by local apply yet", value)
	}
	if kind == "" && strings.Contains(name, ":") && filepath.VolumeName(name) == "" {
		return installLocation{}, fmt.Errorf("unknown install location selector %q", value)
	}
	if kind == "file" && !source {
		return installLocation{}, fmt.Errorf("destination must be a directory or repository, not %q", value)
	}
	if kind == "repo" || (kind == "" && !hasDirectoryComponent(name) && !strings.HasSuffix(name, ".ebuild")) {
		conf := l.reposConf
		if conf == "" && !l.noDiscovery {
			conf = "/etc/portage/repos.conf"
		}
		if conf != "" {
			repo, err := g2.ResolveRepo(name, conf)
			if err == nil {
				if repo.Location == "" || !filepath.IsAbs(repo.Location) {
					return installLocation{}, fmt.Errorf("repository %q has no absolute location", name)
				}
				if _, err := os.Lstat(name); kind == "" && err == nil {
					return installLocation{}, fmt.Errorf("ambiguous location %q: use repo:%s or dir:./%s", name, name, name)
				} else if kind == "" && !errors.Is(err, fs.ErrNotExist) {
					return installLocation{}, err
				}
				name, kind = repo.Location, "dir"
				configuredRepo = true
				// A configured repository must be present, even for a destination.
				if info, err := os.Stat(name); err != nil {
					return installLocation{}, err
				} else if !info.IsDir() {
					return installLocation{}, fmt.Errorf("repository %q is not a directory", name)
				}
			} else if kind == "repo" || !errors.Is(err, g2.ErrRepoNotFound) {
				return installLocation{}, err
			}
		} else if kind == "repo" {
			return installLocation{}, fmt.Errorf("repo: selector requires --repos-conf when discovery is disabled")
		}
	}
	info, err := os.Lstat(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && !source && (legacy || kind == "dir" || hasDirectoryComponent(name)) {
			return installLocation{Path: name}, nil
		}
		return installLocation{}, fmt.Errorf("resolving install location %q: %w", value, err)
	}
	if info.IsDir() && kind != "file" {
		return installLocation{Path: name, Repository: configuredRepo}, nil
	}
	if source && kind != "dir" && kind != "repo" && info.Mode().IsRegular() && strings.HasSuffix(name, ".ebuild") {
		return installLocation{Path: name, File: true}, nil
	}
	return installLocation{}, fmt.Errorf("invalid install location %q (expected %s)", value, map[bool]string{true: "regular ebuild file or directory", false: "directory"}[source])
}

func readRegularInstallFile(name string) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	return os.ReadFile(name)
}

func readInstallSidecar(explicit, candidate, basename string) (string, []byte, error) {
	name := explicit
	if name == "" {
		if !hasDirectoryComponent(candidate) {
			return "", nil, nil
		}
		name = filepath.Join(filepath.Dir(candidate), basename)
	}
	content, err := readRegularInstallFile(name)
	if errors.Is(err, fs.ErrNotExist) && explicit == "" {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("reading %s: %w", name, err)
	}
	return name, content, nil
}

// selectLocalDirectoryInstallCandidate interprets a configured repository as a
// repository root. An ordinary directory containing ebuilds is a package
// directory; infer its category/name from the path and use the same version
// selector and safety checks as repository imports.
func selectLocalDirectoryInstallCandidate(source installLocation, args []string, includeLive bool) (root, candidate, atom string, err error) {
	root, err = filepath.Abs(source.Path)
	if err != nil {
		return "", "", "", err
	}
	var inferred string
	if !source.Repository {
		entries, err := os.ReadDir(root)
		if err != nil {
			return "", "", "", err
		}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".ebuild") && !entry.IsDir() {
				category, name := filepath.Base(filepath.Dir(root)), filepath.Base(root)
				inferred = category + "/" + name
				if _, err := g2.ValidatePackageIdentity(category, name, name+"-1.ebuild"); err != nil {
					return "", "", "", fmt.Errorf("invalid source package directory %q: %w", source.Path, err)
				}
				root = filepath.Dir(filepath.Dir(root))
				break
			}
		}
	}
	if inferred == "" {
		if len(args) != 1 {
			return "", "", "", fmt.Errorf("repository source requires exactly one positional package atom (or use the package directory directly)")
		}
		inferred = args[0]
	} else {
		switch len(args) {
		case 0:
		case 1:
			requested := g2.ParsePackageAtom(args[0])
			if requested.Category+"/"+requested.Name != inferred {
				return "", "", "", fmt.Errorf("source package directory is %s, not %q", inferred, args[0])
			}
			inferred = args[0]
		default:
			return "", "", "", fmt.Errorf("package directory source accepts at most one positional package atom")
		}
	}
	candidate, atom, err = selectLocalInstallCandidate(root, inferred, includeLive)
	return root, candidate, atom, err
}

// selectLocalInstallCandidate picks exactly one matching version. Default excludes common
// live versions (PV=9999); an exact atom can deliberately select one.
func selectLocalInstallCandidate(root, raw string, includeLive bool) (string, string, error) {
	a := g2.ParsePackageAtom(raw)
	if a.Slot != "" || a.Repo != "" || a.UseFlags != "" || a.String() != raw {
		return "", "", fmt.Errorf("unsupported source atom %q", raw)
	}
	// Validate the package segments before joining from untrusted CLI data.
	if _, err := g2.ValidatePackageIdentity(a.Category, a.Name, a.Name+"-1.ebuild"); err != nil || a.Category == "" {
		return "", "", fmt.Errorf("invalid source package atom %q", raw)
	}
	if _, err := g2.MatchMaskAtom(raw, g2.MaskCandidate{Category: a.Category, Package: a.Name, Version: "1"}); err != nil {
		return "", "", err
	}
	pkgDir := filepath.Join(root, a.Category, a.Name)
	// The source directory is explicit; do not traverse symlinked category or package paths.
	for _, name := range []string{filepath.Join(root, a.Category), pkgDir} {
		info, err := os.Lstat(name)
		if err != nil || !info.IsDir() {
			return "", "", fmt.Errorf("source package directory %s is not a regular directory", name)
		}
	}
	entries, err := os.ReadDir(pkgDir)
	if err != nil {
		return "", "", err
	}
	best, chosen := "", ""
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".ebuild") {
			continue
		}
		vars, err := g2.ValidatePackageIdentity(a.Category, a.Name, entry.Name())
		if err != nil {
			return "", "", err
		}
		if vars["PV"] == "9999" && !includeLive && a.Operator != "=" {
			continue
		}
		matches, err := g2.MatchMaskAtom(raw, g2.MaskCandidate{Category: a.Category, Package: a.Name, Version: vars["PVR"]})
		if err != nil {
			return "", "", err
		}
		if matches && (chosen == "" || g2.CompareVersions(vars["PVR"], best) > 0) {
			chosen, best = entry.Name(), vars["PVR"]
		}
	}
	if chosen == "" {
		return "", "", fmt.Errorf("no matching ebuild in source repository for %s", raw)
	}
	return filepath.Join(pkgDir, chosen), a.Category + "/" + a.Name, nil
}

type installFileFlags []string

func (f *installFileFlags) String() string         { return strings.Join(*f, ",") }
func (f *installFileFlags) Set(value string) error { *f = append(*f, value); return nil }

func readInstallAuxFiles(values []string, packageDir string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	add := func(src, target string) error {
		if _, exists := files[target]; exists {
			return fmt.Errorf("duplicate AUX target %q", target)
		}
		b, err := readRegularInstallFile(src)
		if err != nil {
			return err
		}
		files[target] = b
		return nil
	}
	if packageDir != "" {
		root := filepath.Join(packageDir, "files")
		if info, err := os.Lstat(root); err == nil {
			if !info.IsDir() {
				return nil, fmt.Errorf("source AUX path %s is not a regular directory", root)
			}
			if err := filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, err := filepath.Rel(root, name)
				if err != nil {
					return err
				}
				return add(name, filepath.ToSlash(rel))
			}); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	for _, value := range values {
		src, target, explicit := strings.Cut(value, "=")
		if !explicit {
			target = filepath.Base(src)
		}
		if err := add(src, target); err != nil {
			return nil, err
		}
	}
	return files, nil
}
