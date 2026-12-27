package metadata_test

import (
	"testing"

	"github.com/arran4/g2"
	"github.com/arran4/g2/lints/metadata"
)

func TestMaintainerNeededLintRule(t *testing.T) {
	rule := &metadata.MaintainerNeededLintRule{}

	t.Run("Missing maintainer and missing comment", func(t *testing.T) {
		pkg := &g2.PackageData{
			Metadata: &g2.PkgMetadata{
				Maintainers: []g2.Maintainer{},
				Comments:    []string{},
			},
		}
		warnings := rule.Lint(".", pkg)
		if len(warnings) == 0 {
			t.Error("expected warning for missing maintainer-needed comment, got none")
		} else if warnings[0].RuleMetadata.ID != "MaintainerNeeded" {
			t.Errorf("expected MaintainerNeeded rule, got %s", warnings[0].RuleMetadata.ID)
		}
	})

	t.Run("Missing maintainer and has comment", func(t *testing.T) {
		pkg := &g2.PackageData{
			Metadata: &g2.PkgMetadata{
				Maintainers: []g2.Maintainer{},
				Comments:    []string{" maintainer-needed "},
			},
		}
		warnings := rule.Lint(".", pkg)
		if len(warnings) > 0 {
			t.Errorf("expected no warnings, got %v", warnings)
		}
	})

	t.Run("Has maintainer and has comment", func(t *testing.T) {
		pkg := &g2.PackageData{
			Metadata: &g2.PkgMetadata{
				Maintainers: []g2.Maintainer{
					{Email: "dev@example.com"},
				},
				Comments: []string{" maintainer-needed "},
			},
		}
		warnings := rule.Lint(".", pkg)
		if len(warnings) == 0 {
			t.Error("expected warning for unneeded maintainer-needed comment, got none")
		} else if warnings[0].RuleMetadata.ID != "MaintainerNeeded" {
			t.Errorf("expected MaintainerNeeded rule, got %s", warnings[0].RuleMetadata.ID)
		}
	})

	t.Run("Has maintainer and no comment", func(t *testing.T) {
		pkg := &g2.PackageData{
			Metadata: &g2.PkgMetadata{
				Maintainers: []g2.Maintainer{
					{Email: "dev@example.com"},
				},
				Comments: []string{},
			},
		}
		warnings := rule.Lint(".", pkg)
		if len(warnings) > 0 {
			t.Errorf("expected no warnings, got %v", warnings)
		}
	})
}

func TestMaintainerNeededLintRuleParsedMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"no maintainer with comment", "<!-- maintainer-needed -->", 0},
		{"no maintainer no comment", "", 1},
		{"maintainer with stale comment", "<!-- maintainer-needed --><maintainer><email>dev@example.com</email></maintainer>", 1},
		{"maintainer no comment", "<maintainer><email>dev@example.com</email></maintainer>", 0},
		{"nested note not a package comment", "<longdescription>Text <!-- maintainer-needed --></longdescription>", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := g2.ParseMetadataBytes([]byte("<pkgmetadata>" + tc.body + "</pkgmetadata>"))
			if err != nil {
				t.Fatal(err)
			}
			pkg := &g2.PackageData{Metadata: parsed.(*g2.PkgMetadata)}
			got := (&metadata.MaintainerNeededLintRule{}).Lint(".", pkg)
			if len(got) != tc.want {
				t.Fatalf("got %v, want %d findings", got, tc.want)
			}
		})
	}
}
