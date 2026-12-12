package plugins

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/jfrog"
	"github.com/dnswlt/swcat/internal/query"
	"github.com/dnswlt/swcat/internal/repo"
	"gopkg.in/yaml.v3"
)

var (
	// Used by plugin constructors to indicate that the plugin cannot be activated,
	// typically due to missing service dependencies.
	// The plugin registry will not fail when seeing this error, but disable the plugin.
	ErrPreconditionFailed = errors.New("precondition failed")
)

// Definition defines the YAML structure of a plugin definition.
type Definition struct {
	Kind    string `yaml:"kind"`
	Trigger string `yaml:"trigger"`
	Inhibit string `yaml:"inhibit"`
	// Spec contains an arbitrary YAML subtree with plugin-specific configuration.
	// Each plugin will decode Spec into its own config struct.
	Spec yaml.Node `yaml:"spec"`
}

// Config is the top-level YAML node, i.e. the thing that is read from plugins.yml.
type Config struct {
	Plugins   map[string]*Definition `yaml:"plugins"`
	Scheduler SchedulerConfig        `yaml:"scheduler"`
}

// Trigger combines a plugin with the conditions under which it should be executed.
type Trigger struct {
	// The condition under which this Trigger should activate.
	condition *query.Evaluator
	// The condition that blocks this Trigger from being activated.
	inhibitCondition *query.Evaluator
	// The plugin that should be executed if the trigger activates.
	plugin Plugin
}

// PluginResult is the return type of individual plugin executions.
type PluginResult struct {
	// Annotations that this plugin generated for an enitity.
	// The value type can be anything, but must be JSON marshallable,
	// which is how the annotation is represented in actual entity
	// annotations downstream.
	Annotations map[string]any

	// Observations about the current status of an entity.
	// These get added to the entity's .Status field and represent
	// "live" data.
	Observations map[string]catalog.Observation

	// RemovedObservations lists observation keys that should be cleared from
	// the entity's status. Used by plugins to retract previously-emitted
	// observations (e.g. lint findings that no longer apply).
	RemovedObservations []string

	// An optional additional return value that the plugin returns to its caller.
	ReturnValue any
}

// RunResult is the aggregated result of running all matching plugins for a single entity.
type RunResult struct {
	// Annotations aggregated from all plugins.
	// The value type can be anything, but must be JSON marshallable,
	// since they are persisted as sidecar extensions.
	Annotations map[string]any

	// Observations aggregated from all plugins, to be applied to the
	// entity's Status field.
	Observations map[string]catalog.Observation

	// RemovedObservations aggregated from all plugins, to be cleared from
	// the entity's Status field before Observations are merged in.
	RemovedObservations []string
}

// PluginArgs contains the arguments passed to any plugin execution.
type PluginArgs struct {
	// The registry which initiated the plugin execution.
	Registry *Registry

	// The repository holding all catalog entities.
	// This allows plugins to retrieve information about other entities
	// than the one for which the plugin is executed.
	Repository *repo.Repository

	// The base directory under which the plugin should create subfolders,
	// in case it generates output files for downstream plugins to use.
	//
	// TempDir itself gets entirely removed up by the plugin registry
	// after all plugins have executed.
	TempDir string

	// Additional arguments passed from the calling plugin or registry.
	Args map[string]any
}

// RepositoryProvider is the interface used by Registry to obtain the current entity repository.
type RepositoryProvider interface {
	GetRepository() *repo.Repository
}

// Plugin in the interface that any plugin implementation must satisfy.
type Plugin interface {
	Execute(ctx context.Context, entity catalog.Entity, args *PluginArgs) (*PluginResult, error)
}

type Services struct {
	JFrogClient jfrog.Client
}

// Registry is the class used by clients of the plugins package to manage and execute plugins.
type Registry struct {
	config   *Config
	triggers map[string]*Trigger
	services Services
}

// FilesReturnValue is the interface for plugin return values that contain
// a bunch of result files (typically generated or retrieved by the plugin).
type FilesReturnValue interface {
	Files() []string
}

// EmptyArgs returns a copy of this instance with an empty Args map.
func (a *PluginArgs) EmptyArgs() *PluginArgs {
	return &PluginArgs{
		Registry:   a.Registry,
		Repository: a.Repository,
		TempDir:    a.TempDir,
	}
}

