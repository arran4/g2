package g2

import (
	"fmt"
	"sort"
)

// Reconcile local records under explicit thick-manifest policy, or for files
// already covered by a local entry. Do not copy source overlay's stale hashes.
func reconcileInstallLocalManifest(result *ManifestReconcileResult, existing *Manifest, layout *LayoutConf, hashes []string, ebuild string, ebuildData, metadata []byte, metadataProvided bool, aux map[string][]byte) error {
	if result == nil || result.Manifest == nil {
		return nil
	}
	thick := layout != nil && layout.HasKey("thin-manifests") && !layout.ThinManifests()
	if existing != nil && (layout == nil || !layout.HasKey("thin-manifests")) {
		for _, entry := range existing.Entries {
			if entry.Type != "DIST" {
				thick = true
				break
			}
		}
	}
	if !thick {
		return nil
	}
	update := func(kind, filename string, data []byte) error {
		old := result.Manifest.GetEntry(filename)
		if old != nil && old.Type != kind {
			return fmt.Errorf("Manifest filename %s already belongs to %s", filename, old.Type)
		}
		newEntry := NewManifestEntry(kind, filename, int64(len(data)))
		for _, algorithm := range hashes {
			h, err := newManifestHasher(algorithm)
			if err != nil {
				return err
			}
			_, _ = h.Write(data)
			newEntry.AddHash(algorithm, fmt.Sprintf("%x", h.Sum(nil)))
		}
		if old == nil || old.String() != newEntry.String() {
			result.Manifest.AddOrReplace(newEntry)
			result.Modified = true
			result.Updated = append(result.Updated, filename)
		}
		return nil
	}
	if err := update("EBUILD", ebuild, ebuildData); err != nil {
		return err
	}
	if metadataProvided {
		if err := update("MISC", "metadata.xml", metadata); err != nil {
			return err
		}
	}
	names := make([]string, 0, len(aux))
	for name := range aux {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := update("AUX", name, aux[name]); err != nil {
			return err
		}
	}
	if result.Modified {
		result.Manifest.Sort()
	}
	return nil
}
