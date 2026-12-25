package g2

import (
	"errors"
	"fmt"
)

// ErrCacheEvaluationUnavailable indicates that CI could not authoritatively evaluate a package.
// No cache entries for that package have been written.
var ErrCacheEvaluationUnavailable = errors.New("authoritative evaluation unavailable")

// ErrMasterUnavailable denotes a master not found by optional local discovery.
var ErrMasterUnavailable = errors.New("master repository unavailable")

type CacheMode string

const (
	CacheModeCI     CacheMode = "ci"
	CacheModeStrict CacheMode = "strict"
)

type CacheResultStatus int

const (
	CacheVerified CacheResultStatus = iota
	CacheDrift
	CacheSkipped
	CacheError
)

func (s CacheResultStatus) String() string {
	switch s {
	case CacheVerified:
		return "Verified"
	case CacheDrift:
		return "Drift"
	case CacheSkipped:
		return "Skipped"
	case CacheError:
		return "Error"
	default:
		return "Unknown"
	}
}

// CacheResult represents the outcome of a cache operation for a specific package.
type CacheResult struct {
	Status  CacheResultStatus
	Message string
	Error   error
	Path    string // The expected cache path
}

// CachePolicy defines the execution policy for cache operations.
type CachePolicy struct {
	Mode          CacheMode
	ExplicitRepos map[string]string // map from repo name to path
	ReposConfPath string            // Path to repos.conf for resolving masters
	// DiscoverMaster is optional local discovery for otherwise unmapped masters.
	// Return ErrMasterUnavailable only when the master is unavailable.
	DiscoverMaster func(name string) (MasterRepo, error)
	PortageContext PortageContext // Interface for portageq metadata resolution
	// RequirePortageMetadata forces native evaluation even for literal ebuilds.
	// Use only in an isolated package-metadata environment. Missing native
	// context is an error even in CI mode.
	RequirePortageMetadata bool
}

// NewCachePolicy creates a new CachePolicy with the specified mode.
func NewCachePolicy(mode CacheMode) *CachePolicy {
	if mode == "" {
		mode = CacheModeCI // Default to CI mode
	}
	return &CachePolicy{
		Mode:          mode,
		ExplicitRepos: make(map[string]string),
	}
}

// Validate rejects modes that would otherwise accidentally get CI semantics.
func (p *CachePolicy) Validate() error {
	if p == nil {
		return nil
	}
	if p.Mode != CacheModeCI && p.Mode != CacheModeStrict {
		return fmt.Errorf("invalid cache mode %q (want ci or strict)", p.Mode)
	}
	return nil
}
