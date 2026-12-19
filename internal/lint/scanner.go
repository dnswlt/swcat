package lint

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type DisplayLabel struct {
	Key   string `yaml:"key"`
	Label string `yaml:"label"`
}

// Regexp is a regexp.Regexp that unmarshals from a YAML string as a full match:
// the pattern is anchored with ^(?:...)$ so it must match the entire input.
type Regexp regexp.Regexp

// UnmarshalYAML compiles the YAML string value into a full-match regular expression.
func (r *Regexp) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	re, err := regexp.Compile("^(?:" + s + ")$")
	if err != nil {
		return fmt.Errorf("failed to compile regexp %q: %w", s, err)
	}
	*r = Regexp(*re)
	return nil
}

// MatchString reports whether s is fully matched by the regexp.
func (r *Regexp) MatchString(s string) bool {
	return (*regexp.Regexp)(r).MatchString(s)
}

// matchesAny reports whether s is matched by any of the given regexps.
func matchesAny(res []*Regexp, s string) bool {
	for _, re := range res {
		if re != nil && re.MatchString(s) {
			return true
		}
	}
	return false
}

// PrometheusConfig holds configuration for Prometheus workload scanning.
type PrometheusConfig struct {
	// Enabled controls whether the workload scan is active. Defaults to false.
	Enabled bool `yaml:"enabled"`
	// The PromQL instant query to run to find workloads.
	WorkloadsQuery string `yaml:"workloadsQuery"`
	// The name of the label that identifies the workload name (e.g. "app", "label_app").
	WorkloadNameLabel string `yaml:"workloadNameLabel"`
	// Labels from the query result to display in the UI.
	DisplayLabels []DisplayLabel `yaml:"displayLabels"`
	// Whether to show the numeric value of the metric in the UI.
	ShowMetrics bool `yaml:"showMetrics"`
	// ExcludedWorkloads lists regular expressions matching workload names to
	// ignore. Each pattern must match the whole workload name, not a substring.
	ExcludedWorkloads []*Regexp `yaml:"excludedWorkloads,omitempty"`
	// WorkloadNameAnnotation is the catalog annotation used to match workload names.
	// Defaults to catalog.AnnotKubeName if empty.
	WorkloadNameAnnotation string `yaml:"workloadNameAnnotation,omitempty"`
}

// KubeConfig holds configuration for Kubernetes workload scanning.
type KubeConfig struct {
	// Enabled controls whether the workload scan is active. Defaults to false.
	Enabled bool `yaml:"enabled"`
	// ExcludedWorkloads lists regular expressions matching workload names to
	// ignore across all namespaces. Each pattern must match the whole workload
	// name, not a substring.
	ExcludedWorkloads []*Regexp `yaml:"excludedWorkloads,omitempty"`
}

// BitbucketPathQuery configures a single Bitbucket scan for a specific
// file by full path or pattern.
type BitbucketPathQuery struct {
	// The kind of entity expected to find with the query.
	// Must be one of ("Component", "API").
	Kind string `yaml:"kind"`
	// The full path relative to the repository root of the file to look for.
	// Example: "/src/main/resources/asyncapi.yaml".
	// The leading "/" is optional, the path is always interpreted as starting
	// from the repository root.
	Path string `yaml:"path"`
	// A regular expression to match against *all* files in a repository.
	// If set, files in all repos mentioned in Repositories are fully listed
	// and matched against the regex. This is a potentially very expensive
	// operation, so use it carefully and only on selected repos.
	// The main use case for this is to support the scanning of monorepos.
	// The main reason it exists is that Bitbucket does not expose its Search API
	// publicly.
	// If PathRegex is set, Path must be empty.
	PathRegex string `yaml:"pathRegex"`

	// The names of repositories to apply this query to.
	// This filter should be set if PathRegex is set.
	Repositories []string `yaml:"repositories"`
}

// BitbucketConfig holds configuration for Bitbucket component and API scanning.
type BitbucketConfig struct {
	// Enabled controls whether the Bitbucket scan is active. Defaults to false.
	Enabled bool `yaml:"enabled"`
	// The list of projects to scan for files.
	Projects []string `yaml:"projects"`
	// List of regex patterns of repository names to exclude from the scan.
	ExcludedRepos []string `yaml:"excludedRepos"`
	// Queries to run to find potential missing Component or API entities.
	Queries []BitbucketPathQuery `yaml:"queries,omitempty"`
}

// ScanConfig holds server-wide settings for catalog scans that query live
// external systems (loaded from scans.yml, or via legacy fallback from the
// default ref's lint.yml).
type ScanConfig struct {
	// Kube holds configuration for Kubernetes workload scanning.
	Kube KubeConfig `yaml:"kube,omitempty"`

	// Prometheus holds configuration for Prometheus workload scanning.
	Prometheus PrometheusConfig `yaml:"prometheus,omitempty"`

	// Bitbucket holds configuration for Bitbucket component and API scanning.
	Bitbucket BitbucketConfig `yaml:"bitbucket,omitempty"`
}

// ParseScanConfig parses a scans.yml document strictly (rejecting unknown keys).
// An empty or comment-only document is treated as an empty ScanConfig.
func ParseScanConfig(yamlData []byte) (*ScanConfig, error) {
	dec := yaml.NewDecoder(bytes.NewReader(yamlData))
	dec.KnownFields(true)
	var cfg ScanConfig
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("invalid scan configuration YAML: %w", err)
	}
	return &cfg, nil
}

