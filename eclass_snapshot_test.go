package g2

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

type unreadableSnapshotFS struct{ fs.FS }

func (f unreadableSnapshotFS) Open(name string) (fs.File, error) {
	if name == "eclass/xdg-utils.eclass" {
		return nil, fs.ErrPermission
	}
	return f.FS.Open(name)
}

func TestCompareUnavailableEclassHashes(t *testing.T) {
	snapshots := sourceSnapshots(t)
	cache := fstest.MapFS{"cache": {Data: []byte(fmt.Sprintf("_eclasses_=xdg-utils\t%s\tmpv-plugin\t00000000000000000000000000000000\tunknown\t1234\n", snapshots[0].MD5))}}
	resolve := func(source fs.FS, masters ...string) *EclassResolver {
		return &EclassResolver{repos: []MasterRepo{{Name: "primary", FS: source}}, missingMasters: masters}
	}
	r := resolve(fstest.MapFS{}, "gentoo", "guru")
	got, err := r.compareUnavailableEclassHashes(cache, "cache", fstest.MapFS{}, sourceSnapshots(t))
	if err != nil || len(got) != 2 || got[0].Revision == "" || got[0].Actual != got[0].Cached || got[1].Revision == "" || got[1].Actual == got[1].Cached {
		t.Fatalf("expected one snapshot match and one mismatch, got %#v, %v", got, err)
	}
	if !strings.Contains(got[0].String(), "tested snapshot gentoo@mock-gentoo") || !strings.Contains(got[1].String(), "mismatch") {
		t.Fatalf("missing snapshot provenance: %v", got)
	}

	for _, tt := range []struct {
		name string
		host fstest.MapFS
		want int
	}{
		{"installed Gentoo directory even without this file", fstest.MapFS{"var/db/repos/gentoo/eclass/unrelated.eclass": {}}, 0},
		{"actual system config may point elsewhere", fstest.MapFS{"etc/portage/repos.conf": {}}, 0},
		{"missing conventional directory", fstest.MapFS{}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolve(fstest.MapFS{}, "gentoo").compareUnavailableEclassHashes(cache, "cache", tt.host, sourceSnapshots(t))
			if err != nil || len(got) != tt.want {
				t.Fatalf("got %v, %v; want %d comparisons", got, err, tt.want)
			}
		})
	}

	t.Run("configured source mismatch outranks snapshot", func(t *testing.T) {
		got, err := resolve(fstest.MapFS{"eclass/xdg-utils.eclass": {Data: []byte("# local source\n")}}, "gentoo").compareUnavailableEclassHashes(cache, "cache", fstest.MapFS{}, sourceSnapshots(t))
		if err != nil || len(got) != 1 || got[0].Revision != "" || got[0].Actual == got[0].Cached || got[0].Repository != "primary" {
			t.Fatalf("expected actual-source mismatch, got %#v, %v", got, err)
		}
	})
	t.Run("unreadable actual source fails", func(t *testing.T) {
		got, err := resolve(unreadableSnapshotFS{fstest.MapFS{}}, "gentoo").compareUnavailableEclassHashes(cache, "cache", fstest.MapFS{}, sourceSnapshots(t))
		if len(got) != 0 || !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("expected permission error, got %v, %v", got, err)
		}
	})
	t.Run("no declared unavailable master", func(t *testing.T) {
		got, err := resolve(fstest.MapFS{}).compareUnavailableEclassHashes(cache, "cache", fstest.MapFS{}, sourceSnapshots(t))
		if err != nil || len(got) != 0 {
			t.Fatalf("unexpected snapshot fallback: %v, %v", got, err)
		}
	})
}
