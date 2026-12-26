package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestCmdEbuildDelete(t *testing.T) {
	mockFS := NewMockFS()

	// Setup a fake repo
	pkgDir := "app-test/test-pkg"
	if err := mockFS.MkdirAll(pkgDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}

	ebuildPath := "app-test/test-pkg/test-pkg-1.0.ebuild"
	if err := mockFS.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	manifestPath := "app-test/test-pkg/Manifest"
	if err := mockFS.WriteFile(manifestPath, []byte(""), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	metadataPath := "app-test/test-pkg/metadata.xml"
	if err := mockFS.WriteFile(metadataPath, []byte(""), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	// Create absolute path versions for MockFS because DeleteEbuilds converts to absolute
	absEbuildPath, _ := filepath.Abs(ebuildPath)
	if err := mockFS.WriteFile(absEbuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	absPkgDir := filepath.Dir(absEbuildPath)
	if err := mockFS.WriteFile(filepath.Join(absPkgDir, "Manifest"), []byte(""), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := mockFS.WriteFile(filepath.Join(absPkgDir, "metadata.xml"), []byte(""), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	cfg := &CmdEbuildArgConfig{
		MainArgConfig: &MainArgConfig{},
	}

	// Delete by path
	if err := cfg.DeleteEbuilds(mockFS, []string{ebuildPath}, "."); err != nil {
		t.Fatalf("DeleteEbuilds failed: %v", err)
	}

	if _, err := fs.Stat(mockFS, absEbuildPath); !os.IsNotExist(err) {
		t.Errorf("Ebuild was not deleted")
	}
	if _, err := fs.Stat(mockFS, absPkgDir); !os.IsNotExist(err) {
		t.Errorf("Package directory was not completely deleted")
	}

	// Test by atom
	pkgDir2 := "app-test/test-pkg2"
	if err := mockFS.MkdirAll(pkgDir2, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}

	ebuildPath2 := "app-test/test-pkg2/test-pkg2-1.0.ebuild"
	if err := mockFS.WriteFile(ebuildPath2, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	if err := cfg.DeleteEbuilds(mockFS, []string{"app-test/test-pkg2-1.0"}, "."); err != nil {
		t.Fatalf("DeleteEbuilds failed: %v", err)
	}

	if _, err := fs.Stat(mockFS, ebuildPath2); !os.IsNotExist(err) {
		t.Errorf("Ebuild was not deleted by atom")
	}
}

// Exercise the actual CLI handler with an OS filesystem rooted at /,
// rather than MockFS, whose relative path behavior masked the bug.
func TestCmdEbuildDeleteRepositoryLocations(t *testing.T) {
	for _, tc := range []struct {
		name   string
		arg    string
		nested bool
	}{
		{name: "default"},
		{name: "dot", arg: "."},
		{name: "relative", arg: "./overlay", nested: true},
		{name: "absolute", arg: "absolute", nested: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cwd := t.TempDir()
			t.Chdir(cwd)
			repo := cwd
			if tc.nested {
				repo = filepath.Join(cwd, "overlay")
			}
			pkg := filepath.Join(repo, "app-test", "test-pkg")
			if err := os.MkdirAll(pkg, 0755); err != nil {
				t.Fatal(err)
			}
			old, retained := filepath.Join(pkg, "test-pkg-1.0.ebuild"), filepath.Join(pkg, "test-pkg-2.0.ebuild")
			for _, file := range []string{old, retained} {
				if err := os.WriteFile(file, []byte("EAPI=8\nSRC_URI=\"\"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(pkg, "metadata.xml"), []byte("<pkgmetadata/>\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(pkg, "Manifest"), nil, 0644); err != nil {
				t.Fatal(err)
			}

			args := []string{}
			if tc.arg != "" {
				location := tc.arg
				if location == "absolute" {
					location = repo
				}
				args = append(args, "--repo", location)
			}
			args = append(args, "=app-test/test-pkg-1.0", "=app-test/test-pkg-1.0")
			cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
			if err := cfg.cmdEbuildDelete(args); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(old); !os.IsNotExist(err) {
				t.Fatalf("selected ebuild still exists: %v", err)
			}
			for _, file := range []string{retained, filepath.Join(pkg, "Manifest"), filepath.Join(pkg, "metadata.xml")} {
				if _, err := os.Stat(file); err != nil {
					t.Fatalf("retained file %s: %v", file, err)
				}
			}
			if err := cfg.cmdEbuildDelete(args); err == nil {
				t.Fatal("missing exact version reported success")
			}
			if _, err := os.Stat(retained); err != nil {
				t.Fatalf("retained ebuild lost: %v", err)
			}
			if err := cfg.cmdEbuildDelete([]string{"--repo", repo, "=app-test/missing-1"}); err == nil {
				t.Fatal("missing package reported success")
			}
			if err := cfg.cmdEbuildDelete([]string{old}); err == nil {
				t.Fatal("failed explicit file removal reported success")
			}
		})
	}
}
