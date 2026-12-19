package lint

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/dnswlt/swcat/internal/api"
	"github.com/dnswlt/swcat/internal/catalog"
	catalog_pb "github.com/dnswlt/swcat/internal/catalog/pb"
	"github.com/google/cel-go/cel"
	"gopkg.in/yaml.v3"
)

type Severity string

const (
	SeverityError Severity = "error"
	SeverityWarn  Severity = "warn"
	SeverityInfo  Severity = "info"
)

// Rule defines a single CEL-based linting rule evaluated against catalog entities.
type Rule struct {
	// Name is a unique identifier for the rule.
	Name string `yaml:"name"`

	// Severity indicates the importance of the rule.
	// Defaults to "error" if unset.
	Severity Severity `yaml:"severity"`

	// Condition is an optional CEL expression.
	// If present, the rule is only evaluated if the condition returns true.
	Condition string `yaml:"condition,omitempty"`

	// Check is the CEL expression that validates the entity.
	// If it returns false or fails with an error, the rule is considered violated.
	Check string `yaml:"check"`

	// Message is the error message displayed when the check fails.
	Message string `yaml:"message"`
}

// CustomCheckFunc is a Go function that performs complex validation on an entity.
// It may return multiple findings, each with its own message and severity.
type CustomCheckFunc func(rule CustomRule, e *catalog_pb.Entity) []Finding

// CustomRule wires a registered CustomCheckFunc into the linter by name.
type CustomRule struct {
	// Name is a unique identifier for the rule, used in findings.
	Name string `yaml:"name"`

	// Severity indicates the importance of the rule.
	// If set, it overrides the severity of all findings returned by the function.
	Severity Severity `yaml:"severity,omitempty"`

	// Condition is an optional CEL expression.
	// If present, the rule is only evaluated if the condition returns true.
	Condition string `yaml:"condition,omitempty"`

	// Func is the key under which the CustomCheckFunc was registered.
	Func string `yaml:"func"`

	Params map[string]string `yaml:"params"`
}

// Config represents the linting configuration, typically loaded from a lint.yaml file.
type Config struct {
	// CELRules are evaluated via CEL expressions against every entity (use
	// condition to restrict to specific kinds).
	CELRules []Rule `yaml:"celRules,omitempty"`

	// If true, the linter will check the status of all entities for
	// "swcat-lint/finding-*" observations and report those as findings.
	CheckStatus bool `yaml:"checkStatus"`

	// If true, the linter will, for each Component, compare the dependencies
	// implied by its observed endpoints (status observations under
	// "swcat-endpoints/*") against its actual neighbors (declared dependencies
	// and components reachable through a shared API) and report observed
	// dependencies that are not reflected in the catalog as findings. See checkDependencyCandidates. This check needs a
	// resolver (see Linter.LintWithResolver) and is skipped without one.
	CheckDependencyCandidates bool `yaml:"checkDependencyCandidates"`

	// ReportedGroups is an optional list of group names (qualified names).
	// If set, the lint report will only show these groups as individual cards.
	// Findings for entities owned by other groups will be grouped under "Others".
	ReportedGroups []string `yaml:"reportedGroups,omitempty"`
}

// ParseConfig parses the linting configuration from YAML bytes.
// Unknown keys (such as legacy scan settings) are ignored so older git refs
// keep loading. An empty or comment-only document yields an empty Config.
func ParseConfig(yamlData []byte) (*Config, error) {
	dec := yaml.NewDecoder(bytes.NewReader(yamlData))
	var config Config
	if err := dec.Decode(&config); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("invalid lint configuration YAML: %w", err)
	}

	return &config, nil
}

// Finding represents a single rule violation.
type Finding struct {
	RuleName string
	Severity Severity
	Message  string
}

type compiledRule struct {
	rule      Rule
	condition cel.Program
	check     cel.Program
}

// Linter provides efficient evaluation of rules against multiple entities.
type Linter struct {
	env            *cel.Env
	celRules       []compiledRule
	config         *Config
	reportedGroups []string // parsed/validated form of config.ReportedGroups
	groupWarnings  []string
	ruleWarnings   []string
}

