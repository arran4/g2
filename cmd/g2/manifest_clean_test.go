package main

import (
	"bytes"
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"
)

func TestCleanPackageManifest(t *testing.T) {
	const retained = "DIST archive.tar.gz 10 SHA256 abc\n"
	const obsolete = "DIST obsolete.tar.gz 20 SHA256 def\n"
	const ebuild = "EAPI=8\nSRC_URI=\"https://example.test/archive.tar.gz\"\n"
	tests := []struct {
		name    string
		files   fstest.MapFS
		wantErr bool
		want    string
	}{
		{
			name:    "repository root missing Manifest",
			files:   fstest.MapFS{"profiles/repo_name": {Data: []byte("overlay\n")}, "app-test/sample/sample-1.ebuild": {Data: []byte(ebuild)}},
			wantErr: true,
		},
		{
			name:    "repository root existing Manifest",
			files:   fstest.MapFS{"profiles/repo_name": {Data: []byte("overlay\n")}, "Manifest": {Data: []byte("MANIFEST app-test/sample/Manifest 10 SHA256 abc\n")}},
			wantErr: true,
		},
		{
			name:    "repository root with stray ebuild",
			files:   fstest.MapFS{"profiles/repo_name": {Data: []byte("overlay\n")}, "sample-1.ebuild": {Data: []byte(ebuild)}, "Manifest": {Data: []byte(retained + obsolete)}},
			wantErr: true,
		},
		{
			name:    "non-package directory with Manifest",
			files:   fstest.MapFS{"Manifest": {Data: []byte(retained)}},
			wantErr: true,
		},
		{
			name:    "category with package children",
			files:   fstest.MapFS{"sample/sample-1.ebuild": {Data: []byte(ebuild)}},
			wantErr: true,
		},
		{
			name:  "package cleanup retains referenced DIST",
			files: fstest.MapFS{"sample-1.ebuild": {Data: []byte(ebuild)}, "Manifest": {Data: []byte(retained + obsolete)}},
			want:  retained,
		},
		{
			name:  "package missing Manifest preserves existing creation behavior",
			files: fstest.MapFS{"sample-1.ebuild": {Data: []byte(ebuild)}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			original, originalErr := fs.ReadFile(tc.files, "Manifest")
			writes := 0
			err := cleanPackageManifest(tc.files, "Manifest", func(data []byte) error {
				writes++
				tc.files["Manifest"] = &fstest.MapFile{Data: bytes.Clone(data)}
				return nil
			})
			if tc.wantErr {
				if err == nil || writes != 0 {
					t.Fatalf("expected error and no write; err=%v writes=%d", err, writes)
				}
				got, gotErr := fs.ReadFile(tc.files, "Manifest")
				if errors.Is(originalErr, fs.ErrNotExist) != errors.Is(gotErr, fs.ErrNotExist) || !bytes.Equal(original, got) {
					t.Fatalf("Manifest changed: %q -> %q", original, got)
				}
				return
			}
			if err != nil || writes != 1 {
				t.Fatalf("expected one successful write; err=%v writes=%d", err, writes)
			}
			if got := string(tc.files["Manifest"].Data); got != tc.want {
				t.Fatalf("Manifest = %q, want %q", got, tc.want)
			}
		})
	}
}
