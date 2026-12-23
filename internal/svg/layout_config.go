package svg

import (
	"fmt"
	"regexp"

	"gopkg.in/yaml.v3"
)

// ColorString represents valid strings for color names ("white") or hex codes ("#f7f7f7").
type ColorString string

type NodeColorsConfig struct {
	Labels map[string]map[string]ColorString `yaml:"labels"`
	Types  map[string]ColorString            `yaml:"types"`
}

// Config configures how diagrams look. Its zero value is ready to use.
type Config struct {
	// Labels whose values should be displayed as <<stereotypes>> in node labels.
	StereotypeLabels []StereotypeLabel `yaml:"stereotypeLabels"`
	// Maps label keys and label values to node colors.
	// Can be used to override the default node colors per label value.
	NodeColors NodeColorsConfig `yaml:"nodeColors"`
	// Include the parent system in labels of component, resource, and API entities.
	ShowParentSystem bool `yaml:"showParentSystem"`
	// Include the API version in labelled references if specified and if no
	// explicit label is specified.
	ShowVersionAsLabel bool `yaml:"showVersionAsLabel"`
	// Minimum edge length (graphviz minlen) for standard graph views.
	// If not positive, 3 is used.
	NormalEdgeMinLen int `yaml:"normalEdgeMinLen"`
	// Minimum edge length (graphviz minlen) for dense graph views (system
	// internal, ad-hoc, a component with expanded APIs). If not positive, 1 is
	// used.
	CompactEdgeMinLen int `yaml:"compactEdgeMinLen"`
	// Number of providers up to which the neighbors view of a component draws
	// those of an API it consumes. A single box stands for more. The limit is
	// low, since who consumes an API depends on the API rather than on which of
	// its providers answers. If not positive, 3 is used.
	NeighborsMaxProviders int `yaml:"neighborsMaxProviders"`
	// The same for the consumers of an API the component provides. They matter
	// more, since a change of the component affects them. If not positive,
	// 10 is used.
	NeighborsMaxConsumers int `yaml:"neighborsMaxConsumers"`
}

// withDefaults returns c with the defaults filled in. NewRenderer calls it, so
// nothing that creates a Config has to.
func (c Config) withDefaults() Config {
	setDefault := func(v *int, def int) {
		if *v <= 0 {
			*v = def
		}
	}
	setDefault(&c.NormalEdgeMinLen, 3)
	setDefault(&c.CompactEdgeMinLen, 1)
	setDefault(&c.NeighborsMaxProviders, 3)
	setDefault(&c.NeighborsMaxConsumers, 10)
	return c
}

// StereotypeLabel names a label whose value is shown as a «stereotype».
// In YAML it is either the label key alone or a mapping with a prefix, which
// tells apart labels with similar values (two versions, say) without spelling
// out their keys.
type StereotypeLabel struct {
	Label  string `yaml:"label"`
	Prefix string `yaml:"prefix"`
}

func (s *StereotypeLabel) UnmarshalYAML(value *yaml.Node) error {
	var lbl StereotypeLabel
	switch value.Kind {
	case yaml.ScalarNode:
		lbl.Label = value.Value
	case yaml.MappingNode:
		type plain StereotypeLabel // without this method, to decode the fields
		if err := value.Decode((*plain)(&lbl)); err != nil {
			return err
		}
	default:
		return fmt.Errorf("line %d: stereotype label must be a label key or a mapping", value.Line)
	}
	if lbl.Label == "" {
		return fmt.Errorf("line %d: stereotype label has no label key", value.Line)
	}
	*s = lbl
	return nil
}

var (
	colorStringRegex = regexp.MustCompile(`(?i)^(#[0-9a-f]{6}|[a-z]+)$`)
)

// UnmarshalYAML implements the yaml.Unmarshaler interface for ColorString.
// It supports simple color strings (a-z+) and hex codes ("#f7f7f7").
func (s *ColorString) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode {
		return fmt.Errorf("color string must be a string scalar, but got %s", value.Tag)
	}

	if !colorStringRegex.MatchString(value.Value) {
		return fmt.Errorf("invalid color string '%s'", value.Value)
	}

	*s = ColorString(value.Value)
	return nil
}
