package main

import "testing"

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
