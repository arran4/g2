package g2

import (
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// ManifestCheckLevel selects the depth of standalone manifest verification.
type ManifestCheckLevel string

const (
	ManifestCheckEntries ManifestCheckLevel = "entries"
	ManifestCheckContent ManifestCheckLevel = "content"
)

// VerifyContentMode controls whether remote artifact bytes are downloaded and hashed.
type VerifyContentMode string

const (
	VerifyContentNone VerifyContentMode = "none"
	VerifyContentNew  VerifyContentMode = "new"
	VerifyContentAll  VerifyContentMode = "all"
)

// ManifestFetcher downloads and checksums remote artifacts for Manifest entry
// construction or remote content verification.
type ManifestFetcher interface {
	FetchAndChecksum(url string, hashes []string) (*Checksums, error)
}

// DefaultManifestFetcher uses DownloadAndChecksum to fetch and hash remote artifacts.
type DefaultManifestFetcher struct{}

// FetchAndChecksum downloads url and computes the requested hashes.
func (DefaultManifestFetcher) FetchAndChecksum(url string, hashes []string) (*Checksums, error) {
	return DownloadAndChecksum(url, hashes)
}

// ManifestValidationIssue describes a structural or syntax error in a Manifest entry.
type ManifestValidationIssue struct {
	Type     string `json:"type"`
	Filename string `json:"filename"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// ManifestConflict describes conflicting Manifest records for the same DIST filename.
type ManifestConflict struct {
	Filename string         `json:"filename"`
	Existing *ManifestEntry `json:"existing,omitempty"`
	Incoming *ManifestEntry `json:"incoming,omitempty"`
	Message  string         `json:"message"`
}

// ManifestContentMismatch describes a size or hash mismatch between a Manifest record
// and the downloaded remote artifact bytes.
type ManifestContentMismatch struct {
	Filename string   `json:"filename"`
	URL      string   `json:"url"`
	Expected int64    `json:"expected_size"`
	Actual   int64    `json:"actual_size"`
	Message  string   `json:"message"`
	Diffs    []string `json:"diffs,omitempty"`
}

// ReconcileManifestOptions configures staged Manifest reconciliation and verification.
type ReconcileManifestOptions struct {
	FS                           fs.FS
	Dir                          string
	ExistingManifest             *Manifest
	SuppliedFacts                *Manifest
	RetainedDistFiles            map[string]bool
	CandidateDistFiles           map[string]bool
	Hashes                       []string
	VerifyContent                VerifyContentMode
	Fix                          bool
	Clean                        bool
	AllowFixWithUncertainSources bool
	FailOnContentMismatch        bool
	Fetcher                      ManifestFetcher
}

// ManifestReconcileResult holds the staged Manifest and full reconciliation diagnostics.
// ReconcileManifest never writes to disk; callers apply Result.Manifest atomically when appropriate.
type ManifestReconcileResult struct {
	Manifest          *Manifest                 `json:"manifest,omitempty"`
	Modified          bool                      `json:"modified"`
	Missing           []URIEntry                `json:"missing,omitempty"`
	Extra             []string                  `json:"extra,omitempty"`
	ValidationIssues  []ManifestValidationIssue `json:"validation_issues,omitempty"`
	Conflicts         []ManifestConflict        `json:"conflicts,omitempty"`
	ContentMismatches []ManifestContentMismatch `json:"content_mismatches,omitempty"`
	UncertainEbuilds  []string                  `json:"uncertain_ebuilds,omitempty"`
	Fetched           []string                  `json:"fetched,omitempty"`
	Removed           []string                  `json:"removed,omitempty"`
	Updated           []string                  `json:"updated,omitempty"`
}

// ParseManifestCheckLevel parses a standalone manifest verify --check value.
func ParseManifestCheckLevel(s string) (ManifestCheckLevel, error) {
	switch ManifestCheckLevel(strings.TrimSpace(s)) {
	case "", ManifestCheckEntries:
		return ManifestCheckEntries, nil
	case ManifestCheckContent:
		return ManifestCheckContent, nil
	default:
		return "", fmt.Errorf("invalid manifest check level %q (want entries or content)", s)
	}
}

// ParseVerifyContentMode parses a --verify-content mode string.
func ParseVerifyContentMode(s string) (VerifyContentMode, error) {
	switch VerifyContentMode(strings.TrimSpace(s)) {
	case "", VerifyContentNone:
		return VerifyContentNone, nil
	case VerifyContentNew:
		return VerifyContentNew, nil
	case VerifyContentAll:
		return VerifyContentAll, nil
	default:
		return "", fmt.Errorf("invalid verify-content mode %q (want none, new, or all)", s)
	}
}

// ExpectedHashHexLength returns the expected lowercase/uppercase hex digest length
// for a Gentoo Manifest hash algorithm, or 0 if the algorithm is unknown.
func ExpectedHashHexLength(hashType string) int {
	switch hashType {
	case HashBlake2b, HashSha3_512, HashSha512:
		return 128
	case HashBlake2s, HashSha256, HashSha3_256:
		return 64
	case HashRmd160, HashSha1:
		return 40
	case HashMd5:
		return 32
	default:
		return 0
	}
}

func isValidManifestEntryType(t string) bool {
	switch t {
	case "DIST", "EBUILD", "AUX", "MISC":
		return true
	default:
		return false
	}
}

func isSafeManifestFilename(entryType, filename string) bool {
	if filename == "" || filename == "." || filename == ".." {
		return false
	}
	if strings.ContainsRune(filename, '\x00') || strings.ContainsRune(filename, '\\') {
		return false
	}
	if strings.HasPrefix(filename, "/") {
		return false
	}
	if entryType != "AUX" && strings.Contains(filename, "/") {
		return false
	}
	for _, seg := range strings.Split(filename, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// ValidateManifestEntry checks structural validity of a single ManifestEntry without
// performing any network I/O.
func ValidateManifestEntry(entry *ManifestEntry, requiredHashes []string) []ManifestValidationIssue {
	if entry == nil {
		return []ManifestValidationIssue{{
			Code:    "nil-entry",
			Message: "manifest entry is nil",
		}}
	}

	var issues []ManifestValidationIssue
	if !isValidManifestEntryType(entry.Type) {
		issues = append(issues, ManifestValidationIssue{
			Type:     entry.Type,
			Filename: entry.Filename,
			Code:     "invalid-type",
			Message:  fmt.Sprintf("unsupported manifest entry type %q for %q", entry.Type, entry.Filename),
		})
	}
	if !isSafeManifestFilename(entry.Type, entry.Filename) {
		issues = append(issues, ManifestValidationIssue{
			Type:     entry.Type,
			Filename: entry.Filename,
			Code:     "invalid-filename",
			Message:  fmt.Sprintf("unsafe or empty manifest filename %q", entry.Filename),
		})
	}
	if entry.Size < 0 {
		issues = append(issues, ManifestValidationIssue{
			Type:     entry.Type,
			Filename: entry.Filename,
			Code:     "negative-size",
			Message:  fmt.Sprintf("manifest entry %s %s has negative size %d", entry.Type, entry.Filename, entry.Size),
		})
	}
	if len(entry.Hashes) == 0 {
		issues = append(issues, ManifestValidationIssue{
			Type:     entry.Type,
			Filename: entry.Filename,
			Code:     "missing-hashes",
			Message:  fmt.Sprintf("manifest entry %s %s has no hashes", entry.Type, entry.Filename),
		})
	}

	seenHashes := make(map[string]bool, len(entry.Hashes))
	for _, h := range entry.Hashes {
		if h.Type == "" {
			issues = append(issues, ManifestValidationIssue{
				Type:     entry.Type,
				Filename: entry.Filename,
				Code:     "empty-hash-type",
				Message:  fmt.Sprintf("manifest entry %s %s contains an empty hash algorithm name", entry.Type, entry.Filename),
			})
			continue
		}
		if seenHashes[h.Type] {
			issues = append(issues, ManifestValidationIssue{
				Type:     entry.Type,
				Filename: entry.Filename,
				Code:     "duplicate-hash-type",
				Message:  fmt.Sprintf("manifest entry %s %s has duplicate hash %s", entry.Type, entry.Filename, h.Type),
			})
			continue
		}
		seenHashes[h.Type] = true

		if h.Value == "" {
			issues = append(issues, ManifestValidationIssue{
				Type:     entry.Type,
				Filename: entry.Filename,
				Code:     "empty-hash-value",
				Message:  fmt.Sprintf("manifest entry %s %s has empty %s hash value", entry.Type, entry.Filename, h.Type),
			})
			continue
		}
		decoded, err := hex.DecodeString(h.Value)
		if err != nil || len(decoded) == 0 {
			issues = append(issues, ManifestValidationIssue{
				Type:     entry.Type,
				Filename: entry.Filename,
				Code:     "invalid-hash-hex",
				Message:  fmt.Sprintf("manifest entry %s %s has invalid %s hex digest %q", entry.Type, entry.Filename, h.Type, h.Value),
			})
			continue
		}
		if expLen := ExpectedHashHexLength(h.Type); expLen > 0 && len(h.Value) != expLen {
			issues = append(issues, ManifestValidationIssue{
				Type:     entry.Type,
				Filename: entry.Filename,
				Code:     "invalid-hash-length",
				Message:  fmt.Sprintf("manifest entry %s %s has %s digest length %d, expected %d", entry.Type, entry.Filename, h.Type, len(h.Value), expLen),
			})
		}
	}

	if entry.Type == "DIST" {
		for _, req := range requiredHashes {
			if req == "" {
				continue
			}
			if !seenHashes[req] {
				issues = append(issues, ManifestValidationIssue{
					Type:     entry.Type,
					Filename: entry.Filename,
					Code:     "missing-required-hash",
					Message:  fmt.Sprintf("manifest entry %s %s is missing required hash %s", entry.Type, entry.Filename, req),
				})
			}
		}
	}

	return issues
}

// ValidateManifest validates all entries in m and detects duplicate or conflicting records.
func ValidateManifest(m *Manifest, requiredHashes []string) []ManifestValidationIssue {
	if m == nil {
		return nil
	}
	var issues []ManifestValidationIssue
	type entryKey struct {
		typ      string
		filename string
	}
	seen := make(map[entryKey]*ManifestEntry, len(m.Entries))
	for _, entry := range m.Entries {
		issues = append(issues, ValidateManifestEntry(entry, requiredHashes)...)
		if entry == nil {
			continue
		}
		k := entryKey{typ: entry.Type, filename: entry.Filename}
		if prev, ok := seen[k]; ok {
			code := "duplicate-entry"
			msg := fmt.Sprintf("duplicate manifest entry for %s %s", entry.Type, entry.Filename)
			if ManifestEntriesConflict(prev, entry) {
				code = "conflicting-duplicate"
				msg = fmt.Sprintf("conflicting duplicate manifest entries for %s %s", entry.Type, entry.Filename)
			}
			issues = append(issues, ManifestValidationIssue{
				Type:     entry.Type,
				Filename: entry.Filename,
				Code:     code,
				Message:  msg,
			})
		} else {
			seen[k] = entry
		}
	}
	return issues
}

// ManifestEntriesConflict reports whether two entries for the same artifact disagree
// on size or any overlapping hash algorithm.
func ManifestEntriesConflict(a, b *ManifestEntry) bool {
	if a == nil || b == nil {
		return false
	}
	if a.Type != b.Type || a.Filename != b.Filename {
		return false
	}
	if a.Size != b.Size {
		return true
	}
	for _, ha := range a.Hashes {
		if hb := b.GetHash(ha.Type); hb != "" && !strings.EqualFold(ha.Value, hb) {
			return true
		}
	}
	return false
}

func cloneManifest(m *Manifest) *Manifest {
	if m == nil {
		return &Manifest{}
	}
	out := &Manifest{
		Entries: make([]*ManifestEntry, 0, len(m.Entries)),
	}
	for _, e := range m.Entries {
		if e == nil {
			continue
		}
		out.Entries = append(out.Entries, cloneManifestEntry(e))
	}
	return out
}

func cloneManifestEntry(e *ManifestEntry) *ManifestEntry {
	if e == nil {
		return nil
	}
	cp := &ManifestEntry{
		Type:     e.Type,
		Filename: e.Filename,
		Size:     e.Size,
		Hashes:   make([]Hash, len(e.Hashes)),
	}
	copy(cp.Hashes, e.Hashes)
	return cp
}

func manifestEqual(a, b *Manifest) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.String() == b.String()
}

func manifestEntryFromChecksums(filename string, cs *Checksums) *ManifestEntry {
	entry := NewManifestEntry("DIST", filename, cs.Size)
	for _, h := range AllHashes {
		if val, ok := cs.Hashes[h]; ok && val != "" {
			entry.AddHash(h, val)
		}
	}
	// Preserve deterministic order for any non-standard hash keys as well.
	var extra []string
	for k := range cs.Hashes {
		if entry.GetHash(k) == "" && cs.Hashes[k] != "" {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		entry.AddHash(k, cs.Hashes[k])
	}
	return entry
}

func findDuplicatesInManifest(m *Manifest) []ManifestConflict {
	if m == nil {
		return nil
	}
	type key struct {
		typ      string
		filename string
	}
	seen := make(map[key]*ManifestEntry, len(m.Entries))
	var conflicts []ManifestConflict
	for _, e := range m.Entries {
		if e == nil {
			continue
		}
		k := key{typ: e.Type, filename: e.Filename}
		if prev, ok := seen[k]; ok {
			conflicts = append(conflicts, ManifestConflict{
				Filename: e.Filename,
				Existing: cloneManifestEntry(prev),
				Incoming: cloneManifestEntry(e),
				Message:  fmt.Sprintf("duplicate %s manifest entry for %s", e.Type, e.Filename),
			})
		} else {
			seen[k] = e
		}
	}
	return conflicts
}

func checksumsMatchEntry(entry *ManifestEntry, cs *Checksums, hashesToCheck []string) (bool, []string) {
	if entry == nil || cs == nil {
		return false, []string{"missing entry or checksums"}
	}
	var diffs []string
	if entry.Size != cs.Size {
		diffs = append(diffs, fmt.Sprintf("size mismatch: manifest=%d actual=%d", entry.Size, cs.Size))
	}
	checked := make(map[string]bool)
	for _, h := range hashesToCheck {
		if h == "" || checked[h] {
			continue
		}
		checked[h] = true
		exp := entry.GetHash(h)
		act := cs.Hashes[h]
		if exp == "" {
			diffs = append(diffs, fmt.Sprintf("missing required hash %s in manifest", h))
		} else if !strings.EqualFold(exp, act) {
			diffs = append(diffs, fmt.Sprintf("%s mismatch: manifest=%s actual=%s", h, exp, act))
		}
	}
	for _, h := range entry.Hashes {
		if checked[h.Type] {
			continue
		}
		if act, ok := cs.Hashes[h.Type]; ok && act != "" && !strings.EqualFold(h.Value, act) {
			diffs = append(diffs, fmt.Sprintf("%s mismatch: manifest=%s actual=%s", h.Type, h.Value, act))
		}
	}
	return len(diffs) == 0, diffs
}

func fetchDistFromMirrors(fetcher ManifestFetcher, urls []string, hashes []string) (*Checksums, string, error) {
	var errs []string
	for _, u := range urls {
		if u == "" {
			continue
		}
		cs, err := fetcher.FetchAndChecksum(u, hashes)
		if err == nil {
			return cs, u, nil
		}
		errs = append(errs, fmt.Sprintf("%s: %v", u, err))
	}
	if len(errs) == 0 {
		return nil, "", fmt.Errorf("no source URLs available")
	}
	return nil, "", fmt.Errorf("%s", strings.Join(errs, "; "))
}

// ReconcileManifest performs pure, staged Manifest verification and reconciliation
// without writing to disk. Structural validation is always performed independently of
// remote content verification.
func ReconcileManifest(opts ReconcileManifestOptions) (*ManifestReconcileResult, error) {
	if opts.FS == nil {
		return nil, fmt.Errorf("reconcile manifest: filesystem is required")
	}
	dir := opts.Dir
	if dir == "" {
		dir = "."
	}
	verifyMode := opts.VerifyContent
	if verifyMode == "" {
		verifyMode = VerifyContentNone
	}
	if _, err := ParseVerifyContentMode(string(verifyMode)); err != nil {
		return nil, err
	}
	fetcher := opts.Fetcher
	if fetcher == nil {
		fetcher = DefaultManifestFetcher{}
	}
	effectiveHashes := opts.Hashes
	if len(effectiveHashes) == 0 {
		effectiveHashes = []string{HashBlake2b, HashSha512}
	}

	result := &ManifestReconcileResult{
		Manifest: cloneManifest(opts.ExistingManifest),
	}

	// Reject duplicate entries in ExistingManifest and SuppliedFacts upfront.
	if dups := findDuplicatesInManifest(opts.ExistingManifest); len(dups) > 0 {
		result.Conflicts = append(result.Conflicts, dups...)
		return result, fmt.Errorf("manifest contains duplicate entries: %s", dups[0].Message)
	}
	if opts.SuppliedFacts != nil {
		if dups := findDuplicatesInManifest(opts.SuppliedFacts); len(dups) > 0 {
			result.Conflicts = append(result.Conflicts, dups...)
			return result, fmt.Errorf("supplied manifest contains duplicate entries: %s", dups[0].Message)
		}
		if issues := ValidateManifest(opts.SuppliedFacts, opts.Hashes); len(issues) > 0 {
			result.ValidationIssues = append(result.ValidationIssues, issues...)
			return result, fmt.Errorf("supplied manifest validation failed: %s", issues[0].Message)
		}
	}

	dirEntries, err := fs.ReadDir(opts.FS, dir)
	if err != nil {
		return result, fmt.Errorf("reading directory %s: %w", dir, err)
	}

	foundFiles := make(map[string]bool)
	type distRequirement struct {
		filename string
		urls     []string
	}
	reqByFile := make(map[string]*distRequirement)
	var orderedFilenames []string

	for _, entry := range dirEntries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".ebuild") {
			continue
		}
		ebuildName := entry.Name()
		foundFiles[ebuildName] = true

		ebuildPath := ebuildName
		if dir != "." {
			ebuildPath = path.Join(dir, ebuildName)
		}
		e, err := ParseEbuild(opts.FS, ebuildPath, ParseFull)
		if err != nil {
			result.UncertainEbuilds = append(result.UncertainEbuilds, ebuildName)
			continue
		}
		if !e.IsSrcUriAuthoritative() {
			result.UncertainEbuilds = append(result.UncertainEbuilds, ebuildName)
		}
		for _, uri := range e.SrcUri {
			foundFiles[uri.Filename] = true
			req, ok := reqByFile[uri.Filename]
			if !ok {
				req = &distRequirement{filename: uri.Filename}
				reqByFile[uri.Filename] = req
				orderedFilenames = append(orderedFilenames, uri.Filename)
			}
			alreadyURL := false
			for _, existingURL := range req.urls {
				if existingURL == uri.URL {
					alreadyURL = true
					break
				}
			}
			if !alreadyURL {
				req.urls = append(req.urls, uri.URL)
			}
		}
	}

	// Refuse destructive or mutating reconciliation when any ebuild source set is uncertain.
	if len(result.UncertainEbuilds) > 0 && (opts.Clean || (opts.Fix && !opts.AllowFixWithUncertainSources)) {
		return result, fmt.Errorf("aborting: source resolution is incomplete or uncertain for %v", result.UncertainEbuilds)
	}

	// Check for Extra entries before cleaning.
	for _, entry := range result.Manifest.Entries {
		if (entry.Type == "DIST" || entry.Type == "EBUILD") && !foundFiles[entry.Filename] {
			result.Extra = append(result.Extra, entry.Filename)
		}
	}

	// Check conflicts between existing and supplied facts, and validate/reconcile required DIST files.
	for _, filename := range orderedFilenames {
		req := reqByFile[filename]
		existingEntry := result.Manifest.GetEntry(filename)
		var suppliedEntry *ManifestEntry
		if opts.SuppliedFacts != nil {
			suppliedEntry = opts.SuppliedFacts.GetEntry(filename)
			if suppliedEntry != nil && suppliedEntry.Type != "DIST" {
				issue := ManifestValidationIssue{
					Type:     suppliedEntry.Type,
					Filename: filename,
					Code:     "unexpected-entry-type",
					Message:  fmt.Sprintf("supplied manifest entry for %s has type %s, expected DIST", filename, suppliedEntry.Type),
				}
				result.ValidationIssues = append(result.ValidationIssues, issue)
				return result, fmt.Errorf("%s", issue.Message)
			}
		}

		if existingEntry != nil && suppliedEntry != nil && ManifestEntriesConflict(existingEntry, suppliedEntry) {
			conflict := ManifestConflict{
				Filename: filename,
				Existing: cloneManifestEntry(existingEntry),
				Incoming: cloneManifestEntry(suppliedEntry),
				Message:  fmt.Sprintf("conflicting DIST manifest records for %s (size or hash mismatch)", filename),
			}
			result.Conflicts = append(result.Conflicts, conflict)
			return result, fmt.Errorf("%s", conflict.Message)
		}

		effectiveEntry := existingEntry
		usedSupplied := false
		if effectiveEntry == nil && suppliedEntry != nil {
			effectiveEntry = cloneManifestEntry(suppliedEntry)
			usedSupplied = true
		} else if existingEntry != nil && suppliedEntry != nil {
			// Non-conflicting supplied facts can supplement missing hashes if needed,
			// but only when existing entry matches.
			for _, h := range suppliedEntry.Hashes {
				if existingEntry.GetHash(h.Type) == "" {
					existingEntry.AddHash(h.Type, h.Value)
					usedSupplied = true
				}
			}
			effectiveEntry = existingEntry
		}

		justFetched := false
		if effectiveEntry == nil {
			if !opts.Fix {
				firstURL := ""
				if len(req.urls) > 0 {
					firstURL = req.urls[0]
				}
				result.Missing = append(result.Missing, URIEntry{URL: firstURL, Filename: filename})
				continue
			}
			cs, _, fetchErr := fetchDistFromMirrors(fetcher, req.urls, effectiveHashes)
			if fetchErr != nil {
				return result, fmt.Errorf("fetching missing distfile %s: %w", filename, fetchErr)
			}
			effectiveEntry = manifestEntryFromChecksums(filename, cs)
			result.Manifest.AddOrReplace(effectiveEntry)
			result.Fetched = append(result.Fetched, filename)
			result.Updated = append(result.Updated, filename)
			justFetched = true
		} else {
			if issues := ValidateManifestEntry(effectiveEntry, opts.Hashes); len(issues) > 0 {
				result.ValidationIssues = append(result.ValidationIssues, issues...)
				continue
			}
			if usedSupplied {
				result.Manifest.AddOrReplace(effectiveEntry)
				result.Updated = append(result.Updated, filename)
			}
		}

		shouldVerifyContent := verifyMode == VerifyContentAll ||
			(verifyMode == VerifyContentNew && opts.CandidateDistFiles[filename])
		if shouldVerifyContent && !justFetched {
			// Compute union of configured hashes and entry hashes so we check all known hashes too.
			hashSet := make(map[string]bool)
			var checkHashes []string
			for _, h := range effectiveHashes {
				if !hashSet[h] {
					hashSet[h] = true
					checkHashes = append(checkHashes, h)
				}
			}
			for _, h := range effectiveEntry.Hashes {
				if !hashSet[h.Type] {
					hashSet[h.Type] = true
					checkHashes = append(checkHashes, h.Type)
				}
			}
			cs, usedURL, fetchErr := fetchDistFromMirrors(fetcher, req.urls, checkHashes)
			if fetchErr != nil {
				return result, fmt.Errorf("verifying content for %s: %w", filename, fetchErr)
			}
			ok, diffs := checksumsMatchEntry(effectiveEntry, cs, opts.Hashes)
			if !ok {
				if opts.Fix && !opts.FailOnContentMismatch {
					if opts.RetainedDistFiles[filename] {
						conflict := ManifestConflict{
							Filename: filename,
							Existing: cloneManifestEntry(effectiveEntry),
							Incoming: manifestEntryFromChecksums(filename, cs),
							Message:  fmt.Sprintf("remote content for retained distfile %s conflicts with existing Manifest record: %s", filename, strings.Join(diffs, "; ")),
						}
						result.Conflicts = append(result.Conflicts, conflict)
						return result, fmt.Errorf("%s", conflict.Message)
					}
					repaired := manifestEntryFromChecksums(filename, cs)
					result.Manifest.AddOrReplace(repaired)
					result.Updated = append(result.Updated, filename)
				} else {
					result.ContentMismatches = append(result.ContentMismatches, ManifestContentMismatch{
						Filename: filename,
						URL:      usedURL,
						Expected: effectiveEntry.Size,
						Actual:   cs.Size,
						Message:  fmt.Sprintf("content mismatch for %s (%s): %s", filename, usedURL, strings.Join(diffs, "; ")),
						Diffs:    diffs,
					})
				}
			}
		}
	}

	if opts.Clean {
		var toRemove []string
		for _, entry := range result.Manifest.Entries {
			if (entry.Type == "DIST" || entry.Type == "EBUILD") && !foundFiles[entry.Filename] {
				toRemove = append(toRemove, entry.Filename)
			}
		}
		for _, filename := range toRemove {
			result.Manifest.Remove(filename)
			result.Removed = append(result.Removed, filename)
		}
	}

	// Validate all remaining entries in the staged Manifest structurally.
	if issues := ValidateManifest(result.Manifest, opts.Hashes); len(issues) > 0 {
		// Avoid duplicating issues already recorded for missing hashes on required files.
		existingIssueKeys := make(map[string]bool, len(result.ValidationIssues))
		for _, iss := range result.ValidationIssues {
			existingIssueKeys[iss.Type+"|"+iss.Filename+"|"+iss.Code+"|"+iss.Message] = true
		}
		for _, iss := range issues {
			key := iss.Type + "|" + iss.Filename + "|" + iss.Code + "|" + iss.Message
			if !existingIssueKeys[key] {
				result.ValidationIssues = append(result.ValidationIssues, iss)
				existingIssueKeys[key] = true
			}
		}
	}

	mutated := len(result.Fetched) > 0 || len(result.Updated) > 0 || len(result.Removed) > 0
	if mutated {
		result.Manifest.Sort()
		result.Modified = !manifestEqual(opts.ExistingManifest, result.Manifest)
	}

	// Return errors cleanly without mutating disk.
	if len(result.Conflicts) > 0 {
		return result, fmt.Errorf("%s", result.Conflicts[0].Message)
	}
	if len(result.ValidationIssues) > 0 {
		return result, fmt.Errorf("manifest structural validation failed (%d issue(s)): %s", len(result.ValidationIssues), result.ValidationIssues[0].Message)
	}
	if len(result.ContentMismatches) > 0 {
		return result, fmt.Errorf("manifest content verification failed (%d mismatch(es)): %s", len(result.ContentMismatches), result.ContentMismatches[0].Message)
	}
	if len(result.Missing) > 0 {
		return result, fmt.Errorf("manifest is missing %d required DIST entry(s), starting with %s", len(result.Missing), result.Missing[0].Filename)
	}

	return result, nil
}
