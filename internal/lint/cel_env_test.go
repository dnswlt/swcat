package lint

import (
	"strings"
	"testing"

	"github.com/dnswlt/swcat/internal/catalog"
)

func componentWithAnnotation(key, value string) *catalog.Component {
	return &catalog.Component{
		Metadata: &catalog.Metadata{
			Name:        "test",
			Annotations: map[string]string{key: value},
		},
		Spec: &catalog.ComponentSpec{Type: "service"},
	}
}

func TestCELJSON(t *testing.T) {
	const key = "example.com/environments"
	const v = `metadata.annotations["example.com/environments"]`

	tests := []struct {
		name  string
		check string
		value string
		want  bool
	}{
		{"valid", `json.valid(` + v + `)`, `[{"name": "prod"}]`, true},
		{"valid scalar", `json.valid(` + v + `)`, `"prod"`, true},
		{"invalid", `json.valid(` + v + `)`, `[{"name": prod}]`, false},
		{"invalid empty", `json.valid(` + v + `)`, ``, false},
		{"number beyond float64", `json.valid(` + v + `)`, `{"n": 1e400}`, false},
		{"guard absorbs decode error", `json.valid(` + v + `) && json.decode(` + v + `).size() > 0`, `{`, false},
		{"list of objects", `cel.bind(envs, json.decode(` + v + `),
			type(envs) == list && envs.all(e, type(e) == map && has(e.name) && type(e.name) == string))`,
			`[{"name": "test"}, {"name": "prod"}]`, true},
		{"object is not a list", `type(json.decode(` + v + `)) == list`, `{"name": "prod"}`, false},
		{"missing field", `json.decode(` + v + `).all(e, has(e.host))`, `[{"name": "prod"}]`, false},
		{"optional field", `json.decode(` + v + `).all(e, e.?port.orValue(80) == 80)`, `[{"name": "prod"}]`, true},
		{"numbers are doubles", `cel.bind(p, json.decode(` + v + `)[0].port, type(p) == double && p == 8080)`, `[{"port": 8080}]`, true},
		{"null", `json.decode(` + v + `).host == null`, `{"host": null}`, true},
		{"nested", `json.decode(` + v + `).a.b[1] == "y"`, `{"a": {"b": ["x", "y"]}}`, true},
		{"bool", `json.decode(` + v + `).enabled`, `{"enabled": true}`, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			linter, err := NewLinter(&Config{
				CELRules: []Rule{{Name: "json", Check: tt.check, Message: "bad JSON"}},
			})
			if err != nil {
				t.Fatalf("NewLinter: %v", err)
			}
			findings := linter.Lint(componentWithAnnotation(key, tt.value))
			if tt.want && len(findings) != 0 {
				t.Errorf("check %s on %s: got findings %v, want none", tt.check, tt.value, findings)
			}
			// A false check, not one that fails with an error: an error
			// would append its text to the message.
			if !tt.want && (len(findings) != 1 || findings[0].Message != "bad JSON") {
				t.Errorf("check %s on %s: got findings %v, want one with message %q", tt.check, tt.value, findings, "bad JSON")
			}
		})
	}
}

func TestEvaluationErrorKeepsSeverity(t *testing.T) {
	linter, err := NewLinter(&Config{
		CELRules: []Rule{{
			Name:     "envs",
			Severity: SeverityWarn,
			Check:    `json.decode(metadata.annotations["example.com/environments"]).size() > 0`,
			Message:  "environments must be a JSON list",
		}},
	})
	if err != nil {
		t.Fatalf("NewLinter: %v", err)
	}

	findings := linter.Lint(componentWithAnnotation("example.com/environments", `[{"name": prod}]`))
	if len(findings) != 1 {
		t.Fatalf("got %d findings, want 1: %v", len(findings), findings)
	}
	f := findings[0]
	if f.Severity != SeverityWarn {
		t.Errorf("got severity %q, want %q", f.Severity, SeverityWarn)
	}
	if !strings.HasPrefix(f.Message, "environments must be a JSON list (evaluation error: json.decode: invalid JSON:") {
		t.Errorf("got message %q", f.Message)
	}
}

func TestEvaluationErrorWithoutMessage(t *testing.T) {
	linter, err := NewLinter(&Config{
		CELRules: []Rule{{Name: "envs", Check: `json.decode(metadata.annotations["example.com/environments"]).size() > 0`}},
	})
	if err != nil {
		t.Fatalf("NewLinter: %v", err)
	}

	findings := linter.Lint(componentWithAnnotation("example.com/environments", `{`))
	if len(findings) != 1 {
		t.Fatalf("got %d findings, want 1: %v", len(findings), findings)
	}
	if msg := findings[0].Message; !strings.HasPrefix(msg, "Evaluation error: json.decode:") {
		t.Errorf("got message %q", msg)
	}
}
