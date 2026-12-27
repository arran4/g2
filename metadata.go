package g2

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"strings"
)

// CatMetadata represents metadata for a category.
// Source: https://github.com/gentoo-mirror/gentoo/blob/stable/metadata/dtd/metadata.dtd
type CatMetadata struct {
	XMLName         xml.Name          `xml:"catmetadata"`
	Comments        MetadataComments  `xml:"comment,omitempty" json:"-"`
	LongDescription []LongDescription `xml:"longdescription"`
}

func (c *CatMetadata) String() string {
	b, err := MarshalMetadata(c)
	if err != nil {
		return ""
	}
	return string(b)
}

// PkgMetadata represents metadata for a package.
// Source: https://github.com/gentoo-mirror/gentoo/blob/stable/metadata/dtd/metadata.dtd
type StabilizeAllArches struct {
	Restrict string `xml:"restrict,attr,omitempty"`
}

func (s *StabilizeAllArches) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	return e.EncodeElement("", start)
}

type StraightToStable struct {
	Restrict string `xml:"restrict,attr,omitempty"`
}

func (s *StraightToStable) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	return e.EncodeElement("", start)
}

// MetadataComments represents direct child XML comments in document order.
// The conventional single space on each side of a comment is not part of its text.
type MetadataComments []string

// MarshalXML implements the xml.Marshaler interface to emit XML comments.
// For Gentoo's line-by-line indentation, use MarshalMetadata rather than xml.MarshalIndent;
// encoding/xml does not indent comment tokens or expose the encoder's indentation settings.
func (c MetadataComments) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	for _, comment := range c {
		if err := e.EncodeToken(xml.Comment([]byte(" " + comment + " "))); err != nil {
			return err
		}
	}
	return nil
}

type PkgMetadata struct {
	XMLName            xml.Name            `xml:"pkgmetadata"`
	Comments           MetadataComments    `xml:"comment,omitempty" json:"-"`
	Maintainers        []Maintainer        `xml:"maintainer"`
	LongDescription    []LongDescription   `xml:"longdescription"`
	Slots              *Slots              `xml:"slots"`
	StabilizeAllArches *StabilizeAllArches `xml:"stabilize-allarches"`
	StraightToStable   *StraightToStable   `xml:"straight-to-stable"`
	Use                []Use               `xml:"use"`
	Upstream           *Upstream           `xml:"upstream"`
}

// UnmarshalXML decodes the normal fields and retains the individual package comments.
func (p *PkgMetadata) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	type PkgMetadataFields PkgMetadata
	data := struct {
		*PkgMetadataFields
		InnerXML string `xml:",innerxml"`
	}{PkgMetadataFields: (*PkgMetadataFields)(p)}
	if err := d.DecodeElement(&data, &start); err != nil {
		return err
	}
	comments, err := parseMetadataComments(d, data.InnerXML)
	if err != nil {
		return err
	}
	p.XMLName = start.Name
	p.Comments = comments
	return nil
}

// UnmarshalXML decodes the normal fields and retains the individual category comments.
func (c *CatMetadata) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	type CatMetadataFields CatMetadata
	data := struct {
		*CatMetadataFields
		InnerXML string `xml:",innerxml"`
	}{CatMetadataFields: (*CatMetadataFields)(c)}
	if err := d.DecodeElement(&data, &start); err != nil {
		return err
	}
	comments, err := parseMetadataComments(d, data.InnerXML)
	if err != nil {
		return err
	}
	c.XMLName = start.Name
	c.Comments = comments
	return nil
}

// encoding/xml's ",comment" field concatenates comments and loses their boundaries.
// Decode the inner XML to retain each direct child comment without duplicating nested
// comments already preserved in inner-XML fields such as LongDescription.Body.
func parseMetadataComments(source *xml.Decoder, innerXML string) (MetadataComments, error) {
	d := xml.NewDecoder(strings.NewReader(innerXML))
	d.Entity = source.Entity
	d.Strict = source.Strict
	d.AutoClose = source.AutoClose
	var comments MetadataComments
	depth := 0
	for {
		token, err := d.Token()
		if err == io.EOF {
			return comments, nil
		}
		if err != nil {
			return nil, err
		}
		switch v := token.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		case xml.Comment:
			if depth == 0 {
				comment := string(v)
				// Remove only MarshalXML's conventional padding; preserve other whitespace.
				if len(comment) >= 2 && comment[0] == ' ' && comment[len(comment)-1] == ' ' {
					comment = comment[1 : len(comment)-1]
				}
				comments = append(comments, comment)
			}
		}
	}
}

