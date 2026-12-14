package svg

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"gopkg.in/yaml.v3"
)

func TestColorStringUnmarshalYAML(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    ColorString
		wantErr bool
	}{
		{"ValidHexLower", `"#abcdef"`, "#abcdef", false},
		{"ValidHexUpper", `"#ABCDEF"`, "#ABCDEF", false},
		{"ValidColorName", `"white"`, "white", false},
		{"MixedCaseColorName", `"Blue"`, "Blue", false},
		{"Whitespace", `"#abcdef "`, "", true},
		{"InvalidShortHex", `"#fff"`, "", true},
		{"InvalidCharInHex", `"#gggggg"`, "", true},
		{"NumberInColorName", `"red1"`, "", true},
		{"NonStringScalar", `123`, "", true}, // YAML will decode this as non-scalar
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c ColorString
			err := yaml.Unmarshal([]byte(tt.input), &c)
			if (err != nil) != tt.wantErr {
				t.Fatalf("expected error: %v, got: %v", tt.wantErr, err)
			}
			if !tt.wantErr && c != tt.want {
				t.Errorf("expected: %q, got: %q", tt.want, c)
			}
		})
	}
}

func TestStereotypeLabelsUnmarshalYAML(t *testing.T) {
	input := `
stereotypeLabels:
  - foobar.dev/language
  - label: launched-with
    prefix: "since "
  - label: retired-with
`
	var c Config
	if err := yaml.Unmarshal([]byte(input), &c); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	want := []StereotypeLabel{
		{Label: "foobar.dev/language"},
		{Label: "launched-with", Prefix: "since "},
		{Label: "retired-with"},
	}
	if diff := cmp.Diff(want, c.StereotypeLabels); diff != "" {
		t.Errorf("unexpected stereotype labels (-want +got):\n%s", diff)
	}
}

func TestStereotypeLabelsUnmarshalYAMLErrors(t *testing.T) {
	tests := map[string]string{
		"EmptyKey":       "stereotypeLabels:\n  - \"\"\n",
		"MappingNoLabel": "stereotypeLabels:\n  - prefix: \"since \"\n",
		"MappingEmpty":   "stereotypeLabels:\n  - label: \"\"\n",
		"Sequence":       "stereotypeLabels:\n  - [a]\n",
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			var c Config
			if err := yaml.Unmarshal([]byte(input), &c); err == nil {
				t.Errorf("Unmarshal succeeded, want an error")
			} else if strings.Contains(err.Error(), "plain") {
				t.Errorf("error leaks the internal type name: %v", err)
			}
		})
	}
}
