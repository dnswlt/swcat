package main

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dnswlt/swcat/internal/store"
)

func TestParseOptions_StrictDefaultsAndOverrides(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		env        map[string]string
		wantStrict bool
	}{
		{
			name:       "default for root-dir is strict",
			args:       []string{"-root-dir", "/tmp/catalog"},
			wantStrict: true,
		},
		{
			name:       "default with no flags is strict (uses default root-dir)",
			args:       nil,
			wantStrict: true,
		},
		{
			name:       "default for git-url is lenient",
			args:       []string{"-git-url", "https://example.com/catalog.git"},
			wantStrict: false,
		},
		{
			name:       "default for SWCAT_GIT_URL is lenient",
			env:        map[string]string{"SWCAT_GIT_URL": "https://example.com/catalog.git"},
			wantStrict: false,
		},
		{
			name:       "explicit flag overrides root-dir default to lenient",
			args:       []string{"-root-dir", "/tmp/catalog", "-strict=false"},
			wantStrict: false,
		},
		{
			name:       "explicit flag overrides git-url default to strict",
			args:       []string{"-git-url", "https://example.com/catalog.git", "-strict=true"},
			wantStrict: true,
		},
		{
			name:       "SWCAT_STRICT=false overrides root-dir default",
			args:       []string{"-root-dir", "/tmp/catalog"},
			env:        map[string]string{"SWCAT_STRICT": "false"},
			wantStrict: false,
		},
		{
			name:       "SWCAT_STRICT=true overrides git-url default",
			args:       []string{"-git-url", "https://example.com/catalog.git"},
			env:        map[string]string{"SWCAT_STRICT": "true"},
			wantStrict: true,
		},
		{
			name:       "CLI flag takes precedence over SWCAT_STRICT",
			args:       []string{"-git-url", "https://example.com/catalog.git", "-strict=true"},
			env:        map[string]string{"SWCAT_STRICT": "false"},
			wantStrict: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Ensure ambient env vars don't interfere.
			t.Setenv("SWCAT_STRICT", "")
			t.Setenv("SWCAT_GIT_URL", "")
			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			opts, err := parseOptions(tt.args)
			if err != nil {
				t.Fatalf("parseOptions(%v): %v", tt.args, err)
			}
			if opts.Strict != tt.wantStrict {
				t.Errorf("Strict = %v, want %v", opts.Strict, tt.wantStrict)
			}
		})
	}
}

func writeDirFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
	return dir
}

func captureLog(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(origOut)
	fn()
	return buf.String()
}

