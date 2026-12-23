//go:build g2_eclass_snapshot

package g2

import _ "embed"

//go:embed snapshots/eclasses.json
var eclassSnapshotData []byte