func (p *PkgMetadata) String() string {
	b, err := MarshalMetadata(p)
	if err != nil {
		return ""
	}
	return string(b)
}

// Maintainer represents a maintainer of a package.
type Maintainer struct {
	// Email of the maintainer.
	Email string `xml:"email"`
	// Name of the maintainer.
	Name string `xml:"name,omitempty"`
	// Description of the maintainer.
	Description string `xml:"description,omitempty"`
	// Type of the maintainer: person, project, or unknown.
	Type string `xml:"type,attr,omitempty"`
	// Proxied indicates whether the maintainer is proxied: yes, no, or proxy.
	Proxied string `xml:"proxied,attr,omitempty"`
	// Status of the upstream maintainer: active, inactive, or unknown.
	Status string `xml:"status,attr,omitempty"`
	// Restrict specifies restrictions on the applicability of the maintainer.
	Restrict string `xml:"restrict,attr,omitempty"`
}

// LongDescription represents a long description of a package or category.
type LongDescription struct {
	// Body contains the inner XML of the long description.
	// We use InnerXML to preserve mixed content (text + <pkg>/<cat> tags) and ensure circularity.
	Body string `xml:",innerxml"`
	// Lang specifies the language of the description.
	Lang string `xml:"lang,attr,omitempty"`
	// Restrict specifies restrictions on the applicability of the description.
	Restrict string `xml:"restrict,attr,omitempty"`
}

// Slots represents the description of a package's SLOTs.
type Slots struct {
	// Slot elements.
	Slot []Slot `xml:"slot"`
	// Subslots of the package.
	Subslots string `xml:"subslots,omitempty"`
	// Lang specifies the language of the slots.
	Lang string `xml:"lang,attr,omitempty"`
}

// Slot represents a particular SLOT.
type Slot struct {
	// Name of the SLOT.
	Name string `xml:"name,attr"`
	// Text of the slot.
	Text string `xml:",innerxml"`
}

// Use represents the description of USE flags for a package.
type Use struct {
	// Flags representing the USE flags.
	Flags []Flag `xml:"flag"`
	// Lang specifies the language of the USE description.
	Lang string `xml:"lang,attr,omitempty"`
}

// Flag represents a USE flag.
type Flag struct {
	// Name of the USE flag.
	Name string `xml:"name,attr"`
	// Text of the flag.
	Text string `xml:",innerxml"`
	// Restrict specifies restrictions on the applicability of the flag.
	Restrict string `xml:"restrict,attr,omitempty"`
}

// Upstream represents upstream metadata information.
type Upstream struct {
	// Maintainers of the upstream.
	Maintainers []Maintainer `xml:"maintainer"`
	// URL of the upstream changelog.
	Changelog string `xml:"changelog,omitempty"`
	// Documentation URL of the upstream.
	Doc []Doc `xml:"doc"`
	// URL or email address to report bugs.
	BugsTo string `xml:"bugs-to,omitempty"`
	// Remote identifiers for the package.
	RemoteID []RemoteID `xml:"remote-id"`
}

// Doc represents a documentation URL.
type Doc struct {
	// URL of the documentation.
	URL string `xml:",chardata"`
	// Lang specifies the language of the documentation.
	Lang string `xml:"lang,attr,omitempty"`
}

// RemoteID represents a remote identifier for a package.
// Supported types: bitbucket, codeberg, cpan, cpan-module, cpe, cran, ctan, freedesktop-gitlab,
// gentoo, github, gitlab, gnome-gitlab, google-code, hackage, heptapod, kde-invent,
// launchpad, osdn, pear, pecl, pypi, rubygems, savannah, savannah-nongnu,
// sourceforge, sourcehut, vim
type RemoteID struct {
	// Text of the remote identifier.
	Text string `xml:",innerxml"`
	// Type of the remote identifier.
	Type string `xml:"type,attr"`
}

// Pkg represents a cross-linking package.
// Note: This struct is not directly used in LongDescription to preserve mixed content via InnerXML,
// but is provided as part of the model definition.
type Pkg struct {
	// Text of the package.
	Text string `xml:",innerxml"`
}