// ParseScanConfigLenient extracts scan keys from a legacy lint.yml document,
// ignoring unknown keys (such as celRules or reportedGroups). The second return
// value reports whether any scan keys ("kube", "prometheus", "bitbucket") were
// present in the YAML document, even if decoding their contents fails.
func ParseScanConfigLenient(yamlData []byte) (*ScanConfig, bool, error) {
	dec := yaml.NewDecoder(bytes.NewReader(yamlData))
	var raw struct {
		Kube       yaml.Node `yaml:"kube"`
		Prometheus yaml.Node `yaml:"prometheus"`
		Bitbucket  yaml.Node `yaml:"bitbucket"`
	}
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return nil, false, fmt.Errorf("invalid scan configuration YAML: %w", err)
	}
	hasKeys := raw.Kube.Kind != 0 || raw.Prometheus.Kind != 0 || raw.Bitbucket.Kind != 0
	cfg := &ScanConfig{}
	if raw.Kube.Kind != 0 {
		if err := raw.Kube.Decode(&cfg.Kube); err != nil {
			return nil, hasKeys, fmt.Errorf("invalid scan configuration YAML: %w", err)
		}
	}
	if raw.Prometheus.Kind != 0 {
		if err := raw.Prometheus.Decode(&cfg.Prometheus); err != nil {
			return nil, hasKeys, fmt.Errorf("invalid scan configuration YAML: %w", err)
		}
	}
	if raw.Bitbucket.Kind != 0 {
		if err := raw.Bitbucket.Decode(&cfg.Bitbucket); err != nil {
			return nil, hasKeys, fmt.Errorf("invalid scan configuration YAML: %w", err)
		}
	}
	return cfg, hasKeys, nil
}

// Scanner holds validated server-wide scan configuration and scan state (such
// as the Bitbucket file cache).
type Scanner struct {
	config  *ScanConfig
	bbCache bbFilesCache
}

// NewScanner validates the given ScanConfig and returns a Scanner.
func NewScanner(config *ScanConfig) (*Scanner, error) {
	if config == nil {
		config = &ScanConfig{}
	}

	for i, re := range config.Kube.ExcludedWorkloads {
		if re == nil {
			return nil, fmt.Errorf("kube.excludedWorkloads[%d] is null", i)
		}
	}
	for i, re := range config.Prometheus.ExcludedWorkloads {
		if re == nil {
			return nil, fmt.Errorf("prometheus.excludedWorkloads[%d] is null", i)
		}
	}

	if config.Bitbucket.Enabled {
		for _, r := range config.Bitbucket.ExcludedRepos {
			if _, err := regexp.Compile(r); err != nil {
				return nil, fmt.Errorf("invalid excludedRepos regex %q in bitbucket config: %v", r, err)
			}
		}
		for i, q := range config.Bitbucket.Queries {
			if l := strings.ToLower(q.Kind); l != "component" && l != "api" {
				return nil, fmt.Errorf("invalid kind in bitbucket queries: %q (must be component or api)", q.Kind)
			}
			if q.Path == "" && q.PathRegex == "" {
				return nil, fmt.Errorf("path and pathRegex are both empty in bitbucket.queries[%d]", i)
			} else if q.Path != "" && q.PathRegex != "" {
				return nil, fmt.Errorf("path and pathRegex are both set in bitbucket.queries[%d]", i)
			} else if q.PathRegex != "" {
				if _, err := regexp.Compile(q.PathRegex); err != nil {
					return nil, fmt.Errorf("invalid pathRegex in bitbucket.queries[%d]: %v", i, err)
				}
			}
		}
	}

	if config.Prometheus.Enabled {
		if strings.TrimSpace(config.Prometheus.WorkloadsQuery) == "" || config.Prometheus.WorkloadNameLabel == "" {
			return nil, fmt.Errorf("prometheus config is missing required fields [workloadsQuery, workloadNameLabel]")
		}
	}

	return &Scanner{config: config}, nil
}

func (s *Scanner) Kube() KubeConfig {
	if s == nil {
		return KubeConfig{}
	}
	return s.config.Kube
}

func (s *Scanner) Prometheus() PrometheusConfig {
	if s == nil {
		return PrometheusConfig{}
	}
	return s.config.Prometheus
}

func (s *Scanner) Bitbucket() BitbucketConfig {
	if s == nil {
		return BitbucketConfig{}
	}
	return s.config.Bitbucket
}

// IsExcludedKubeWorkload reports whether the given Kubernetes workload name
// matches any of the configured Kube.ExcludedWorkloads regexes.
func (s *Scanner) IsExcludedKubeWorkload(name string) bool {
	if s == nil {
		return false
	}
	return matchesAny(s.config.Kube.ExcludedWorkloads, name)
}

// IsExcludedPrometheusWorkload reports whether the given Prometheus workload name
// matches any of the configured Prometheus.ExcludedWorkloads regexes.
func (s *Scanner) IsExcludedPrometheusWorkload(name string) bool {
	if s == nil {
		return false
	}
	return matchesAny(s.config.Prometheus.ExcludedWorkloads, name)
}
