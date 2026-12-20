package g2

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

type failingReadFileFS struct {
	fstest.MapFS
	failPath string
	failErr  error
}

func (f *failingReadFileFS) Open(name string) (fs.File, error) {
	if name == f.failPath {
		return nil, f.failErr
	}
	return f.MapFS.Open(name)
}

func (f *failingReadFileFS) ReadFile(name string) ([]byte, error) {
	if name == f.failPath {
		return nil, f.failErr
	}
	return f.MapFS.ReadFile(name)
}

func TestCompareEbuildContent_BashAndHeredocPreservation(t *testing.T) {
	baseHeredoc := `EAPI=8
DESCRIPTION="Heredoc test"
SLOT="0"
src_install() {
	cat <<'EOF' > "${ED}/etc/foo.conf"
# comment inside heredoc
  leading spaces
line2
EOF
}
`
	modifiedHeredocComment := strings.ReplaceAll(baseHeredoc, "# comment inside heredoc", "# different comment inside heredoc")
	modifiedHeredocIndent := strings.ReplaceAll(baseHeredoc, "  leading spaces", "    leading spaces")

	t.Run("heredoc hash and whitespace changes are detected even with IgnoreComments", func(t *testing.T) {
		match, err := CompareEbuildContent([]byte(baseHeredoc), []byte(modifiedHeredocComment), EbuildCompareOptions{IgnoreComments: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if match {
			t.Errorf("expected heredoc # line change to NOT match")
		}

		match2, err := CompareEbuildContent([]byte(baseHeredoc), []byte(modifiedHeredocIndent), EbuildCompareOptions{IgnoreComments: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if match2 {
			t.Errorf("expected heredoc indentation change to NOT match")
		}
	})

	t.Run("multiline quoted string with # and whitespace is preserved", func(t *testing.T) {
		q1 := "EAPI=8\nDESCRIPTION=\"line1\n# not a comment\n  indented\"\n"
		q2 := "EAPI=8\nDESCRIPTION=\"line1\n# changed\n  indented\"\n"
		q3 := "EAPI=8\nDESCRIPTION=\"line1\n# not a comment\nindented\"\n"
		for _, other := range []string{q2, q3} {
			for _, opts := range []EbuildCompareOptions{{IgnoreComments: true}, {IgnoreGeneratedHeader: true}} {
				match, err := CompareEbuildContent([]byte(q1), []byte(other), opts)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if match {
					t.Errorf("expected multiline string difference to NOT match under %+v", opts)
				}
			}
		}
	})

	t.Run("IgnoreGeneratedHeader ignores only leading generated header, preserves body comments", func(t *testing.T) {
		a := "# Copyright 2026 Gentoo Authors\n# Generated via: g2 0.0.107\n\nEAPI=8\n# keep this body comment\nSLOT=\"0\"\n"
		b := "# Copyright 2026 Gentoo Authors\n# Generated via: g2 0.0.108\n\nEAPI=8\n# keep this body comment\nSLOT=\"0\"\n"
		c := "# Copyright 2026 Gentoo Authors\n# Generated via: g2 0.0.108\n\nEAPI=8\n# changed body comment\nSLOT=\"0\"\n"

		matchAB, err := CompareEbuildContent([]byte(a), []byte(b), EbuildCompareOptions{IgnoreGeneratedHeader: true})
		if err != nil || !matchAB {
			t.Errorf("expected generated header difference to match, got match=%v err=%v", matchAB, err)
		}
		matchAC, err := CompareEbuildContent([]byte(a), []byte(c), EbuildCompareOptions{IgnoreGeneratedHeader: true})
		if err != nil || matchAC {
			t.Errorf("expected body comment difference to NOT match under IgnoreGeneratedHeader, got match=%v err=%v", matchAC, err)
		}
	})

	t.Run("broken Bash syntax falls back to byte comparison and never matches valid script", func(t *testing.T) {
		broken := []byte("EAPI=8\nif true; then\n")
		valid := []byte("EAPI=8\n")
		match, err := CompareEbuildContent(broken, valid, EbuildCompareOptions{IgnoreComments: true})
		if err != nil || match {
			t.Errorf("expected broken vs valid to not match, got match=%v err=%v", match, err)
		}
	})
}

func TestSelectEbuildRevision(t *testing.T) {
	validBase := []byte("EAPI=8\nDESCRIPTION=\"Demo\"\nSLOT=\"0\"\n")
	validChanged := []byte("EAPI=8\nDESCRIPTION=\"Demo updated\"\nSLOT=\"0\"\n")
	validWithControlFlow := []byte("EAPI=8\nif use foo; then\n\tDEPEND=\"dev-libs/bar\"\nfi\ninherit unknown-eclass\n")
	invalidBash := []byte("EAPI=8\nif true; then\n\tDEPEND=\"unclosed\n")

	t.Run("table-driven revision decisions", func(t *testing.T) {
		tests := []struct {
			name            string
			files           map[string][]byte
			pkgName         string
			baseVer         string
			candFile        string
			candContent     []byte
			evidenceChanged bool
			policy          OverwritePolicy
			wantAction      RevisionAction
			wantFile        string
			wantErr         bool
		}{
			{
				name:        "new PV creates base version",
				files:       map[string][]byte{},
				pkgName:     "foo",
				baseVer:     "1.0",
				candFile:    "foo-1.0.ebuild",
				candContent: validBase,
				wantAction:  RevisionActionCreate,
				wantFile:    "foo-1.0.ebuild",
			},
			{
				name:        "exact no-op returns unchanged",
				files:       map[string][]byte{"foo-1.0.ebuild": validBase},
				pkgName:     "foo",
				baseVer:     "1.0",
				candFile:    "foo-1.0.ebuild",
				candContent: validBase,
				wantAction:  RevisionActionUnchanged,
				wantFile:    "foo-1.0.ebuild",
			},
			{
				name:        "changed candidate bumps to -r1",
				files:       map[string][]byte{"foo-1.0.ebuild": validBase},
				pkgName:     "foo",
				baseVer:     "1.0",
				candFile:    "foo-1.0.ebuild",
				candContent: validChanged,
				wantAction:  RevisionActionRevision,
				wantFile:    "foo-1.0-r1.ebuild",
			},
			{
				name:            "unchanged ebuild with artifact evidence change bumps revision",
				files:           map[string][]byte{"foo-1.0.ebuild": validBase},
				pkgName:         "foo",
				baseVer:         "1.0",
				candFile:        "foo-1.0.ebuild",
				candContent:     validBase,
				evidenceChanged: true,
				wantAction:      RevisionActionRevision,
				wantFile:        "foo-1.0-r1.ebuild",
			},
			{
				name: "existing explicit revisions select next revision above highest",
				files: map[string][]byte{
					"foo-1.0.ebuild":    validBase,
					"foo-1.0-r1.ebuild": validBase,
					"foo-1.0-r2.ebuild": validChanged,
				},
				pkgName:     "foo",
				baseVer:     "1.0",
				candFile:    "foo-1.0.ebuild",
				candContent: validBase,
				wantAction:  RevisionActionRevision,
				wantFile:    "foo-1.0-r3.ebuild",
			},
			{
				name:        "backfill older version ignores newer version",
				files:       map[string][]byte{"foo-2.0.ebuild": validBase},
				pkgName:     "foo",
				baseVer:     "1.0",
				candFile:    "foo-1.0.ebuild",
				candContent: validBase,
				wantAction:  RevisionActionCreate,
				wantFile:    "foo-1.0.ebuild",
			},
			{
				name:        "overwrite-if-invalid repairs demonstrably broken Bash syntax",
				files:       map[string][]byte{"foo-1.0-r1.ebuild": invalidBash},
				pkgName:     "foo",
				baseVer:     "1.0",
				candFile:    "foo-1.0.ebuild",
				candContent: validBase,
				policy:      OverwriteIfInvalid,
				wantAction:  RevisionActionRepair,
				wantFile:    "foo-1.0-r1.ebuild",
			},
			{
				name:        "overwrite-if-invalid does NOT overwrite valid ebuild with control flow or unresolved eclass",
				files:       map[string][]byte{"foo-1.0.ebuild": validWithControlFlow},
				pkgName:     "foo",
				baseVer:     "1.0",
				candFile:    "foo-1.0.ebuild",
				candContent: validBase,
				policy:      OverwriteIfInvalid,
				wantAction:  RevisionActionRevision,
				wantFile:    "foo-1.0-r1.ebuild",
			},
			{
				name:        "overwrite-if-invalid rejects invalid replacement candidate",
				files:       map[string][]byte{"foo-1.0.ebuild": invalidBash},
				pkgName:     "foo",
				baseVer:     "1.0",
				candFile:    "foo-1.0.ebuild",
				candContent: invalidBash,
				policy:      OverwriteIfInvalid,
				wantErr:     true,
			},
			{
				name:        "explicit overwrite replaces same path when changed",
				files:       map[string][]byte{"foo-1.0-r2.ebuild": validBase},
				pkgName:     "foo",
				baseVer:     "1.0",
				candFile:    "foo-1.0.ebuild",
				candContent: validChanged,
				policy:      OverwriteAlways,
				wantAction:  RevisionActionOverwrite,
				wantFile:    "foo-1.0-r2.ebuild",
			},
			{
				name:        "filename PN mismatch fails",
				files:       map[string][]byte{},
				pkgName:     "foo",
				baseVer:     "1.0",
				candFile:    "bar-1.0.ebuild",
				candContent: validBase,
				wantErr:     true,
			},
			{
				name:        "path traversal in package name fails",
				files:       map[string][]byte{},
				pkgName:     "../foo",
				baseVer:     "1.0",
				candFile:    "foo-1.0.ebuild",
				candContent: validBase,
				wantErr:     true,
			},
			{
				name:        "path traversal in candidate filename fails",
				files:       map[string][]byte{},
				pkgName:     "foo",
				baseVer:     "1.0",
				candFile:    "../foo-1.0.ebuild",
				candContent: validBase,
				wantErr:     true,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				mfs := fstest.MapFS{}
				for k, v := range tc.files {
					mfs[k] = &fstest.MapFile{Data: v}
				}
				res, err := SelectEbuildRevision(SelectEbuildRevisionRequest{
					FS:                      mfs,
					PkgDir:                  ".",
					Category:                "app-misc",
					PackageName:             tc.pkgName,
					BaseVersion:             tc.baseVer,
					CandidateFilename:       tc.candFile,
					CandidateContent:        tc.candContent,
					ArtifactEvidenceChanged: tc.evidenceChanged,
					OverwritePolicy:         tc.policy,
					CompareOptions:          EbuildCompareOptions{IgnoreGeneratedHeader: true},
				})
				if (err != nil) != tc.wantErr {
					t.Fatalf("SelectEbuildRevision() error=%v, wantErr=%v", err, tc.wantErr)
				}
				if tc.wantErr {
					return
				}
				if res.Action != tc.wantAction || res.TargetFilename != tc.wantFile {
					t.Errorf("got (%s, %s), want (%s, %s)", res.Action, res.TargetFilename, tc.wantAction, tc.wantFile)
				}
			})
		}
	})

	t.Run("read I/O error is operational failure, not invalid syntax", func(t *testing.T) {
		ffs := &failingReadFileFS{
			MapFS: fstest.MapFS{
				"foo-1.0.ebuild": &fstest.MapFile{Data: validBase},
			},
			failPath: "foo-1.0.ebuild",
			failErr:  errors.New("simulated read error"),
		}
		_, err := SelectEbuildRevision(SelectEbuildRevisionRequest{
			FS:                ffs,
			PkgDir:            ".",
			Category:          "app-misc",
			PackageName:       "foo",
			BaseVersion:       "1.0",
			CandidateFilename: "foo-1.0.ebuild",
			CandidateContent:  validBase,
			OverwritePolicy:   OverwriteIfInvalid,
		})
		if err == nil || !strings.Contains(err.Error(), "simulated read error") {
			t.Fatalf("expected operational read error, got %v", err)
		}
	})

	t.Run("Verify testdata fixture reuse works with SelectEbuildRevision", func(t *testing.T) {
		dir := t.TempDir()
		content := []byte("EAPI=8\nDESCRIPTION=\"Sample\"\nSLOT=\"0\"\n")
		if err := os.WriteFile(filepath.Join(dir, "sample-1.0.ebuild"), content, 0644); err != nil {
			t.Fatal(err)
		}
		res, err := SelectEbuildRevision(SelectEbuildRevisionRequest{
			FS:                os.DirFS(dir),
			PkgDir:            ".",
			Category:          "app-misc",
			PackageName:       "sample",
			BaseVersion:       "1.0",
			CandidateFilename: "sample-1.0.ebuild",
			CandidateContent:  content,
		})
		if err != nil || res.Action != RevisionActionUnchanged {
			t.Fatalf("expected unchanged on disk fixture, got res=%+v err=%v", res, err)
		}
	})
}