// NewLinter creates a new Linter from the given configuration.
// CEL expressions are compiled once and cached for subsequent evaluations.
// Invalid reportedGroups entries and per-rule CEL compile errors are skipped
// and collected in Warnings() (and RuleWarnings() for skipped CEL rules) so
// valid rules still run.
func NewLinter(config *Config) (*Linter, error) {
	if config == nil {
		config = &Config{}
	}
	env, err := newCELEnv()
	if err != nil {
		return nil, fmt.Errorf("failed to create CEL environment: %v", err)
	}

	reportedGroups, groupWarnings := parseReportedGroups(config.ReportedGroups)

	l := &Linter{
		env:            env,
		config:         config,
		reportedGroups: reportedGroups,
		groupWarnings:  groupWarnings,
	}

	for _, r := range config.CELRules {
		cr, err := l.compileRule(r)
		if err != nil {
			l.ruleWarnings = append(l.ruleWarnings, err.Error())
			continue
		}
		l.celRules = append(l.celRules, cr)
	}

	return l, nil
}

func parseReportedGroups(groups []string) ([]string, []string) {
	var result []string
	var warnings []string
	for _, rg := range groups {
		// Use catalog.KindGroup as the default kind for parsing reported groups.
		r, err := catalog.ParseRefAs(catalog.KindGroup, rg)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("invalid group reference in reportedGroups %q: %v", rg, err))
			continue
		}
		result = append(result, r.QName())
	}
	return result, warnings
}

func (l *Linter) ReportedGroups() []string {
	if l == nil {
		return nil
	}
	return l.reportedGroups
}

// Warnings returns all non-fatal warnings collected when building this Linter
// (invalid reportedGroups entries and skipped CEL rules).
func (l *Linter) Warnings() []string {
	if l == nil || (len(l.groupWarnings) == 0 && len(l.ruleWarnings) == 0) {
		return nil
	}
	out := make([]string, 0, len(l.groupWarnings)+len(l.ruleWarnings))
	out = append(out, l.groupWarnings...)
	out = append(out, l.ruleWarnings...)
	return out
}

// RuleWarnings returns warnings for CEL rules that failed to compile and were
// skipped. Non-empty RuleWarnings means lint evaluation is incomplete.
func (l *Linter) RuleWarnings() []string {
	if l == nil {
		return nil
	}
	return l.ruleWarnings
}

func (l *Linter) NumRules() int {
	return len(l.celRules)
}

func (l *Linter) compileCondition(name, condition string) (cel.Program, error) {
	if condition == "" {
		return nil, nil
	}
	ast, iss := l.env.Compile(condition)
	if iss.Err() != nil {
		return nil, fmt.Errorf("rule %q: condition compilation failed: %v", name, iss.Err())
	}
	prog, err := l.env.Program(ast)
	if err != nil {
		return nil, fmt.Errorf("rule %q: condition program failed: %v", name, err)
	}
	return prog, nil
}

func (l *Linter) compileRule(r Rule) (compiledRule, error) {
	condition, err := l.compileCondition(r.Name, r.Condition)
	if err != nil {
		return compiledRule{}, err
	}

	ast, iss := l.env.Compile(r.Check)
	if iss.Err() != nil {
		return compiledRule{}, fmt.Errorf("rule %q: check compilation failed: %v", r.Name, iss.Err())
	}
	check, err := l.env.Program(ast)
	if err != nil {
		return compiledRule{}, fmt.Errorf("rule %q: check program failed: %v", r.Name, err)
	}

	return compiledRule{
		rule:      r,
		condition: condition,
		check:     check,
	}, nil
}

// Lint evaluates all applicable per-entity rules against the given entity.
// Graph-based checks that require resolving references (the dependency-candidate
// check) are skipped; use LintWithResolver to enable them.
func (l *Linter) Lint(e catalog.Entity) []Finding {
	return l.LintWithResolver(e, nil)
}

