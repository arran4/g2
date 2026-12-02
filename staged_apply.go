package g2

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// MutationOp identifies a filesystem operation in a staged apply plan.
type MutationOp string

const (
	MutationWrite     MutationOp = "write"
	MutationDelete    MutationOp = "delete"
	MutationRemoveDir MutationOp = "remove_dir"
)

// PlannedMutation describes one bounded filesystem write or delete to execute during apply.
type PlannedMutation struct {
	Op                   MutationOp  `json:"op"`
	Path                 string      `json:"path"`
	RelPath              string      `json:"rel_path,omitempty"`
	Kind                 string      `json:"kind,omitempty"`
	Content              []byte      `json:"-"`
	Mode                 fs.FileMode `json:"-"`
	ExpectedPreSHA256    string      `json:"expected_pre_sha256,omitempty"`
	ExpectedMissing      bool        `json:"expected_missing,omitempty"`
	AllowMissingOnDelete bool        `json:"allow_missing_on_delete,omitempty"`
}

// MutationRecord captures the execution outcome of one PlannedMutation.
type MutationRecord struct {
	Op      MutationOp `json:"op"`
	Path    string     `json:"path"`
	RelPath string     `json:"rel_path,omitempty"`
	Kind    string     `json:"kind,omitempty"`
	Status  string     `json:"status"`
	Error   string     `json:"error,omitempty"`
}

// ApplyOptions configures bounded-root validation, dry-run mode, and injectable I/O hooks.
type ApplyOptions struct {
	AllowedRoots   []string
	DryRun         bool
	WriteFileFunc  func(path string, data []byte, perm fs.FileMode) error
	RemoveFileFunc func(path string) error
	RemoveDirFunc  func(path string) error
}

// ApplyReport accurately records all planned, completed, failed, and pending mutations.
// G2 never performs automatic multi-file rollback or Git mutations; Git is the recovery layer.
type ApplyReport struct {
	DryRun         bool             `json:"dry_run"`
	Completed      []MutationRecord `json:"completed,omitempty"`
	Failed         *MutationRecord  `json:"failed,omitempty"`
	Pending        []MutationRecord `json:"pending,omitempty"`
	Dirty          bool             `json:"dirty"`
	RecoveryAdvice string           `json:"recovery_advice,omitempty"`
}

