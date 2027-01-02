package main

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
)

type lazyRepo struct {
	name, location string
	syncable, auto bool
}
type lazyMount struct{ target, source, identity string }
type lazyInventory struct {
	repos                     map[string]lazyRepo
	sets                      []string
	mounts                    map[string]lazyMount
	repoErr, setErr, mountErr error
}
type lazyDiscovery struct {
	query    func(string, ...string) (string, error)
	readDir  func(string) ([]fs.DirEntry, error)
	readFile func(string) ([]byte, error)
	useRead  func(string) ([]byte, error)
	mounts   func() (map[string]lazyMount, error)
}

// portageq repos_config / emits effective INI configuration, including
// location/sync-type/sync-uri/auto-sync. Never expose the raw URI (it may
// include credentials). The parser ignores unrelated values.
func lazyParseRepos(raw string) map[string]lazyRepo {
	out := map[string]lazyRepo{}
	section := ""
	values := map[string]string{}
	flush := func() {
		if section != "" && section != "DEFAULT" && maintenanceName.MatchString(section) {
			location := values["location"]
			if filepath.IsAbs(location) {
				out[section] = lazyRepo{name: section, location: filepath.Clean(location), syncable: values["sync-uri"] != "" && values["sync-type"] != "", auto: strings.EqualFold(values["auto-sync"], "true") || strings.EqualFold(values["auto-sync"], "yes")}
			}
		}
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			flush()
			section = strings.TrimSpace(line[1 : len(line)-1])
			values = map[string]string{}
			continue
		}
		if key, value, ok := strings.Cut(line, "="); ok {
			values[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	flush()
	return out
}
func lazyParseSets(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		name := strings.TrimPrefix(strings.TrimSpace(line), "@")
		if maintenanceName.MatchString(name) {
			target := "@" + name
			if !slices.Contains(out, target) {
				out = append(out, target)
			}
		}
	}
	slices.Sort(out)
	return out
}
func (d lazyDiscovery) inventory() lazyInventory {
	var h lazyInventory
	raw, err := d.query("portageq", "repos_config", "/")
	h.repoErr = err
	if err == nil {
		h.repos = lazyParseRepos(raw)
		if len(h.repos) == 0 {
			h.repoErr = errors.New("no effective repositories found")
		}
	}
	raw, err = d.query("emerge", "--list-sets")
	h.setErr = err
	if err == nil {
		h.sets = lazyParseSets(raw)
		if len(h.sets) == 0 {
			h.setErr = errors.New("no Portage sets found")
		}
	}
	h.mounts, h.mountErr = d.mounts()
	return h
}
func lazyMounts(fstab, mountinfo string) map[string]lazyMount {
	out := map[string]lazyMount{}
	targets := []string{"/boot", "/efi", "/boot/efi"}
	for _, target := range targets {
		out[target] = lazyMount{target: target}
	}
	for _, line := range strings.Split(fstab, "\n") {
		f := strings.Fields(strings.SplitN(line, "#", 2)[0])
		if len(f) < 4 {
			continue
		}
		if m, ok := out[f[1]]; ok {
			if m.source != "" {
				m.source = ""
				m.identity = "ambiguous"
			} else if m.identity != "ambiguous" {
				m.source = f[0]
			}
			out[m.target] = m
		}
	}
	for _, line := range strings.Split(mountinfo, "\n") {
		f := strings.Fields(line)
		if len(f) < 7 {
			continue
		}
		m, ok := out[f[4]]
		if !ok {
			continue
		}
		if m.identity != "" {
			m.identity = "ambiguous"
		} else {
			m.identity = strings.Join([]string{f[0], f[2], f[3], f[4]}, "|")
		}
		out[m.target] = m
	}
	return out
}

// Enumerate real on-disk atoms from the effective repository locations. The
// description is parsed from the metadata cache, never by sourcing an ebuild.
// A missing/unreadable cache does not make an otherwise valid atom disappear.
func (d lazyDiscovery) packages(h lazyInventory) ([]lazyCandidate, error) {
	if h.repoErr != nil {
		return nil, h.repoErr
	}
	names := make([]string, 0, len(h.repos))
	for name := range h.repos {
		names = append(names, name)
	}
	slices.Sort(names)
	found := map[string]lazyCandidate{}
	var bad []string
	for _, name := range names {
		repo := h.repos[name]
		cats, err := d.readDir(repo.location)
		if err != nil {
			bad = append(bad, name)
			continue
		}
		for _, cat := range cats {
			if !cat.IsDir() || !maintenanceName.MatchString(cat.Name()) {
				continue
			}
			dir := filepath.Join(repo.location, cat.Name())
			pkgs, err := d.readDir(dir)
			if err != nil {
				continue
			}
			for _, pkg := range pkgs {
				if !pkg.IsDir() {
					continue
				}
				atom := cat.Name() + "/" + pkg.Name()
				if !maintenanceAtom.MatchString(atom) {
					continue
				}
				entries, err := d.readDir(filepath.Join(dir, pkg.Name()))
				if err != nil {
					continue
				}
				for _, entry := range entries {
					if entry.IsDir() || !strings.HasPrefix(entry.Name(), pkg.Name()+"-") || !strings.HasSuffix(entry.Name(), ".ebuild") {
						continue
					}
					candidate := lazyCandidate{atom: atom}
					existing, exists := found[atom]
					if exists && existing.description != "" {
						break
					}
					cache := filepath.Join(repo.location, "metadata", "md5-cache", cat.Name(), strings.TrimSuffix(entry.Name(), ".ebuild"))
					if raw, err := d.readFile(cache); err == nil {
						for _, line := range strings.Split(string(raw), "\n") {
							if value, ok := strings.CutPrefix(line, "DESCRIPTION="); ok {
								candidate.description = cleanLazyText(value)
								break
							}
						}
					}
					found[atom] = candidate
					break
				}
			}
		}
	}
	out := make([]lazyCandidate, 0, len(found))
	for _, p := range found {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b lazyCandidate) int { return strings.Compare(a.atom, b.atom) })
	if len(bad) > 0 {
		return out, fmt.Errorf("could not read repositories: %s", strings.Join(bad, ", "))
	}
	if len(out) == 0 {
		return out, errors.New("no package atoms found in configured repositories")
	}
	return out, nil
}
func cleanLazyText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r >= 128 && r <= 159 {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
}