// ParseConfig parses plugins config from YAML bytes, expanding ${VAR} and
// ${VAR:-default} environment variable references.
func ParseConfig(data []byte) (*Config, error) {
	expanded := os.Expand(string(data), func(k string) string {
		if key, def, found := strings.Cut(k, ":-"); found {
			val := os.Getenv(key)
			if val == "" {
				return def
			}
			return val
		}
		return os.Getenv(k)
	})

	var config Config
	strictDec := yaml.NewDecoder(strings.NewReader(expanded))
	strictDec.KnownFields(true)
	if err := strictDec.Decode(&config); err != nil {
		log.Printf("WARNING: strict parse of plugins config failed, retrying leniently: %v", err)
		config = Config{}
		if err := yaml.Unmarshal([]byte(expanded), &config); err != nil {
			return nil, fmt.Errorf("failed to parse plugins config: %w", err)
		}
	}
	return &config, nil
}

func ReadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read plugins config: %w", err)
	}
	return ParseConfig(data)
}

// NewRegistry creates a new registry and registers all plugins configured in the given config.
func NewRegistry(config *Config, services Services) (*Registry, error) {
	r := &Registry{
		config:   config,
		triggers: make(map[string]*Trigger),
		services: services,
	}

	for n, c := range config.Plugins {
		if err := r.registerPlugin(n, c); err != nil {
			return nil, err
		}
	}

	return r, nil
}

// Matches reports whether the plugin should run for e. The resolver is the
// catalog that e belongs to, against which relationship predicates are evaluated.
func (t *Trigger) Matches(e catalog.Entity, resolver catalog.Resolver) bool {
	if t.condition == nil {
		return false // No trigger condition => never trigger
	}
	if !t.condition.Matches(e, resolver) {
		return false
	}
	return t.inhibitCondition == nil || !t.inhibitCondition.Matches(e, resolver)
}

// MatchingPlugins returns the names of the plugins that should run for e,
// with predicates evaluated against the catalog that resolver gives access to.
func (r *Registry) MatchingPlugins(e catalog.Entity, resolver catalog.Resolver) []string {
	var keys []string
	for name, trigger := range r.triggers {
		if trigger.Matches(e, resolver) {
			keys = append(keys, name)
		}
	}
	return keys
}

// SchedulerConfig returns the scheduler config loaded from the plugins config file.
func (r *Registry) SchedulerConfig() SchedulerConfig {
	return r.config.Scheduler
}

// Plugins returns a list of names of all registered plugins.
func (r *Registry) Plugins() []string {
	keys := make([]string, 0, len(r.triggers))
	for k := range r.triggers {
		keys = append(keys, k)
	}
	return keys
}

