package g2

import (
	"encoding/xml"
	"slices"
	"strings"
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

	b, err := xml.MarshalIndent(pkgMd, "", "\t")
	if err != nil {
		t.Fatalf("MarshalIndent error: %v", err)
	}

	expected := `<pkgmetadata><!-- maintainer-needed -->
&#x9;<!-- another comment -->
	<maintainer>
		<email>foo@gentoo.org</email>
	</maintainer>
</pkgmetadata>`

	if strings.TrimSpace(string(b)) != strings.TrimSpace(expected) {
		t.Errorf("Mismatch in Comments serialization.\nGot:\n%s\nWant:\n%s", string(b), expected)
	}

	catMd := &CatMetadata{
		XMLName:  xml.Name{Local: "catmetadata"},
		Comments: MetadataComments{"category comment"},
	}

	b, err = xml.MarshalIndent(catMd, "", "\t")
	if err != nil {
		t.Fatalf("MarshalIndent error: %v", err)
	}

	expectedCat := `<catmetadata><!-- category comment --></catmetadata>`

	if strings.TrimSpace(string(b)) != strings.TrimSpace(expectedCat) {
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
			for i := 0; i < 3; i++ {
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
