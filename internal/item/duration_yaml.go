package item

import (
	"fmt"

	"go.yaml.in/yaml/v3"
)

// UnmarshalYAML lets config files write durations as 3d or 1d12h.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: want a duration like 3d", n.Line)
	}
	v, err := ParseDuration(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*d = v
	return nil
}

// MarshalYAML writes the friendly form.
func (d Duration) MarshalYAML() (any, error) { return d.String(), nil }
