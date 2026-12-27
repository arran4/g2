package g2

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMetadataComments_MarshalXML(t *testing.T) {
	pkgMd := &PkgMetadata{
		XMLName:  xml.Name{Local: "pkgmetadata"},
		Comments: MetadataComments{"maintainer-needed", "another comment"},
		Maintainers: []Maintainer{
			{Email: "foo@gentoo.org"},
		},
	}

	b, err := MarshalMetadata(pkgMd)
	if err != nil {
		t.Fatalf("MarshalMetadata error: %v", err)
	}

	expected := `<pkgmetadata>
	<!-- maintainer-needed -->
	<!-- another comment -->
	<maintainer>
		<email>foo@gentoo.org</email>
	</maintainer>
</pkgmetadata>`

	if string(b) != expected {
		t.Errorf("Mismatch in Comments serialization.\nGot:\n%s\nWant:\n%s", string(b), expected)
	}

	catMd := &CatMetadata{
		XMLName:  xml.Name{Local: "catmetadata"},
		Comments: MetadataComments{"category comment"},
	}

	b, err = MarshalMetadata(catMd)
	if err != nil {
		t.Fatalf("MarshalMetadata error: %v", err)
	}

	expectedCat := `<catmetadata>
	<!-- category comment -->
</catmetadata>`

	if string(b) != expectedCat {
		t.Errorf("Mismatch in CatMetadata Comments serialization.\nGot:\n%s\nWant:\n%s", string(b), expectedCat)
	}
}

func TestMetadataComments_ParseAndRoundTrip(t *testing.T) {
	for _, root := range []string{"pkgmetadata", "catmetadata"} {
		t.Run(root, func(t *testing.T) {
			input := []byte(`<?xml version="1.0"?>
<!-- outside metadata -->
<` + root + `>
	<!-- maintainer-needed -->
	<longdescription>Text <!-- nested note --> <pkg>app-misc/example</pkg></longdescription>
	<!--  preserve  internal spaces  -->
	<!--first line
second line-->
	<!---->
</` + root + `>
<!-- outside metadata -->`)
			want := MetadataComments{"maintainer-needed", " preserve  internal spaces ", "first line\nsecond line", ""}
			for i := range 3 {
				parsed, err := ParseMetadataBytes(input)
				if err != nil {
					t.Fatal(err)
				}
				var comments MetadataComments
				var description []LongDescription
				switch md := parsed.(type) {
				case *PkgMetadata:
					comments, description = md.Comments, md.LongDescription
				case *CatMetadata:
					comments, description = md.Comments, md.LongDescription
				}
				if !slices.Equal(comments, want) {
					t.Fatalf("pass %d: comments = %#v, want %#v", i, comments, want)
				}
				if len(description) != 1 || description[0].Body != "Text <!-- nested note --> <pkg>app-misc/example</pkg>" {
					t.Fatalf("pass %d: nested description changed: %#v", i, description)
				}
				input, err = xml.MarshalIndent(parsed, "", "	")
				if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestMetadataComments_StandardMarshal(t *testing.T) {
	md := &PkgMetadata{Comments: MetadataComments{"first", "second"}}
	b, err := xml.Marshal(md)
	if err != nil {
		t.Fatal(err)
	}
	const want = "<pkgmetadata><!-- first --><!-- second --></pkgmetadata>"
	if string(b) != want {
		t.Fatalf("compact output = %q, want %q", b, want)
	}
	b, err = xml.MarshalIndent(md, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Fatalf("standard indentation output = %q, want %q", b, want)
	}
}

func TestMetadataComments_WriteMetadata(t *testing.T) {
	md := &CatMetadata{Comments: MetadataComments{"first", "second"}}
	filename := filepath.Join(t.TempDir(), "metadata.xml")
	if err := WriteMetadata(filename, md); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	const want = xml.Header + `<!DOCTYPE catmetadata SYSTEM "http://www.gentoo.org/dtd/metadata.dtd">
<catmetadata>
	<!-- first -->
	<!-- second -->
</catmetadata>
`
	if string(b) != want {
		t.Fatalf("file output = %q, want %q", b, want)
	}
	md.Comments = MetadataComments{"invalid -- comment"}
	if err := WriteMetadata(filename, md); err == nil {
		t.Fatal("invalid XML comment was accepted")
	}
	b, err = os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Fatal("failed serialization modified the existing file")
	}
}