// Cat represents a cross-linking category.
// Note: This struct is not directly used in LongDescription to preserve mixed content via InnerXML,
// but is provided as part of the model definition.
type Cat struct {
	// Text of the category.
	Text string `xml:",innerxml"`
}

// Email represents an email address.
type Email struct {
	// Text of the email address.
	Text string `xml:",innerxml"`
}

// Name represents a name of a person or maintainer.
type Name struct {
	// Text of the name.
	Text string `xml:",innerxml"`
}

// Description represents a description of a maintainer or change.
type Description struct {
	// Text of the description.
	Text string `xml:",innerxml"`
}

// ParseMetadata parses a metadata.xml file and returns either a PkgMetadata or CatMetadata pointer (as interface{}), or an error.
func ParseMetadata(path string) (any, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	return ParseMetadataFromReader(f)
}

// ParseMetadataBytes parses metadata from a byte slice.
func ParseMetadataBytes(data []byte) (any, error) {
	return ParseMetadataFromReader(bytes.NewReader(data))
}

// ParseMetadataFromReader parses metadata from an io.Reader.
func ParseMetadataFromReader(r io.Reader) (any, error) {
	// We need to read the whole thing to peek or just try to unmarshal.
	// Since we don't know if it is pkgmetadata or catmetadata, we can decode into a struct that captures the root name.

	// Or we can just read it all into memory (it's small) and unmarshal.
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}

	// Try PkgMetadata
	var pkgMd PkgMetadata
	if err := xml.Unmarshal(data, &pkgMd); err == nil && pkgMd.XMLName.Local == "pkgmetadata" {
		return &pkgMd, nil
	}

	// Try CatMetadata
	var catMd CatMetadata
	if err := xml.Unmarshal(data, &catMd); err == nil && catMd.XMLName.Local == "catmetadata" {
		return &catMd, nil
	}

	return nil, fmt.Errorf("unknown metadata type or invalid XML")
}

// MarshalMetadata returns the canonical tab-indented XML for a package or category
// without the XML declaration, DOCTYPE or final newline. WriteMetadata includes those.
// The standard xml.Marshal and xml.MarshalIndent emit the same comments but do not
// automatically indent them. Nested XML and comment text are left unchanged.
func MarshalMetadata(data any) ([]byte, error) {
	b, err := xml.MarshalIndent(data, "", "\t")
	if err != nil || len(b) == 0 {
		return b, err
	}

	// The metadata model emits direct child comments immediately after the root
	// start tag. Insert layout whitespace only at those token boundaries, keeping
	// the original encoder output for everything else (including mixed content).
	d := xml.NewDecoder(bytes.NewReader(b))
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	pos := int(d.InputOffset())
	if !bytes.HasPrefix(b[pos:], []byte("<!--")) {
		return b, nil
	}
	var out bytes.Buffer
	out.Write(b[:pos])
	for bytes.HasPrefix(b[pos:], []byte("<!--")) {
		if _, err := d.Token(); err != nil {
			return nil, err
		}
		end := int(d.InputOffset())
		out.WriteString("\n\t")
		out.Write(b[pos:end])
		pos = end
	}
	// A comment-only document has no element to cause the standard encoder
	// to indent the closing tag.
	if bytes.HasPrefix(b[pos:], []byte("</")) {
		out.WriteByte('\n')
	}
	out.Write(b[pos:])
	return out.Bytes(), nil
}

// WriteMetadata writes the metadata to a file with proper headers.
func WriteMetadata(path string, data any) error {
	var output []byte
	output = append(output, []byte(xml.Header)...)

	var docType string
	switch data.(type) {
	case *PkgMetadata:
		docType = "<!DOCTYPE pkgmetadata SYSTEM \"http://www.gentoo.org/dtd/metadata.dtd\">\n"
	case *CatMetadata:
		docType = "<!DOCTYPE catmetadata SYSTEM \"http://www.gentoo.org/dtd/metadata.dtd\">\n"
	default:
		return fmt.Errorf("unknown metadata type")
	}
	output = append(output, []byte(docType)...)

	b, err := MarshalMetadata(data)
	if err != nil {
		return err
	}
	output = append(output, b...)
	output = append(output, '\n')

	return os.WriteFile(path, output, 0644)
}
