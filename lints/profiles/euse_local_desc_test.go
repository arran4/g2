package profiles

import (
	"testing"
	"testing/fstest"
)

func TestEuseLocalDescCompatibility(t *testing.T) {
	for _, tt := range []struct {
		name, local, global string
		hasGlobal, want     bool
	}{
		{"missing", "app-misc/demo:getty - Getty support\n", "", false, true},
		{"empty", "app-misc/demo:getty - Getty support\n", "", true, true},
		{"comment", "app-misc/demo:getty - Getty support\n", "# Local flags only\n", true, false},
		{"global", "app-misc/demo:getty - Getty support\n", "systemd - Systemd support\n", true, false},
		{"no locals", "# only comments\n", "", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := fstest.MapFS{"profiles/use.local.desc": {Data: []byte(tt.local)}}
			if tt.hasGlobal {
				f["profiles/use.desc"] = &fstest.MapFile{Data: []byte(tt.global)}
			}
			got := euseLocalDescCompatibility(f)
			if (len(got) > 0) != tt.want {
				t.Fatalf("got %v want diagnostic %v", got, tt.want)
			}
		})
	}
}
