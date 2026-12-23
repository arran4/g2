package g2

import (
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
)

// EclassSnapshot identifies an eclass evaluated by native Portage.
type EclassSnapshot struct {
	Repository string `json:"repository"`
	Revision   string `json:"revision"`
	Blob       string `json:"blob"`
	Name       string `json:"name"`
	MD5        string `json:"md5"`
	Portage    string `json:"portage"`
}

var testedEclassSnapshots = sync.OnceValues(func() ([]EclassSnapshot, error) {
	var snapshots []EclassSnapshot
	err := json.Unmarshal(eclassSnapshotData, &snapshots)
	return snapshots, err
})

// EclassHashComparison describes a checksum comparison, not cache verification.
// An empty Revision means the hash was calculated from available source bytes.
type EclassHashComparison struct {
	Name, Repository, Revision, Actual, Cached string
}

func (c EclassHashComparison) String() string {
	source := "configured source " + c.Repository
	if c.Revision != "" {
		source = "tested snapshot " + c.Repository + "@" + c.Revision
	}
	result := "match"
	if c.Actual != c.Cached {
		result = "mismatch"
	}
	return fmt.Sprintf("Eclass checksum %s (%s): %s (cached %s, reference %s)", result, source, c.Name, c.Cached, c.Actual)
}

// CompareUnavailableEclassHashes compares an existing skipped cache entry with
// available source bytes or, when a declared master has no source directory in
// this CI environment, the pinned tested checksum snapshot. It does not evaluate
// metadata, change files, or change the cache operation's skipped/error status.
// hostFS is rooted at the host filesystem, so an installed conventional master
// directory or system Portage configuration suppresses speculative fallback.
func (r *EclassResolver) CompareUnavailableEclassHashes(cacheFS fs.FS, cachePath string, hostFS fs.FS) ([]EclassHashComparison, error) {
	snapshots, err := EmbeddedEclassSnapshots()
	if err != nil {
		return nil, err
	}
	return r.compareUnavailableEclassHashes(cacheFS, cachePath, hostFS, snapshots)
}

// EmbeddedEclassSnapshots returns the checksums and provenance embedded in this build.
func EmbeddedEclassSnapshots() ([]EclassSnapshot, error) {
	snapshots, err := testedEclassSnapshots()
	return slices.Clone(snapshots), err
}

func (r *EclassResolver) compareUnavailableEclassHashes(cacheFS fs.FS, cachePath string, hostFS fs.FS, snapshots []EclassSnapshot) ([]EclassHashComparison, error) {
	if hostFS == nil || len(r.missingMasters) == 0 {
		return nil, nil
	}
	data, err := fs.ReadFile(cacheFS, cachePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading skipped cache entry %s: %w", cachePath, err)
	}
	// A real Portage configuration may point at nonstandard repo locations that
	// this CI invocation did not explicitly supply. Don't guess in that case.
	hasHostConfig, err := pathExists(hostFS, "etc/portage/repos.conf")
	if err != nil {
		return nil, err
	}
	var parts []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "_eclasses_="); ok {
			parts = strings.Fields(value)
			break
		}
	}
	if len(parts)%2 != 0 {
		return nil, fmt.Errorf("invalid _eclasses_ pairs in %s", cachePath)
	}
	var comparisons []EclassHashComparison
	for i := 0; i < len(parts); i += 2 {
		name, cached := parts[i], parts[i+1]
		if !fs.ValidPath(name) || strings.Contains(name, "/") || name == "." {
			return nil, fmt.Errorf("invalid eclass name in %s: %q", cachePath, name)
		}
		found := false
		for _, repo := range r.repos {
			content, err := fs.ReadFile(repo.FS, path.Join("eclass", name+".eclass"))
			if err == nil {
				actual := fmt.Sprintf("%x", md5.Sum(content))
				if actual != cached {
					comparisons = append(comparisons, EclassHashComparison{Name: name, Repository: repo.Name, Actual: actual, Cached: cached})
				}
				found = true
				break
			}
			if !errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("reading eclass %q from repository %q: %w", name, repo.Name, err)
			}
		}
		if found || hasHostConfig {
			continue
		}
		for _, snapshot := range snapshots {
			if snapshot.Name != name || !slices.Contains(r.missingMasters, snapshot.Repository) {
				continue
			}
			exists, err := pathExists(hostFS, path.Join("var/db/repos", snapshot.Repository, "eclass"))
			if err != nil {
				return nil, err
			}
			if !exists {
				comparisons = append(comparisons, EclassHashComparison{Name: name, Repository: snapshot.Repository, Revision: snapshot.Revision, Actual: snapshot.MD5, Cached: cached})
			}
		}
	}
	return comparisons, nil
}

func pathExists(fsys fs.FS, name string) (bool, error) {
	_, err := fs.Stat(fsys, name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking %s: %w", name, err)
	}
	return true, nil
}