// AtomicWriteFile writes data atomically to targetPath using a temporary file in the same
// directory followed by chmod, close, and rename.
func AtomicWriteFile(targetPath string, data []byte, perm fs.FileMode) error {
	if perm == 0 {
		perm = 0644
	}
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("creating parent directory %s: %w", dir, err)
	}
	tmpFile, err := os.CreateTemp(dir, "."+filepath.Base(targetPath)+".*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp file in %s: %w", dir, err)
	}
	tmpPath := tmpFile.Name()
	success := false
	defer func() {
		if !success {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmpFile.Chmod(perm); err != nil {
		return fmt.Errorf("chmod temp file %s: %w", tmpPath, err)
	}
	if _, err := tmpFile.Write(data); err != nil {
		return fmt.Errorf("writing temp file %s: %w", tmpPath, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("closing temp file %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return fmt.Errorf("renaming %s to %s: %w", tmpPath, targetPath, err)
	}
	success = true
	return nil
}

// resolvePathWithExistingAncestor resolves symlinks on the deepest existing ancestor of p
// and re-attaches remaining non-existent path components.
func resolvePathWithExistingAncestor(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolving absolute path %q: %w", p, err)
	}
	clean := filepath.Clean(abs)
	var suffix []string
	cur := clean
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("resolving symlinks for %q: %w", cur, err)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean, nil
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

func isWithinResolvedRoots(resolvedTarget string, resolvedRoots []string) bool {
	for _, root := range resolvedRoots {
		rel, err := filepath.Rel(root, resolvedTarget)
		if err != nil {
			continue
		}
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			return true
		}
	}
	return false
}

func validateMutationPath(targetPath string, resolvedRoots []string) (string, error) {
	if targetPath == "" || strings.ContainsRune(targetPath, '\x00') {
		return "", fmt.Errorf("invalid mutation target path %q", targetPath)
	}
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return "", fmt.Errorf("resolving path %q: %w", targetPath, err)
	}
	// Check if target itself is a symlink (even a dangling one) before resolving ancestor.
	if linfo, err := os.Lstat(absTarget); err == nil && linfo.Mode()&os.ModeSymlink != 0 {
		dest, err := os.Readlink(absTarget)
		if err != nil {
			return "", fmt.Errorf("reading symlink %q: %w", absTarget, err)
		}
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(filepath.Dir(absTarget), dest)
		}
		resolvedDest, err := resolvePathWithExistingAncestor(dest)
		if err != nil {
			return "", err
		}
		if !isWithinResolvedRoots(resolvedDest, resolvedRoots) {
			return "", fmt.Errorf("path %q symlink resolves to %q outside allowed roots", targetPath, resolvedDest)
		}
	}
	resolved, err := resolvePathWithExistingAncestor(absTarget)
	if err != nil {
		return "", err
	}
	if !isWithinResolvedRoots(resolved, resolvedRoots) {
		return "", fmt.Errorf("path %q (%q) is outside allowed roots", targetPath, resolved)
	}
	return absTarget, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func recordFromPlan(m PlannedMutation, status string, err error) MutationRecord {
	rec := MutationRecord{
		Op:      m.Op,
		Path:    m.Path,
		RelPath: m.RelPath,
		Kind:    m.Kind,
		Status:  status,
	}
	if err != nil {
		rec.Error = err.Error()
	}
	return rec
}

// ApplyStagedMutations validates all planned mutations against AllowedRoots and
// pre-state expectations before performing any write or delete. On failure mid-apply,
// it stops immediately without automatic rollback and reports completed, failed, and
// pending mutations so callers can rely on Git for manual recovery.
func ApplyStagedMutations(plan []PlannedMutation, opts ApplyOptions) (*ApplyReport, error) {
	report := &ApplyReport{
		DryRun: opts.DryRun,
	}
	if len(plan) == 0 {
		return report, nil
	}
	if len(opts.AllowedRoots) == 0 {
		return report, fmt.Errorf("apply staged mutations: at least one allowed root is required")
	}

	resolvedRoots := make([]string, 0, len(opts.AllowedRoots))
	for _, r := range opts.AllowedRoots {
		if r == "" {
			continue
		}
		rr, err := resolvePathWithExistingAncestor(r)
		if err != nil {
			return report, fmt.Errorf("resolving allowed root %q: %w", r, err)
		}
		resolvedRoots = append(resolvedRoots, rr)
	}
	if len(resolvedRoots) == 0 {
		return report, fmt.Errorf("apply staged mutations: no valid allowed roots")
	}

	// Preflight all mutations before touching destination disk.
	absPaths := make([]string, len(plan))
	for i, m := range plan {
		absPath, err := validateMutationPath(m.Path, resolvedRoots)
		if err != nil {
			return report, fmt.Errorf("preflight path check failed: %w", err)
		}
		absPaths[i] = absPath

		if m.ExpectedMissing {
			if _, statErr := os.Lstat(absPath); statErr == nil {
				return report, fmt.Errorf("preflight state check failed: %s already exists", m.Path)
			} else if !errors.Is(statErr, fs.ErrNotExist) {
				return report, fmt.Errorf("preflight state check failed for %s: %w", m.Path, statErr)
			}
		}
		if m.ExpectedPreSHA256 != "" {
			existing, readErr := os.ReadFile(absPath)
			if readErr != nil {
				return report, fmt.Errorf("preflight state check failed reading %s: %w", m.Path, readErr)
			}
			if got := sha256Hex(existing); !strings.EqualFold(got, m.ExpectedPreSHA256) {
				return report, fmt.Errorf("preflight stale-state check failed for %s: expected sha256 %s, got %s", m.Path, m.ExpectedPreSHA256, got)
			}
		}
	}

	if opts.DryRun {
		for _, m := range plan {
			report.Pending = append(report.Pending, recordFromPlan(m, "pending", nil))
		}
		return report, nil
	}

	writeFn := opts.WriteFileFunc
	if writeFn == nil {
		writeFn = AtomicWriteFile
	}
	removeFn := opts.RemoveFileFunc
	if removeFn == nil {
		removeFn = os.Remove
	}
	removeDirFn := opts.RemoveDirFunc
	if removeDirFn == nil {
		removeDirFn = os.RemoveAll
	}

	for i, m := range plan {
		var opErr error
		switch m.Op {
		case MutationWrite:
			opErr = writeFn(absPaths[i], m.Content, m.Mode)
		case MutationDelete:
			opErr = removeFn(absPaths[i])
			if opErr != nil && m.AllowMissingOnDelete && errors.Is(opErr, fs.ErrNotExist) {
				opErr = nil
			}
		case MutationRemoveDir:
			opErr = removeDirFn(absPaths[i])
		default:
			opErr = fmt.Errorf("unsupported mutation op %q", m.Op)
		}

		if opErr != nil {
			failedRec := recordFromPlan(m, "failed", opErr)
			report.Failed = &failedRec
			for _, rem := range plan[i+1:] {
				report.Pending = append(report.Pending, recordFromPlan(rem, "pending", nil))
			}
			report.Dirty = len(report.Completed) > 0
			if report.Dirty {
				report.RecoveryAdvice = "Partial changes were applied; no automatic rollback was performed. Inspect the repository with 'git status' and recover manually (e.g. 'git checkout' / 'git clean' for untracked files) before committing or publishing."
			} else {
				report.RecoveryAdvice = "Apply failed on the first mutation before destination state was modified."
			}
			return report, fmt.Errorf("%s %s: %w", m.Op, m.Path, opErr)
		}
		report.Completed = append(report.Completed, recordFromPlan(m, "completed", nil))
	}

	return report, nil
}