// LintWithResolver evaluates all applicable rules against the given entity. When
// resolver is non-nil, graph-based checks (the dependency-candidate check) are
// also evaluated; resolver should be the repository the entity belongs to.
func (l *Linter) LintWithResolver(e catalog.Entity, resolver catalog.Resolver) []Finding {
	var findings []Finding

	if len(l.celRules) > 0 {
		pbe := catalog.ToPB(e)
		args := map[string]any{
			"kind":     pbe.Kind,
			"metadata": pbe.Metadata,
			"spec":     extractSpec(pbe),
		}

		for _, cr := range l.celRules {
			if !l.shouldEvaluate(cr.condition, args) {
				continue
			}
			findings = append(findings, l.evaluate(cr, args)...)
		}
	}

	if l.config.CheckStatus {
		findings = append(findings, CheckStatusLintFindings(e)...)
	}

	if l.config.CheckDependencyCandidates && resolver != nil {
		findings = append(findings, checkDependencyCandidates(e, resolver)...)
	}

	return findings
}

func (l *Linter) shouldEvaluate(condition cel.Program, args map[string]any) bool {
	if condition == nil {
		return true
	}
	out, _, err := condition.Eval(args)
	if err != nil {
		// Skip rule if condition evaluation fails.
		return false
	}
	return out.Value() == true
}

func (l *Linter) evaluate(cr compiledRule, args map[string]any) []Finding {
	severity := cr.rule.Severity
	if severity == "" {
		severity = SeverityError
	}

	out, _, err := cr.check.Eval(args)
	if err != nil {
		// A check that fails to evaluate (a missing map key, JSON that does not
		// parse) is a violation of the rule, at the rule's severity.
		msg := fmt.Sprintf("Evaluation error: %v", err)
		if cr.rule.Message != "" {
			msg = fmt.Sprintf("%s (evaluation error: %v)", cr.rule.Message, err)
		}
		return []Finding{
			{
				RuleName: cr.rule.Name,
				Severity: severity,
				Message:  msg,
			},
		}
	}

	if out.Value() != true {
		return []Finding{
			{
				RuleName: cr.rule.Name,
				Severity: severity,
				Message:  cr.rule.Message,
			},
		}
	}

	return nil
}

func extractSpec(e *catalog_pb.Entity) any {
	switch s := e.Spec.(type) {
	case *catalog_pb.Entity_DomainSpec:
		return s.DomainSpec
	case *catalog_pb.Entity_SystemSpec:
		return s.SystemSpec
	case *catalog_pb.Entity_ComponentSpec:
		return s.ComponentSpec
	case *catalog_pb.Entity_ResourceSpec:
		return s.ResourceSpec
	case *catalog_pb.Entity_ApiSpec:
		return s.ApiSpec
	case *catalog_pb.Entity_GroupSpec:
		return s.GroupSpec
	}
	return nil
}

// CheckStatusLintFindings is a built-in lint rule that checks for the existence of
// status observations whose key starts with "swcat-lint/finding-" and returns their contents as lint findings.
// If the observation's value is a JSON-encoded api.LintFinding, its message is used;
// otherwise, the raw observation value is returned as the finding message.
func CheckStatusLintFindings(e catalog.Entity) []Finding {
	status := e.GetStatus()
	if status == nil {
		return nil
	}

	var findings []Finding
	for name, obs := range status.Observations {
		if !strings.HasPrefix(name, "swcat-lint/finding-") {
			continue
		}
		f := Finding{
			RuleName: name,
			Severity: SeverityInfo,
		}
		// Try to parse observation value as a LintFinding.
		var finding api.LintFinding
		dec := json.NewDecoder(bytes.NewReader(obs.Value))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&finding); err == nil {
			f.Message = finding.Message
			if finding.Severity != "" {
				f.Severity = Severity(finding.Severity)
			}
		} else {
			// Not a structured finding message: use the whole text as message.
			f.Message = string(obs.Value)
		}
		findings = append(findings, f)
	}
	return findings
}
