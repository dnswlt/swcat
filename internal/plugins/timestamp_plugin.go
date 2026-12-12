package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/dnswlt/swcat/internal/catalog"
	"gopkg.in/yaml.v3"
)

const (
	AnnotPluginsUpdateTime = "swcat-plugins/update-time"
)

// TimestampPlugin writes the current time to an entity as a status
// observation. It takes no configuration and is mostly useful for testing the
// plugin machinery.
type TimestampPlugin struct{}

func newTimestampPlugin(name string, specYaml *yaml.Node) (TimestampPlugin, error) {
	return TimestampPlugin{}, nil
}

func (t TimestampPlugin) Execute(ctx context.Context, entity catalog.Entity, args *PluginArgs) (*PluginResult, error) {
	now := time.Now().UTC()
	value, err := json.Marshal(now)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal timestamp: %w", err)
	}
	return &PluginResult{
		Observations: map[string]catalog.Observation{
			AnnotPluginsUpdateTime: {
				Value:     value,
				Producer:  "TimestampPlugin",
				UpdatedAt: now,
			},
		},
	}, nil
}
