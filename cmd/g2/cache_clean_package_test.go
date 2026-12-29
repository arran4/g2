package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func TestScopedCacheClean(t *testing.T) {
	testFS := fstest.MapFS{
		"metadata/layout.conf":                     {Data: []byte("masters = unavailable\ncache-formats = md5-dict\n")},
		"app-misc/tool/tool-1.ebuild":              {Data: []byte("inherit unavailable-eclass")},
		"app-misc/tool/tool-2-r0.ebuild":           {Data: []byte("not even parsed")},
		"metadata/md5-cache/app-misc/tool-1":       {Data: []byte("old metadata")},
		"metadata/md5-cache/app-misc/tool-2":       {Data: []byte("normalized r0")},
		"metadata/md5-cache/app-misc/tool-3-r1":    {Data: []byte("orphan")},
		"metadata/md5-cache/app-misc/tool-bad":     {Data: []byte("ambiguous")},
		"metadata/md5-cache/app-misc/tool-4":       {Mode: fs.ModeSymlink, Data: []byte("symlink")},
		"metadata/md5-cache/app-misc/tool-other-1": {Data: []byte("sibling")},
		"metadata/md5-cache/sys-apps/tool-3-r1":    {Data: []byte("other category")},
		"metadata/md5-dict/app-misc/tool-1":        {Data: []byte("legacy retained")},
		"metadata/md5-dict/app-misc/tool-3-r1":     {Data: []byte("legacy orphan")},
	}
	var out bytes.Buffer
	var removed []string
	remove := func(name string) error {
		removed = append(removed, name)
		delete(testFS, name)
		return nil
	}
	if err := cleanPackageCache(testFS, remove, &out, "app-misc/tool", true, false); err != nil {
		t.Fatal(err)
	}
	want := "retain recipe present: metadata/md5-cache/app-misc/tool-1\n" +
		"retain recipe present: metadata/md5-cache/app-misc/tool-2\n" +
		"orphan: metadata/md5-cache/app-misc/tool-3-r1\n" +
		"preserve non-regular: metadata/md5-cache/app-misc/tool-4\n" +
		"preserve ambiguous or sibling: metadata/md5-cache/app-misc/tool-bad\n" +
		"preserve ambiguous or sibling: metadata/md5-cache/app-misc/tool-other-1\n" +
		"Dry run: 1 orphan cache entries for app-misc/tool; no files removed.\n"
	if out.String() != want || len(removed) != 0 {
		t.Fatalf("dry-run output/removals:\n%s\n%v", out.String(), removed)
	}
	out.Reset()
	if err := cleanPackageCache(testFS, remove, &out, "app-misc/tool", false, false); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(removed, []string{"metadata/md5-cache/app-misc/tool-3-r1"}) {
		t.Fatalf("unexpected removals: %v", removed)
	}
	if testFS["metadata/md5-dict/app-misc/tool-3-r1"] == nil || string(testFS["metadata/md5-cache/app-misc/tool-1"].Data) != "old metadata" || string(testFS["metadata/md5-cache/sys-apps/tool-3-r1"].Data) != "other category" {
		t.Fatal("retained, sibling or legacy cache changed")
	}
	if err := cleanPackageCache(testFS, remove, io.Discard, "app-misc/tool", false, false); err != nil || len(removed) != 1 {
		t.Fatalf("repeat should be no-op: %v, %v", removed, err)
	}
	if err := cleanPackageCache(testFS, remove, io.Discard, "app-misc/tool", false, true); err != nil || !reflect.DeepEqual(removed, []string{"metadata/md5-cache/app-misc/tool-3-r1", "metadata/md5-dict/app-misc/tool-3-r1"}) {
		t.Fatalf("explicit legacy scope: %v, %v", removed, err)
	}
}

type deniedDirectoryFS struct {
	fstest.MapFS
	dir string
}

func (f deniedDirectoryFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == f.dir {
		return nil, fs.ErrPermission
	}
	return f.MapFS.ReadDir(name)
}

func TestScopedCacheCleanFailures(t *testing.T) {
	base := fstest.MapFS{
		"app-misc/tool/tool-1.ebuild":        {Data: []byte("retained")},
		"metadata/md5-cache/app-misc/tool-2": {Data: []byte("orphan")},
		"metadata/md5-dict/app-misc/tool-2":  {Data: []byte("legacy orphan")},
	}
	for _, dir := range []string{"app-misc/tool", "metadata/md5-dict/app-misc"} {
		removed := false
		err := cleanPackageCache(deniedDirectoryFS{base, dir}, func(string) error { removed = true; return nil }, io.Discard, "app-misc/tool", false, true)
		if !errors.Is(err, fs.ErrPermission) || removed {
			t.Fatalf("incomplete inventory was applied for %s: %v", dir, err)
		}
	}
	for _, target := range []string{"tool", "app-misc/../tool", "app-misc/tool/other", "app-misc/*", "app-misc/-tool"} {
		if err := cleanPackageCache(base, func(string) error { t.Fatal("invalid target removed a cache"); return nil }, io.Discard, target, false, false); err == nil {
			t.Fatalf("accepted invalid package %q", target)
		}
	}
	if err := cleanPackageCache(base, func(string) error { return fs.ErrPermission }, io.Discard, "app-misc/tool", false, false); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("remove failure not propagated: %v", err)
	}
}

func TestScopedCacheCleanAbsentAndSymlink(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "metadata/md5-cache/app-misc")
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(cacheDir, "tool-1")
	if err := os.WriteFile(cache, []byte("orphan"), 0644); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "tool"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "app-misc")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Errorf("closing cache repository: %v", err)
		}
	}()
	if err := cleanPackageCache(root.FS(), root.Remove, io.Discard, "app-misc/tool", false, false); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlinked category treated as absent: %v", err)
	}
	if _, err := os.Stat(cache); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "app-misc")); err != nil {
		t.Fatal(err)
	}
	if err := cleanPackageCache(root.FS(), root.Remove, io.Discard, "app-misc/tool", false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cache); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("absent package orphan was not removed: %v", err)
	}
}