func (r *Registry) Run(ctx context.Context, repoProvider RepositoryProvider, e catalog.Entity) (*RunResult, error) {
	repository := repoProvider.GetRepository()
	if repository == nil {
		// Checked here: as a catalog.Resolver, a nil *Repository would not be nil.
		return nil, fmt.Errorf("no catalog available to run plugins for %s", e.GetRef())
	}
	matching := r.MatchingPlugins(e, repository)

	var tempDir string
	defer func() {
		if tempDir == "" {
			return
		}
		if err := os.RemoveAll(tempDir); err != nil {
			log.Printf("Failed to delete plugin temp dir %s: %v", tempDir, err)
		}
	}()

	annotations := make(map[string]any)
	observations := make(map[string]catalog.Observation)
	removedObservations := make(map[string]struct{})
	execFunc := func(name string, p Plugin) error {
		if tempDir == "" {
			// Lazily create a shared temp dir on the first triggering plugin,
			// so subsequent plugins in this run can see each other's files.
			dir, err := os.MkdirTemp("", "swcat-plugins")
			if err != nil {
				return fmt.Errorf("failed to create temp dir for plugin runs: %w", err)
			}
			tempDir = dir
		}
		log.Printf("Executing plugin %s for %s", name, e.GetRef().String())
		res, err := p.Execute(ctx, e, &PluginArgs{
			Registry:   r,
			Repository: repository,
			TempDir:    tempDir,
		})
		if err != nil {
			return fmt.Errorf("failed to execute plugin %s: %v", name, err)
		}
		if len(res.Annotations) > 0 {
			maps.Copy(annotations, res.Annotations)
		}
		if (len(res.Observations) > 0 || len(res.RemovedObservations) > 0) && !catalog.HasStatus(e) {
			// Fail rather than report success: the observations would be dropped.
			return fmt.Errorf("plugin %s returned status observations, but %s entities cannot hold any", name, e.GetKind())
		}
		// Apply this plugin's removals first, then its writes — a plugin that
		// both removes and writes the same key (a refresh) ends up with the
		// write. Across plugins, last-writer-wins for the same key.
		for _, k := range res.RemovedObservations {
			delete(observations, k)
			removedObservations[k] = struct{}{}
		}
		for k, v := range res.Observations {
			observations[k] = v
			delete(removedObservations, k)
		}
		return nil
	}
	for _, name := range matching {
		err := execFunc(name, r.triggers[name].plugin)
		if err != nil {
			// TODO: Proceed after plugin failure - we expect it will be quite common
			// for individual plugins to fail on some entities, while other succeed.
			// log.Printf("Plugin %s failed on entity %v: %v", n, e.GetRef(), err)
			// Needs some thought - users should still see something in the UI if there were errors.
			return nil, err
		}
	}
	if len(annotations) > 0 {
		keys := slices.Sorted(maps.Keys(annotations))
		log.Printf("Collected annotations for entity %s: %v", e.GetRef().String(), keys)
	}
	if len(observations) > 0 {
		keys := slices.Sorted(maps.Keys(observations))
		log.Printf("Collected observations for entity %s: %v", e.GetRef().String(), keys)
	}
	var removed []string
	if len(removedObservations) > 0 {
		removed = slices.Sorted(maps.Keys(removedObservations))
	}
	return &RunResult{
		Annotations:         annotations,
		Observations:        observations,
		RemovedObservations: removed,
	}, nil
}

func (r *Registry) registerPlugin(name string, def *Definition) error {
	if _, ok := r.triggers[name]; ok {
		return fmt.Errorf("multiple definitions for plugin %s", name)
	}

	trigger := &Trigger{}

	switch def.Kind {
	case "TimestampPlugin":
		// Configuring TimestampPlugin explicitly is mostly useful for plugin testing
		p, err := newTimestampPlugin(name, &def.Spec)
		if err != nil {
			return fmt.Errorf("failed to create TimestampPlugin %s: %w", name, err)
		}
		trigger.plugin = p
	case "AsyncAPIImporterPlugin":
		p, err := newAsyncAPIImporterPlugin(name, &def.Spec, r.services.JFrogClient)
		if errors.Is(err, ErrPreconditionFailed) {
			log.Printf("Plugin %s (%s) disabled: %v", name, def.Kind, err)
			return nil // Not a hard error, just disable the plugin
		} else if err != nil {
			return fmt.Errorf("failed to create %s %s: %w", def.Kind, name, err)
		}
		trigger.plugin = p
	case "GRPCPlugin":
		p, err := newGRPCPlugin(name, &def.Spec)
		if err != nil {
			return fmt.Errorf("failed to create GRPCPlugin %s: %w", name, err)
		}
		trigger.plugin = p
	case "JFrogXrayPlugin":
		p, err := NewJFrogXrayBOMPlugin(name, &def.Spec, r.services.JFrogClient)
		if errors.Is(err, ErrPreconditionFailed) {
			log.Printf("Plugin %s (%s) disabled: %v", name, def.Kind, err)
			return nil // Not a hard error, just disable the plugin
		} else if err != nil {
			return fmt.Errorf("failed to create %s %s: %w", def.Kind, name, err)
		}
		trigger.plugin = p
	default:
		return fmt.Errorf("invalid plugin kind %s for plugin %s", def.Kind, name)
	}

	if def.Trigger != "" {
		condition, err := query.Compile(def.Trigger)
		if err != nil {
			return fmt.Errorf("invalid trigger expression for plugin %s: %v", name, err)
		}
		trigger.condition = condition
	}
	if def.Inhibit != "" {
		inhibit, err := query.Compile(def.Inhibit)
		if err != nil {
			return fmt.Errorf("invalid inhibit expression for plugin %s: %v", name, err)
		}
		trigger.inhibitCondition = inhibit
	}

	r.triggers[name] = trigger
	return nil
}
