package g2

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"golang.org/x/tools/txtar"
)

// preservationSpy records attempted writes, including calls that are undone
// later or leave the bytes unchanged. This closes the gap left by comparing
// only the existing cache's before/after contents.
type preservationSpy struct {
	*MemCacheFS
	creates, removes, removeAlls []string
}

func (s *preservationSpy) Create(name string) (io.WriteCloser, error) {
	s.creates = append(s.creates, name)
	return s.MemCacheFS.Create(name)
}

func (s *preservationSpy) Remove(name string) error {
	s.removes = append(s.removes, name)
	return s.MemCacheFS.Remove(name)
}

func (s *preservationSpy) RemoveAll(name string) error {
	s.removeAlls = append(s.removeAlls, name)
	return s.MemCacheFS.RemoveAll(name)
}

func TestGenerateCacheDynamicFailureDoesNotAttemptWrites(t *testing.T) {
	fixture, err := cacheTestdataFS.ReadFile("testdata/cache/generate_dynamic_preservation.txtar")
	if err != nil {
		t.Fatal(err)
	}
	input, _ := SplitInputExpected(txtar.Parse(fixture))
	fsys := &preservationSpy{MemCacheFS: NewMemCacheFS(input)}

	// Clone the entire input, not merely the pre-existing cache entry, so a
	// failed generate cannot silently add, remove, or rewrite other files.
	before := make(map[string][]byte, len(fsys.Map))
	for name, file := range fsys.Map {
		before[name] = bytes.Clone(file.Data)
	}

	err = GenerateCacheFS(fsys, ".", []string{"sys-apps/test"}, NewCachePolicy(CacheModeCI))
	if !errors.Is(err, ErrCacheEvaluationUnavailable) || !strings.Contains(err.Error(), "Portage metadata evaluation unavailable in ci mode") {
		t.Fatalf("expected unresolved BDEPEND generation failure; got %v", err)
	}
	if len(fsys.creates) != 0 || len(fsys.removes) != 0 || len(fsys.removeAlls) != 0 {
		t.Fatalf("generation attempted writes: creates=%v removes=%v removeAlls=%v", fsys.creates, fsys.removes, fsys.removeAlls)
	}
	if len(before) != len(fsys.Map) {
		t.Fatalf("file count changed during failed generation: before=%d after=%d", len(before), len(fsys.Map))
	}
	for name, original := range before {
		got, err := fs.ReadFile(fsys, name)
		if err != nil {
			t.Fatalf("original file %s disappeared: %v", name, err)
		}
		if !bytes.Equal(original, got) {
			t.Fatalf("original file %s changed: before=%q after=%q", name, original, got)
		}
	}
}

type preservationReadError struct{ *preservationSpy }

func (f preservationReadError) Open(name string) (fs.File, error) {
	if name == "sys-apps/test/test-2.0.ebuild" {
		return nil, fs.ErrPermission
	}
	return f.preservationSpy.Open(name)
}

func TestGenerateCacheUnavailablePackageStillChecksLaterRecipes(t *testing.T) {
	input := fstest.MapFS{
		"metadata/layout.conf":          {Data: []byte("cache-formats = md5-dict\nmasters =\n")},
		"profiles/categories":           {Data: []byte("sys-apps\n")},
		"sys-apps/test/test-1.0.ebuild": {Data: []byte("EAPI=8\nSLOT=0\nBDEPEND=\"$(llvm_gen_dep clang)\"\n")},
		"sys-apps/test/test-2.0.ebuild": {Data: []byte("EAPI=8\nSLOT=0\n")},
	}
	f := preservationReadError{&preservationSpy{MemCacheFS: NewMemCacheFS(input)}}
	err := GenerateCacheFS(f, ".", []string{"sys-apps/test"}, NewCachePolicy(CacheModeCI))
	if err == nil || errors.Is(err, ErrCacheEvaluationUnavailable) || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("expected later hard read failure, got %v", err)
	}
	if len(f.creates) != 0 || len(f.removes) != 0 || len(f.removeAlls) != 0 {
		t.Fatalf("unexpected mutation: creates=%v removes=%v removeAlls=%v", f.creates, f.removes, f.removeAlls)
	}
}
