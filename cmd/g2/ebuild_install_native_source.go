package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
)

// Native Git operations in private clones are independent of the other endpoint.
type installNativeSourceRun func(root string, args ...string) ([]byte, error)

func nativeInstallSourceRunner(env []string) installNativeSourceRun {
	// Repository-local variables must not redirect operations in the private
	// clone into the caller's checkout. Retain authentication/configuration.
	local := map[string]bool{
		"GIT_DIR": true, "GIT_COMMON_DIR": true, "GIT_WORK_TREE": true,
		"GIT_INDEX_FILE": true, "GIT_OBJECT_DIRECTORY": true,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES": true, "GIT_NAMESPACE": true,
		"GIT_SHALLOW_FILE": true, "GIT_QUARANTINE_PATH": true, "GIT_PREFIX": true,
		"GIT_GRAFT_FILE": true, "GIT_REPLACE_REF_BASE": true,
		"GIT_NO_REPLACE_OBJECTS": true, "GIT_TERMINAL_PROMPT": true,
		"GIT_LITERAL_PATHSPECS": true, "GIT_GLOB_PATHSPECS": true,
		"GIT_NOGLOB_PATHSPECS": true, "GIT_ICASE_PATHSPECS": true,
	}
	cleanEnv := make([]string, 0, len(env)+2)
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if !local[name] {
			cleanEnv = append(cleanEnv, entry)
		}
	}
	cleanEnv = append(cleanEnv, "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_LITERAL_PATHSPECS=1")
	return func(root string, args ...string) ([]byte, error) {
		// No checkout hooks are needed to read package files. No shell is
		// involved; native Git may use the caller's configured transport,
		// SSH agent and credential helpers.
		safeArgs := append([]string{"-c", "core.hooksPath=" + filepath.Join(root, ".git", "g2-disabled-hooks")}, args...)
		cmd := exec.Command("git", safeArgs...)
		cmd.Dir, cmd.Env = root, cleanEnv
		out, err := cmd.Output()
		if err != nil {
			// Git and credential-helper diagnostics may contain credentials.
			operation := args
			for len(operation) > 2 && operation[0] == "-c" {
				operation = operation[2:]
			}
			return nil, fmt.Errorf("native git %s failed: %w", operation[0], err)
		}
		return out, nil
	}
}

func checkoutNativeInstallSource(sourceURL, ref string, run installNativeSourceRun) (string, *installSourceSnapshot, func(), error) {
	root, err := os.MkdirTemp("", "g2-install-source-")
	if err != nil {
		return "", nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(root) }
	success := false
	defer func() {
		if !success {
			cleanup()
		}
	}()
	if _, err := run(root, "clone", "--no-checkout", "--no-local", "--no-recurse-submodules", "--tags", "--", sourceURL, root); err != nil {
		return "", nil, nil, err
	}
	hash, err := nativeInstallSourceRef(root, ref, run)
	if err != nil {
		return "", nil, nil, err
	}
	if _, err := run(root, "checkout", "--detach", hash, "--"); err != nil {
		return "", nil, nil, err
	}
	success = true
	return root, &installSourceSnapshot{URL: sourceURL, Commit: hash}, cleanup, nil
}

func nativeInstallSourceRef(root, ref string, run installNativeSourceRun) (string, error) {
	resolve := func(candidate string) (string, error) {
		out, err := run(root, "rev-parse", "--verify", "--end-of-options", candidate+"^{commit}")
		if err != nil {
			return "", err
		}
		hash := strings.TrimSpace(string(out))
		if !plumbing.IsHash(hash) {
			return "", fmt.Errorf("native git did not resolve a full source commit SHA")
		}
		return hash, nil
	}
	if ref == "" {
		return resolve("HEAD")
	}
	if plumbing.IsHash(ref) {
		// A full SHA must identify the commit itself, not an annotated tag.
		hash, err := resolve(ref)
		if err != nil {
			return "", err
		}
		if !strings.EqualFold(hash, ref) {
			return "", fmt.Errorf("source SHA does not identify a commit")
		}
		return hash, nil
	}
	candidates := installSourceRefCandidates(ref)
	var found string
	for _, candidate := range candidates {
		if err := candidate.Validate(); err != nil {
			return "", fmt.Errorf("invalid source reference %q", ref)
		}
		if _, err := run(root, "show-ref", "--verify", "--hash", string(candidate)); err != nil {
			continue
		}
		if found != "" {
			return "", fmt.Errorf("ambiguous source reference %q; use refs/heads/ or refs/tags/", ref)
		}
		var err error
		found, err = resolve(string(candidate))
		if err != nil {
			return "", err
		}
	}
	if found == "" {
		return "", fmt.Errorf("source reference %q was not found", ref)
	}
	return found, nil
}
