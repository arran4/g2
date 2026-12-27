package g2

import (
	"bytes"
	"embed"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/tools/txtar"
)

//go:embed testdata/txtar/*.txtar
var metadataTxtarFS embed.FS

func readMetadataFixture(t *testing.T, fixture string) map[string][]byte {
	t.Helper()
	raw, err := metadataTxtarFS.ReadFile(fixture)
	if err != nil {
		t.Fatalf("read fixture %s: %v", fixture, err)
	}
	files := make(map[string][]byte)
	for _, f := range txtar.Parse(raw).Files {
		if _, exists := files[f.Name]; exists {
			t.Fatalf("duplicate fixture member %q", f.Name)
		}
		files[f.Name] = f.Data
	}
	return files
}

// txtar is line-oriented and terminates its members with a newline.
// Remove exactly that one newline for APIs returning XML/JSON without one.
func metadataFixtureText(data []byte) string {
	return string(bytes.TrimSuffix(data, []byte("\n")))
}

// SplitAfter retains every byte (including line endings). The diff shows
// escaped whitespace, so tabs, trailing spaces and blank lines are visible.
func assertMetadataText(t *testing.T, name, want, got string) {
	t.Helper()
	if diff := cmp.Diff(strings.SplitAfter(want, "\n"), strings.SplitAfter(got, "\n")); diff != "" {
		t.Fatalf("%s (-want +got):\n%s", name, diff)
	}
}

func metadataModel(t *testing.T, data any) (string, MetadataComments, []LongDescription) {
	t.Helper()
	switch v := data.(type) {
	case *PkgMetadata:
		return v.String(), v.Comments, v.LongDescription
	case *CatMetadata:
		return v.String(), v.Comments, v.LongDescription
	default:
		t.Fatalf("unknown metadata type: %T", data)
		return "", nil, nil
	}
}

func assertMetadataParsed(t *testing.T, fixture map[string][]byte, got any, name string) []byte {
	t.Helper()
	output, err := MarshalMetadata(got)
	if err != nil {
		t.Fatalf("%s: MarshalMetadata: %v", name, err)
	}
	expected := metadataFixtureText(fixture["expected.xml"])
	assertMetadataText(t, name+" MarshalMetadata", expected, string(output))

	gotString, comments, descriptions := metadataModel(t, got)
	assertMetadataText(t, name+" String", expected, gotString)
	if expectedComments, ok := fixture["expected.comments.json"]; ok {
		var want MetadataComments
		if err := json.Unmarshal(expectedComments, &want); err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(want, comments); diff != "" {
			t.Fatalf("%s comments (-want +got):\n%s", name, diff)
		}
	}
	if want, ok := fixture["expected.description.xml"]; ok {
		if len(descriptions) != 1 {
			t.Fatalf("%s: expected one longdescription, got %d", name, len(descriptions))
		}
		assertMetadataText(t, name+" longdescription body", metadataFixtureText(want), descriptions[0].Body)
	}
	return output
}

func TestMetadataFromTxtar(t *testing.T) {
	entries, err := fs.Glob(metadataTxtarFS, "testdata/txtar/*.txtar")
	if err != nil {
		t.Fatalf("glob fixtures: %v", err)
	}

	for _, fixture := range entries {
		t.Run(strings.TrimSuffix(path.Base(fixture), ".txtar"), func(t *testing.T) {
			files := readMetadataFixture(t, fixture)
			input, expectedXML := files["input.xml"], files["expected.xml"]
			if input == nil || expectedXML == nil {
				t.Fatalf("fixture %s must contain input.xml and expected.xml", fixture)
			}

			// Validate the original, canonical round-trip and standard XML
			// encoder round-trip against the same reviewed golden output.
			for pass := range 3 {
				got, err := ParseMetadataBytes(input)
				if err != nil {
					t.Fatalf("pass %d: ParseMetadataBytes: %v", pass, err)
				}
				output := assertMetadataParsed(t, files, got, fmt.Sprintf("pass %d", pass))
				switch pass {
				case 0:
					input = output
				case 1:
					input, err = xml.MarshalIndent(got, "", "\t")
					if err != nil {
						t.Fatal(err)
					}
				}
			}

			if expectedJSON := files["expected.json"]; expectedJSON != nil {
				got, err := ParseMetadataBytes(files["input.xml"])
				if err != nil {
					t.Fatal(err)
				}
				jsonBytes, err := json.MarshalIndent(got, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				assertMetadataText(t, "JSON", metadataFixtureText(expectedJSON), string(jsonBytes))

				// Comments are not part of JSON. This fixture's JSON-to-XML
				// round-trip is for the non-comment metadata model.
				var gotFromJSON any
				switch got.(type) {
				case *PkgMetadata:
					gotFromJSON = &PkgMetadata{}
				case *CatMetadata:
					gotFromJSON = &CatMetadata{}
				}
				if err := json.Unmarshal(jsonBytes, gotFromJSON); err != nil {
					t.Fatal(err)
				}
				assertMetadataParsed(t, files, gotFromJSON, "JSON round-trip")
			}
		})
	}
}
