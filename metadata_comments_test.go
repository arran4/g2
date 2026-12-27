package g2

import (
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"testing"
)

func TestMetadataComments_StandardMarshal(t *testing.T) {
	fixture := readMetadataFixture(t, "testdata/txtar/metadata_comments_package_only.txtar")
	var md PkgMetadata
	if err := json.Unmarshal(fixture["expected.comments.json"], &md.Comments); err != nil {
		t.Fatal(err)
	}
	assertMetadataParsed(t, fixture, &md, "constructed package model")
	want := metadataFixtureText(fixture["expected.compact.xml"])
	b, err := xml.Marshal(&md)
	if err != nil {
		t.Fatal(err)
	}
	assertMetadataText(t, "compact output", want, string(b))
	b, err = xml.MarshalIndent(&md, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	assertMetadataText(t, "standard indentation output", want, string(b))
}

func TestMetadataComments_WriteMetadata(t *testing.T) {
	fixture := readMetadataFixture(t, "testdata/txtar/metadata_comments_category_only.txtar")
	var md CatMetadata
	if err := json.Unmarshal(fixture["expected.comments.json"], &md.Comments); err != nil {
		t.Fatal(err)
	}
	assertMetadataParsed(t, fixture, &md, "constructed category model")
	filename := filepath.Join(t.TempDir(), "metadata.xml")
	if err := WriteMetadata(filename, &md); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	want := string(fixture["expected.file.xml"])
	assertMetadataText(t, "file output", want, string(b))
	md.Comments = MetadataComments{metadataFixtureText(fixture["invalid-comment.txt"])}
	if err := WriteMetadata(filename, &md); err == nil {
		t.Fatal("invalid XML comment was accepted")
	}
	b, err = os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	assertMetadataText(t, "file after failed serialization", want, string(b))
}
