package lint

import (
	"strings"
	"testing"

	"github.com/dnswlt/swcat/internal/catalog"
)

func TestParseConfig_EmptyAndCommentOnly(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
	}{
		{"empty", ""},
		{"whitespace", "   \n  \n"},
		{"comment only", "# just a comment\n# another line\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ParseConfig([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("ParseConfig(%q): %v", tc.name, err)
			}
			l, err := NewLinter(cfg)
			if err != nil {
				t.Fatalf("NewLinter: %v", err)
			}
			if len(l.Warnings()) != 0 {
				t.Errorf("unexpected warnings: %v", l.Warnings())
			}
		})
	}
}

func TestParseConfig_IgnoresLegacyScanKeys(t *testing.T) {
	raw := `
kube:
  enabled: true
  excludedWorkloads:
    - "debug-.*"
prometheus:
  enabled: true
  workloadsQuery: up
  workloadNameLabel: app
bitbucket:
  enabled: true
  projects: ["PROJ"]
celRules:
  - name: has-desc
    severity: warn
    check: 'metadata.description != ""'
    message: "Missing description"
`
	cfg, err := ParseConfig([]byte(raw))
	if err != nil {
		t.Fatalf("ParseConfig failed on legacy scan keys: %v", err)
	}
	l, err := NewLinter(cfg)
	if err != nil {
		t.Fatalf("NewLinter: %v", err)
	}
	if len(l.Warnings()) != 0 {
		t.Fatalf("unexpected warnings: %v", l.Warnings())
	}
	if l.NumRules() != 1 {
		t.Fatalf("NumRules() = %d, want 1", l.NumRules())
	}
	findings := l.Lint(&catalog.Component{
		Metadata: &catalog.Metadata{Name: "svc"},
		Spec:     &catalog.ComponentSpec{Type: "service"},
	})
	if len(findings) != 1 || findings[0].RuleName != "has-desc" {
		t.Fatalf("findings = %#v, want [has-desc]", findings)
	}
}

func TestNewLinter_PartialWarningsPreserveValidRules(t *testing.T) {
	cfg := &Config{
		ReportedGroups: []string{"team-a", "bad:kind:ref:extra"},
		CELRules: []Rule{
			{
				Name:     "valid-rule",
				Severity: SeverityError,
				Check:    `metadata.description != ""`,
				Message:  "Missing description",
			},
			{
				Name:     "broken-check",
				Severity: SeverityError,
				Check:    `metadata.nonExistentField == 1`,
				Message:  "Broken",
			},
			{
				Name:      "broken-cond",
				Severity:  SeverityWarn,
				Condition: `kind == (`,
				Check:     `true`,
				Message:   "Broken cond",
			},
		},
	}

	l, err := NewLinter(cfg)
	if err != nil {
		t.Fatalf("NewLinter: %v", err)
	}
	if l.NumRules() != 1 {
		t.Fatalf("NumRules() = %d, want 1", l.NumRules())
	}
	if got := l.ReportedGroups(); len(got) != 1 || got[0] != "team-a" {
		t.Errorf("ReportedGroups() = %v, want [team-a]", got)
	}
	if got := l.RuleWarnings(); len(got) != 2 {
		t.Errorf("len(RuleWarnings()) = %d, want 2: %v", len(got), got)
	}
	if got := l.Warnings(); len(got) != 3 {
		t.Errorf("len(Warnings()) = %d, want 3: %v", len(got), got)
	}

	findings := l.Lint(&catalog.Component{
		Metadata: &catalog.Metadata{Name: "svc"},
		Spec:     &catalog.ComponentSpec{Type: "service"},
	})
	if len(findings) != 1 || findings[0].RuleName != "valid-rule" {
		t.Fatalf("findings = %#v, want 1 finding from valid-rule", findings)
	}
}

func TestParseScanConfig_StrictAndEmpty(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
	}{
		{"empty", ""},
		{"comment only", "# no scans configured\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ParseScanConfig([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("ParseScanConfig: %v", err)
			}
			s, err := NewScanner(cfg)
			if err != nil {
				t.Fatalf("NewScanner: %v", err)
			}
			if s.Kube().Enabled || s.Prometheus().Enabled || s.Bitbucket().Enabled {
				t.Errorf("expected all scans disabled for empty config")
			}
		})
	}

	t.Run("unknown field rejected", func(t *testing.T) {
		_, err := ParseScanConfig([]byte("celRules: []\n"))
		if err == nil {
			t.Fatal("expected error for unknown key in scans.yml")
		}
	})

	t.Run("bad regex rejected", func(t *testing.T) {
		_, err := ParseScanConfig([]byte("kube:\n  enabled: true\n  excludedWorkloads:\n    - '[unclosed'\n"))
		if err == nil || !strings.Contains(err.Error(), "regexp") {
			t.Fatalf("err = %v, want regexp error", err)
		}
	})

	t.Run("null excludedWorkloads rejected by NewScanner", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			yaml string
		}{
			{"kube", "kube:\n  enabled: true\n  excludedWorkloads: [null]\n"},
			{"prometheus", "prometheus:\n  enabled: true\n  workloadsQuery: up\n  workloadNameLabel: app\n  excludedWorkloads:\n    -\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cfg, err := ParseScanConfig([]byte(tc.yaml))
				if err != nil {
					t.Fatalf("ParseScanConfig: %v", err)
				}
				if _, err := NewScanner(cfg); err == nil || !strings.Contains(err.Error(), "null") {
					t.Fatalf("NewScanner err = %v, want null entry error", err)
				}
			})
		}
	})
}

func TestParseScanConfigLenient(t *testing.T) {
	t.Run("no scan keys", func(t *testing.T) {
		cfg, hasKeys, err := ParseScanConfigLenient([]byte("celRules:\n  - name: r\n    check: 'true'\n"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if hasKeys {
			t.Errorf("hasKeys = true, want false")
		}
		if cfg.Kube.Enabled || cfg.Prometheus.Enabled || cfg.Bitbucket.Enabled {
			t.Errorf("unexpected enabled scans: %#v", cfg)
		}
	})

	t.Run("legacy scan keys extracted alongside celRules", func(t *testing.T) {
		raw := `
celRules:
  - name: r
    check: 'true'
kube:
  enabled: true
  excludedWorkloads:
    - "debug-.*"
`
		cfg, hasKeys, err := ParseScanConfigLenient([]byte(raw))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !hasKeys {
			t.Fatal("hasKeys = false, want true")
		}
		if !cfg.Kube.Enabled {
			t.Errorf("Kube.Enabled = false, want true")
		}
		s, err := NewScanner(cfg)
		if err != nil {
			t.Fatalf("NewScanner: %v", err)
		}
		if !s.IsExcludedKubeWorkload("debug-pod") || s.IsExcludedKubeWorkload("prod-pod") {
			t.Errorf("unexpected Kube exclusion behavior")
		}
	})

	t.Run("invalid regex in legacy scan keys returns error and still reports hasKeys", func(t *testing.T) {
		raw := `
celRules: []
kube:
  enabled: true
  excludedWorkloads:
    - "[unclosed"
`
		_, hasKeys, err := ParseScanConfigLenient([]byte(raw))
		if err == nil {
			t.Fatal("expected error for invalid regex")
		}
		if !hasKeys {
			t.Error("hasKeys = false, want true even when scan config decoding fails")
		}
	})
}