func TestCreateScanner_ScansYMLAndFallback(t *testing.T) {
	t.Run("scans.yml loaded directly", func(t *testing.T) {
		dir := writeDirFiles(t, map[string]string{
			"scans.yml": "kube:\n  enabled: true\n",
		})
		logs := captureLog(t, func() {
			s, err := createScanner(store.NewDiskStore(dir), true)
			if err != nil {
				t.Fatalf("createScanner: %v", err)
			}
			if s == nil || !s.Kube().Enabled {
				t.Fatalf("expected Kube scan enabled, got %#v", s)
			}
		})
		if strings.Contains(logs, "Warning:") {
			t.Errorf("unexpected warning logs: %s", logs)
		}
	})

	t.Run("empty or comment-only scans.yml loads cleanly", func(t *testing.T) {
		dir := writeDirFiles(t, map[string]string{
			"scans.yml": "# nothing enabled\n",
		})
		s, err := createScanner(store.NewDiskStore(dir), true)
		if err != nil {
			t.Fatalf("createScanner: %v", err)
		}
		if s == nil || s.Kube().Enabled || s.Prometheus().Enabled || s.Bitbucket().Enabled {
			t.Fatalf("expected valid disabled scanner, got %#v", s)
		}
	})

	t.Run("no scans.yml and lint.yml without scan keys logs no deprecation warning", func(t *testing.T) {
		dir := writeDirFiles(t, map[string]string{
			"lint.yml": "celRules:\n  - name: r\n    check: 'true'\n",
		})
		logs := captureLog(t, func() {
			s, err := createScanner(store.NewDiskStore(dir), true)
			if err != nil {
				t.Fatalf("createScanner: %v", err)
			}
			if s != nil {
				t.Fatalf("expected nil scanner when no scan keys present, got %#v", s)
			}
		})
		if strings.Contains(logs, "deprecated") {
			t.Errorf("should not log deprecation warning when lint.yml has no scan keys: %s", logs)
		}
	})

	t.Run("fallback to lint.yml logs deprecation warning", func(t *testing.T) {
		dir := writeDirFiles(t, map[string]string{
			"lint.yml": "celRules: []\nkube:\n  enabled: true\n",
		})
		logs := captureLog(t, func() {
			s, err := createScanner(store.NewDiskStore(dir), false)
			if err != nil {
				t.Fatalf("createScanner: %v", err)
			}
			if s == nil || !s.Kube().Enabled {
				t.Fatalf("expected Kube enabled via fallback, got %#v", s)
			}
		})
		if !strings.Contains(logs, "deprecated") {
			t.Errorf("expected deprecation warning in logs, got: %s", logs)
		}
	})

	t.Run("both scans.yml and lint.yml have scan keys: scans.yml wins with warning", func(t *testing.T) {
		dir := writeDirFiles(t, map[string]string{
			"scans.yml": "kube:\n  enabled: false\nprometheus:\n  enabled: true\n  workloadsQuery: up\n  workloadNameLabel: app\n",
			"lint.yml":  "kube:\n  enabled: true\n",
		})
		logs := captureLog(t, func() {
			s, err := createScanner(store.NewDiskStore(dir), true)
			if err != nil {
				t.Fatalf("createScanner: %v", err)
			}
			if s == nil || s.Kube().Enabled || !s.Prometheus().Enabled {
				t.Fatalf("expected scans.yml to win (kube=false, prom=true), got %#v", s)
			}
		})
		if !strings.Contains(logs, "ignored") {
			t.Errorf("expected warning that lint.yml scan settings are ignored, got: %s", logs)
		}
	})

	t.Run("invalid explicit scans.yml always fails regardless of strict", func(t *testing.T) {
		cases := []struct {
			name string
			yaml string
		}{
			{"unknown key", "celRules: []\n"},
			{"bad regex", "kube:\n  enabled: true\n  excludedWorkloads:\n    - '[bad'\n"},
			{"missing prom fields", "prometheus:\n  enabled: true\n"},
		}
		for _, tc := range cases {
			for _, strict := range []bool{true, false} {
				dir := writeDirFiles(t, map[string]string{"scans.yml": tc.yaml})
				if _, err := createScanner(store.NewDiskStore(dir), strict); err == nil {
					t.Errorf("%s (strict=%v): expected startup error, got nil", tc.name, strict)
				}
			}
		}
	})

	t.Run("invalid legacy fallback in lint.yml obeys strict", func(t *testing.T) {
		dir := writeDirFiles(t, map[string]string{
			"lint.yml": "kube:\n  enabled: true\n  excludedWorkloads:\n    - '[unclosed'\n",
		})
		if _, err := createScanner(store.NewDiskStore(dir), true); err == nil {
			t.Fatal("expected error under strict=true for invalid legacy scan config in lint.yml")
		}
		logs := captureLog(t, func() {
			s, err := createScanner(store.NewDiskStore(dir), false)
			if err != nil {
				t.Fatalf("expected lenient fallback to disable scans instead of failing, got: %v", err)
			}
			if s != nil {
				t.Fatalf("expected nil scanner on invalid legacy fallback, got %#v", s)
			}
		})
		if !strings.Contains(logs, "scans disabled") {
			t.Errorf("expected warning log when disabling legacy scans, got: %s", logs)
		}
	})
}
