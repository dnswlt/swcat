package repo

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dnswlt/swcat/internal/catalog"
	starlarkinterp "github.com/dnswlt/swcat/internal/starlark"
)

func TestGeneratedLinkFiltersSeeOnlyAuthoredLinks(t *testing.T) {
	for _, generator := range []string{"legacy", "starlark"} {
		for _, attribute := range []string{"meta", "*"} {
			for _, authored := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/authored=%v", generator, attribute, authored), func(t *testing.T) {
					filter := "dependsOn[" + attribute + ":grafana]"
					cfg := Config{AutomaticLinks: []*AutomaticLink{{
						Filter: "kind=component", URL: "https://grafana.example.com", Title: "Generated Grafana",
					}}}
					if generator == "legacy" {
						cfg.AutomaticLinks = append(cfg.AutomaticLinks, &AutomaticLink{
							Filter: filter, URL: "https://example.com/related", Title: "Related",
						})
					} else {
						program, err := starlarkinterp.Compile("related.star", []byte(`
def links(entity):
    return [link(url="https://example.com/related", title="Related")]
`))
						if err != nil {
							t.Fatal(err)
						}
						cfg.StarlarkLinks = []*StarlarkLink{{Filter: filter, File: "related.star", program: program}}
					}
					r := NewRepositoryWithConfig(cfg)
					a := &catalog.Component{Metadata: &catalog.Metadata{Name: "a"}, Spec: &catalog.ComponentSpec{}}
					b := &catalog.Component{Metadata: &catalog.Metadata{Name: "b"}, Spec: &catalog.ComponentSpec{}}
					// Whichever entity is processed second must not see the first's
					// generated link. The cycle makes the regression deterministic.
					a.Spec.DependsOn = []*catalog.LabelRef{{Ref: b.GetRef()}}
					b.Spec.DependsOn = []*catalog.LabelRef{{Ref: a.GetRef()}}
					for _, entity := range []*catalog.Component{a, b} {
						if authored {
							entity.Metadata.Links = []*catalog.Link{{URL: "https://grafana.example.com/authored", Title: "Authored"}}
						}
						if err := r.AddEntity(entity); err != nil {
							t.Fatal(err)
						}
					}
					r.addGeneratedLinks()
					if len(r.LinkWarnings()) != 0 {
						t.Fatalf("unexpected link warnings: %v", r.LinkWarnings())
					}
					for _, entity := range []*catalog.Component{a, b} {
						var hasRelated, hasGrafana bool
						for _, link := range entity.Metadata.Links {
							hasRelated = hasRelated || link.Title == "Related"
							hasGrafana = hasGrafana || link.Title == "Generated Grafana"
						}
						if hasRelated != authored || !hasGrafana {
							t.Errorf("%s: related=%v, grafana=%v; want related=%v, grafana=true", entity.GetRef(), hasRelated, hasGrafana, authored)
						}
					}
				})
			}
		}
	}
}

func TestPrepareAnnotationLinkTemplates(t *testing.T) {
	tests := []struct {
		name    string
		link    *AnnotationBasedLink
		wantErr bool
	}{
		{
			name: "no annotations",
			link: &AnnotationBasedLink{
				URL:   "foo",
				Title: "bar",
			},
			wantErr: false,
		},
		{
			name: "valid template",
			link: &AnnotationBasedLink{
				URL: "https://example.com/{{ .Metadata.Name }}/{{ .Annotation.Value }}",
			},
			wantErr: false,
		},
		{
			name: "empty url",
			link: &AnnotationBasedLink{
				URL:   "",
				Title: "Yankee",
			},
			wantErr: true,
		},
		{
			name: "invalid template",
			link: &AnnotationBasedLink{
				URL: "https://example.com/{{ .Metadata.Name",
			},
			wantErr: true,
		},
		{
			name: "unknown function",
			link: &AnnotationBasedLink{
				URL:   "https://example.com/{{ .Metadata.Name }}",
				Title: "Super {{ .Metadata.Name | tocamelcase }}",
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := NewRepository()
			repo.config.AnnotationBasedLinks = map[string]*AnnotationBasedLink{
				"test": tt.link,
			}
			tmpls, warnings := repo.prepareAnnotationLinkTemplates()
			if (len(warnings) > 0) != tt.wantErr {
				t.Fatalf("prepareAnnotationLinkTemplates() warnings: %v, wantErr: %t", warnings, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if l := len(tmpls); l != 1 {
				t.Errorf("Wrong number of generators: want 1, got %d", l)
			}
			gen := tmpls[0]
			if gen.annotation != "test" {
				t.Fatalf("Expected generator with annotation 'test', got %q", gen.annotation)
			}
			if gen.url == nil {
				t.Errorf("url template is nil")
			}
			if gen.title == nil {
				t.Errorf("title template is nil")
			}
		})
	}
}

func TestAddGeneratedLinks_Component(t *testing.T) {
	repo := NewRepositoryWithConfig(Config{
		AnnotationBasedLinks: map[string]*AnnotationBasedLink{
			"example.com/foobar": {
				URL:   "https://example.com/{{ .Annotation.Value }}",
				Title: "FooBar for {{ .Metadata.Name }}",
				Type:  "dashboard",
				Icon:  "dashboard-icon",
			},
		},
	})
	c := &catalog.Component{
		Metadata: &catalog.Metadata{
			Name: "my-component",
			Annotations: map[string]string{
				"example.com/foobar": "abc-123",
			},
		},
	}
	repo.AddEntity(c)

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}

	if len(c.Metadata.Links) != 1 {
		t.Fatalf("len(links) = %d, want 1", len(c.Metadata.Links))
	}
	link := c.Metadata.Links[0]
	if !link.IsGenerated {
		t.Error("link.IsGenerated = false, want true")
	}
	if link.URL != "https://example.com/abc-123" {
		t.Errorf("link.URL = %q, want %q", link.URL, "https://example.com/abc-123")
	}
	if link.Title != "FooBar for my-component" {
		t.Errorf("link.Title = %q, want %q", link.Title, "FooBar for my-component")
	}
	if link.Type != "dashboard" {
		t.Errorf("link.Type = %q, want %q", link.Type, "dashboard")
	}
	if link.Icon != "dashboard-icon" {
		t.Errorf("link.Icon = %q, want %q", link.Icon, "dashboard")
	}

}
func TestAddGeneratedLinks_VersionedAPI(t *testing.T) {

	repo := NewRepositoryWithConfig(Config{
		AnnotationBasedLinks: map[string]*AnnotationBasedLink{
			"example.com/docs": {
				URL:   "https://example.com/docs/{{ .Annotation.Value }}/{{ .Version.RawVersion }}",
				Title: "Docs for {{ .Metadata.Name }} ({{ .Version.RawVersion }})",
			},
		},
	})
	api := &catalog.API{
		Metadata: &catalog.Metadata{
			Name: "my-api",
			Annotations: map[string]string{
				"example.com/docs": "my-api-docs",
			},
		},
		Spec: &catalog.APISpec{
			Versions: []*catalog.APISpecVersion{
				{Version: catalog.Version{RawVersion: "v1"}},
				{Version: catalog.Version{RawVersion: "v2.1"}},
			},
		},
	}
	repo.AddEntity(api)

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}

	if len(api.Metadata.Links) != 2 {
		t.Fatalf("len(links) = %d, want 2", len(api.Metadata.Links))
	}

	// Links are sorted by title
	link1 := api.Metadata.Links[0]
	if link1.URL != "https://example.com/docs/my-api-docs/v1" {
		t.Errorf("link1.URL = %q, want %q", link1.URL, "https://example.com/docs/my-api-docs/v1")
	}
	if link1.Title != "Docs for my-api (v1)" {
		t.Errorf("link1.Title = %q, want %q", link1.Title, "Docs for my-api (v1)")
	}

	link2 := api.Metadata.Links[1]
	if link2.URL != "https://example.com/docs/my-api-docs/v2.1" {
		t.Errorf("link2.URL = %q, want %q", link2.URL, "https://example.com/docs/my-api-docs/v2.1")
	}
	if link2.Title != "Docs for my-api (v2.1)" {
		t.Errorf("link2.Title = %q, want %q", link2.Title, "Docs for my-api (v2.1)")
	}

}
func TestAddGeneratedLinks_MixedEntities(t *testing.T) {

	repo := NewRepositoryWithConfig(Config{
		AnnotationBasedLinks: map[string]*AnnotationBasedLink{
			"example.com/foobar": {
				URL:   "https://example.com/{{ .Annotation.Value }}",
				Title: "FooBar for {{ .Metadata.Name }}",
			},
		},
	})
	c1 := &catalog.Component{
		Metadata: &catalog.Metadata{
			Name: "component-with-annotation",
			Annotations: map[string]string{
				"example.com/foobar": "abc-123",
			},
		},
	}
	c2 := &catalog.Component{
		Metadata: &catalog.Metadata{
			Name: "component-without-annotation",
		},
	}
	repo.AddEntity(c1)
	repo.AddEntity(c2)

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}

	if len(c1.Metadata.Links) != 1 {
		t.Errorf("len(c1.links) = %d, want 1", len(c1.Metadata.Links))
	}
	if len(c2.Metadata.Links) != 0 {
		t.Errorf("len(c2.links) = %d, want 0", len(c2.Metadata.Links))
	}
}

func TestAddGeneratedLinks_AutomaticLinks(t *testing.T) {
	repo := NewRepositoryWithConfig(Config{
		AutomaticLinks: []*AutomaticLink{
			{
				Filter: "kind=component AND type=service",
				URL:    "https://grafana.example.com/{{ .Metadata.Name }}",
				Title:  "Monitoring",
			},
		},
	})
	c1 := &catalog.Component{
		Metadata: &catalog.Metadata{Name: "service-1"},
		Spec:     &catalog.ComponentSpec{Type: "service"},
	}
	c2 := &catalog.Component{
		Metadata: &catalog.Metadata{Name: "library-1"},
		Spec:     &catalog.ComponentSpec{Type: "library"},
	}
	repo.AddEntity(c1)
	repo.AddEntity(c2)

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}

	if len(c1.Metadata.Links) != 1 {
		t.Errorf("len(c1.links) = %d, want 1", len(c1.Metadata.Links))
	} else {
		link := c1.Metadata.Links[0]
		if link.URL != "https://grafana.example.com/service-1" {
			t.Errorf("link.URL = %q, want %q", link.URL, "https://grafana.example.com/service-1")
		}
	}

	if len(c2.Metadata.Links) != 0 {
		t.Errorf("len(c2.links) = %d, want 0", len(c2.Metadata.Links))
	}
}

func TestAddGeneratedLinks_AutomaticLinks_FirstFunc(t *testing.T) {
	repo := NewRepositoryWithConfig(Config{
		AutomaticLinks: []*AutomaticLink{
			{
				Filter: "kind=component",
				URL:    `https://grafana.example.com/{{ first (index .Metadata.Annotations "hexz.me/monitoring") .Metadata.Name }}`,
				Title:  "Monitoring",
			},
		},
	})
	c1 := &catalog.Component{
		Metadata: &catalog.Metadata{
			Name: "service-1",
			Annotations: map[string]string{
				"hexz.me/monitoring": "dashboard-abc",
			},
		},
		Spec: &catalog.ComponentSpec{},
	}
	c2 := &catalog.Component{
		Metadata: &catalog.Metadata{Name: "service-2"},
		Spec:     &catalog.ComponentSpec{},
	}
	repo.AddEntity(c1)
	repo.AddEntity(c2)

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}

	link1 := c1.Metadata.Links[0]
	if link1.URL != "https://grafana.example.com/dashboard-abc" {
		t.Errorf("link1.URL = %q, want %q", link1.URL, "https://grafana.example.com/dashboard-abc")
	}

	link2 := c2.Metadata.Links[0]
	if link2.URL != "https://grafana.example.com/service-2" {
		t.Errorf("link2.URL = %q, want %q", link2.URL, "https://grafana.example.com/service-2")
	}
}

func TestAddGeneratedLinks_AnnotationBasedMultiLinks(t *testing.T) {
	repo := NewRepositoryWithConfig(Config{
		AnnotationBasedLinks: map[string]*AnnotationBasedLink{
			"example.com/app-name": {
				URL:   "https://{{ .MultiLink.Value }}.example.com/apps/{{ .Annotation.Value }}",
				Title: "Monitoring",
				Icon:  "dashboard",
				MultiLinks: []MultiLinkEntry{
					{Label: "dev", Value: "dev"},
					{Label: "staging", Value: "staging"},
					{Label: "prod", Value: "prod"},
				},
			},
		},
	})
	c := &catalog.Component{
		Metadata: &catalog.Metadata{
			Name: "my-service",
			Annotations: map[string]string{
				"example.com/app-name": "my-service",
			},
		},
		Spec: &catalog.ComponentSpec{},
	}
	repo.AddEntity(c)

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}

	if len(c.Metadata.Links) != 3 {
		t.Fatalf("len(links) = %d, want 3", len(c.Metadata.Links))
	}

	// Links are sorted by title; all share the same group title so the sort
	// falls through to URL: dev < prod < staging alphabetically.
	want := []struct {
		name  string
		url   string
		title string
	}{
		{"dev", "https://dev.example.com/apps/my-service", "Monitoring (dev)"},
		{"prod", "https://prod.example.com/apps/my-service", "Monitoring (prod)"},
		{"staging", "https://staging.example.com/apps/my-service", "Monitoring (staging)"},
	}
	for i, w := range want {
		l := c.Metadata.Links[i]
		if !l.IsGenerated {
			t.Errorf("links[%d].IsGenerated = false, want true", i)
		}
		if l.URL != w.url {
			t.Errorf("links[%d].URL = %q, want %q", i, l.URL, w.url)
		}
		if l.Title != w.title {
			t.Errorf("links[%d].Title = %q, want %q", i, l.Title, w.title)
		}
		if l.Icon != "dashboard" {
			t.Errorf("links[%d].Icon = %q, want %q", i, l.Icon, "dashboard")
		}
		if l.GroupInfo == nil {
			t.Fatalf("links[%d].GroupInfo is nil", i)
		}
		if l.GroupInfo.Group != "Monitoring" {
			t.Errorf("links[%d].GroupInfo.Group = %q, want %q", i, l.GroupInfo.Group, "Monitoring")
		}
		if l.GroupInfo.Label != w.name {
			t.Errorf("links[%d].GroupInfo.Name = %q, want %q", i, l.GroupInfo.Label, w.name)
		}
	}
}

func TestAddGeneratedLinks_AutomaticMultiLinks(t *testing.T) {
	repo := NewRepositoryWithConfig(Config{
		AutomaticLinks: []*AutomaticLink{
			{
				Filter: "kind=component",
				URL:    "https://{{ .MultiLink.Value }}.example.com/apps/{{ .Metadata.Name }}",
				Title:  "Monitoring",
				MultiLinks: []MultiLinkEntry{
					{Label: "dev", Value: "dev"},
					{Label: "prod", Value: "prod"},
				},
			},
		},
	})
	c := &catalog.Component{
		Metadata: &catalog.Metadata{Name: "my-service"},
		Spec:     &catalog.ComponentSpec{},
	}
	repo.AddEntity(c)

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}

	if len(c.Metadata.Links) != 2 {
		t.Fatalf("len(links) = %d, want 2", len(c.Metadata.Links))
	}

	// Sorted by title then URL: "Monitoring (dev)" < "Monitoring (prod)"
	want := []struct {
		name  string
		url   string
		title string
	}{
		{"dev", "https://dev.example.com/apps/my-service", "Monitoring (dev)"},
		{"prod", "https://prod.example.com/apps/my-service", "Monitoring (prod)"},
	}
	for i, w := range want {
		l := c.Metadata.Links[i]
		if !l.IsGenerated {
			t.Errorf("links[%d].IsGenerated = false, want true", i)
		}
		if l.URL != w.url {
			t.Errorf("links[%d].URL = %q, want %q", i, l.URL, w.url)
		}
		if l.Title != w.title {
			t.Errorf("links[%d].Title = %q, want %q", i, l.Title, w.title)
		}
		if l.GroupInfo == nil {
			t.Fatalf("links[%d].GroupInfo is nil", i)
		}
		if l.GroupInfo.Group != "Monitoring" {
			t.Errorf("links[%d].GroupInfo.Group = %q, want %q", i, l.GroupInfo.Group, "Monitoring")
		}
		if l.GroupInfo.Label != w.name {
			t.Errorf("links[%d].GroupInfo.Name = %q, want %q", i, l.GroupInfo.Label, w.name)
		}
	}
}

func TestAddGeneratedLinks_VersionedMultiLinks(t *testing.T) {
	repo := NewRepositoryWithConfig(Config{
		AnnotationBasedLinks: map[string]*AnnotationBasedLink{
			"example.com/app-name": {
				URL:   "https://{{ .MultiLink.Value }}.example.com/{{ .Annotation.Value }}/{{ .Version.RawVersion }}",
				Title: "Docs ({{ .Version.RawVersion }})",
				MultiLinks: []MultiLinkEntry{
					{Label: "dev", Value: "dev"},
					{Label: "prod", Value: "prod"},
				},
			},
		},
	})
	api := &catalog.API{
		Metadata: &catalog.Metadata{
			Name: "my-api",
			Annotations: map[string]string{
				"example.com/app-name": "my-api",
			},
		},
		Spec: &catalog.APISpec{
			Versions: []*catalog.APISpecVersion{
				{Version: catalog.Version{RawVersion: "v1"}},
				{Version: catalog.Version{RawVersion: "v2"}},
			},
		},
	}
	repo.AddEntity(api)

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}

	// 2 versions × 2 multiLinks = 4 links, sorted by title then URL.
	// Titles: "Docs (v1) (dev)", "Docs (v1) (prod)", "Docs (v2) (dev)", "Docs (v2) (prod)"
	if len(api.Metadata.Links) != 4 {
		t.Fatalf("len(links) = %d, want 4", len(api.Metadata.Links))
	}
	want := []struct {
		title string
		url   string
		group string
		label string
	}{
		{"Docs (v1) (dev)", "https://dev.example.com/my-api/v1", "Docs (v1)", "dev"},
		{"Docs (v1) (prod)", "https://prod.example.com/my-api/v1", "Docs (v1)", "prod"},
		{"Docs (v2) (dev)", "https://dev.example.com/my-api/v2", "Docs (v2)", "dev"},
		{"Docs (v2) (prod)", "https://prod.example.com/my-api/v2", "Docs (v2)", "prod"},
	}
	for i, w := range want {
		l := api.Metadata.Links[i]
		if l.Title != w.title {
			t.Errorf("links[%d].Title = %q, want %q", i, l.Title, w.title)
		}
		if l.URL != w.url {
			t.Errorf("links[%d].URL = %q, want %q", i, l.URL, w.url)
		}
		if l.GroupInfo == nil {
			t.Fatalf("links[%d].GroupInfo is nil", i)
		}
		if l.GroupInfo.Group != w.group {
			t.Errorf("links[%d].GroupInfo.Group = %q, want %q", i, l.GroupInfo.Group, w.group)
		}
		if l.GroupInfo.Label != w.label {
			t.Errorf("links[%d].GroupInfo.Label = %q, want %q", i, l.GroupInfo.Label, w.label)
		}
	}
}

func TestAddGeneratedLinks_AnnotationBasedMultiLinkData(t *testing.T) {
	repo := NewRepositoryWithConfig(Config{
		AnnotationBasedLinks: map[string]*AnnotationBasedLink{
			"example.com/logging": {
				URL:           "https://logs.example.com/{{ .MultiLink.Value }}/{{ .Metadata.Name }}",
				Title:         "Logs",
				Icon:          "logs",
				MultiLinkData: "environments",
			},
		},
	})
	c := &catalog.Component{
		Metadata: &catalog.Metadata{
			Name: "my-service",
			Annotations: map[string]string{
				"example.com/logging": "true",
				"swcat/data-environments": `[
					{"label": "dev", "value": "development"},
					{"label": "prod", "value": "production"}
				]`,
			},
		},
		Spec: &catalog.ComponentSpec{},
	}
	repo.AddEntity(c)

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}

	if len(c.Metadata.Links) != 2 {
		t.Fatalf("len(links) = %d, want 2", len(c.Metadata.Links))
	}

	// Sorted by title then URL: "Logs (dev)" < "Logs (prod)"
	want := []struct {
		label string
		url   string
		title string
	}{
		{"dev", "https://logs.example.com/development/my-service", "Logs (dev)"},
		{"prod", "https://logs.example.com/production/my-service", "Logs (prod)"},
	}
	for i, w := range want {
		l := c.Metadata.Links[i]
		if !l.IsGenerated {
			t.Errorf("links[%d].IsGenerated = false, want true", i)
		}
		if l.URL != w.url {
			t.Errorf("links[%d].URL = %q, want %q", i, l.URL, w.url)
		}
		if l.Title != w.title {
			t.Errorf("links[%d].Title = %q, want %q", i, l.Title, w.title)
		}
		if l.Icon != "logs" {
			t.Errorf("links[%d].Icon = %q, want %q", i, l.Icon, "logs")
		}
		if l.GroupInfo == nil {
			t.Fatalf("links[%d].GroupInfo is nil", i)
		}
		if l.GroupInfo.Group != "Logs" {
			t.Errorf("links[%d].GroupInfo.Group = %q, want %q", i, l.GroupInfo.Group, "Logs")
		}
		if l.GroupInfo.Label != w.label {
			t.Errorf("links[%d].GroupInfo.Label = %q, want %q", i, l.GroupInfo.Label, w.label)
		}
	}
}

func TestAddGeneratedLinks_AutomaticMultiLinkData(t *testing.T) {
	// The multiLinkData annotation is on the parent system, not the component itself.
	// IAnnotation should traverse upward to find it.
	repo := NewRepositoryWithConfig(Config{
		AutomaticLinks: []*AutomaticLink{
			{
				Filter:        "kind=component",
				URL:           "https://logs.example.com/{{ .MultiLink.Value }}/{{ .Metadata.Name }}",
				Title:         "Logs",
				Icon:          "logs",
				MultiLinkData: "environments",
			},
		},
	})
	sys := &catalog.System{
		Metadata: &catalog.Metadata{
			Name: "my-system",
			Annotations: map[string]string{
				"swcat/data-environments": `[
					{"label": "dev", "value": "development"},
					{"label": "prod", "value": "production"}
				]`,
			},
		},
		Spec: &catalog.SystemSpec{},
	}
	c := &catalog.Component{
		Metadata: &catalog.Metadata{Name: "my-service"},
		Spec: &catalog.ComponentSpec{
			System: &catalog.Ref{Kind: catalog.KindSystem, Name: "my-system"},
		},
	}
	repo.AddEntity(sys)
	repo.AddEntity(c)

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}

	if len(c.Metadata.Links) != 2 {
		t.Fatalf("len(links) = %d, want 2", len(c.Metadata.Links))
	}

	// Sorted by title then URL: "Logs (dev)" < "Logs (prod)"
	want := []struct {
		label string
		url   string
		title string
	}{
		{"dev", "https://logs.example.com/development/my-service", "Logs (dev)"},
		{"prod", "https://logs.example.com/production/my-service", "Logs (prod)"},
	}
	for i, w := range want {
		l := c.Metadata.Links[i]
		if !l.IsGenerated {
			t.Errorf("links[%d].IsGenerated = false, want true", i)
		}
		if l.URL != w.url {
			t.Errorf("links[%d].URL = %q, want %q", i, l.URL, w.url)
		}
		if l.Title != w.title {
			t.Errorf("links[%d].Title = %q, want %q", i, l.Title, w.title)
		}
		if l.GroupInfo == nil {
			t.Fatalf("links[%d].GroupInfo is nil", i)
		}
		if l.GroupInfo.Group != "Logs" {
			t.Errorf("links[%d].GroupInfo.Group = %q, want %q", i, l.GroupInfo.Group, "Logs")
		}
		if l.GroupInfo.Label != w.label {
			t.Errorf("links[%d].GroupInfo.Label = %q, want %q", i, l.GroupInfo.Label, w.label)
		}
	}
}

func TestAddGeneratedLinks_AddQueryParams(t *testing.T) {
	repo := NewRepositoryWithConfig(Config{
		AnnotationBasedLinks: map[string]*AnnotationBasedLink{
			"example.com/link": {
				URL:   `{{ addQueryParams "https://example.com" (queryParams "q" .Annotation.Value "foo" "bar baz") }}`,
				Title: "Link",
			},
		},
	})
	c := &catalog.Component{
		Metadata: &catalog.Metadata{
			Name: "my-service",
			Annotations: map[string]string{
				"example.com/link": "hello world",
			},
		},
		Spec: &catalog.ComponentSpec{},
	}
	repo.AddEntity(c)

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}

	if len(c.Metadata.Links) != 1 {
		t.Fatalf("len(links) = %d, want 1", len(c.Metadata.Links))
	}

	link := c.Metadata.Links[0]
	// Expected URL should have query params correctly encoded.
	// Space in "hello world" -> "hello+world" or "%20" (url.Values.Encode uses "+")
	// Space in "bar baz" -> "bar+baz"
	wantURL := "https://example.com?foo=bar+baz&q=hello+world"
	if link.URL != wantURL {
		t.Errorf("link.URL = %q, want %q", link.URL, wantURL)
	}
}

func TestAddGeneratedLinks_Starlark(t *testing.T) {
	program, err := starlarkinterp.Compile("components.star", []byte(`
def links(entity):
    system = lookup_ref(entity["componentSpec"]["system"])
    environment = json.decode(iannotation("deployments.example.com/environments"))[0]
    return [link(
        url="https://{environment}.example.com/{component}".format(
            environment=environment["environment"],
            component=entity["metadata"]["name"],
        ),
        title="Deploy {system}".format(system=system["metadata"]["name"]),
        type="deployment",
        group="Deployments",
        label=environment["name"],
    )]
`))
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	repo := NewRepositoryWithConfig(Config{
		StarlarkLinks: []*StarlarkLink{{
			Filter:  "kind=component",
			File:    "components.star",
			program: program,
		}},
	})
	system := &catalog.System{
		Metadata: &catalog.Metadata{
			Name: "payments",
			Annotations: map[string]string{
				"deployments.example.com/environments": `[{"name":"prod","environment":"production"}]`,
			},
		},
		Spec: &catalog.SystemSpec{},
	}
	component := &catalog.Component{
		Metadata: &catalog.Metadata{Name: "checkout"},
		Spec: &catalog.ComponentSpec{
			Type:   "service",
			System: system.GetRef(),
		},
	}
	repo.AddEntity(system)
	repo.AddEntity(component)

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}
	if len(component.Metadata.Links) != 1 {
		t.Fatalf("len(links) = %d, want 1", len(component.Metadata.Links))
	}
	link := component.Metadata.Links[0]
	if link.URL != "https://production.example.com/checkout" {
		t.Errorf("URL = %q", link.URL)
	}
	if link.Title != "Deploy payments" || link.Type != "deployment" || !link.IsGenerated {
		t.Errorf("link = %#v", link)
	}
	if link.GroupInfo == nil || link.GroupInfo.Group != "Deployments" || link.GroupInfo.Label != "prod" {
		t.Errorf("GroupInfo = %#v", link.GroupInfo)
	}
}

func TestAddGeneratedLinks_StarlarkErrorsRecordWarnings(t *testing.T) {
	tests := []struct {
		name        string
		source      string
		wantWarning string
	}{
		{
			name:        "runtime error",
			source:      `def links(entity): return [1 // 0]`,
			wantWarning: "floored division by zero",
		},
		{
			name:        "invalid result type",
			source:      `def links(entity): return [{"url": "https://example.com"}]`,
			wantWarning: "returned dict at index 0, want link",
		},
		{
			name:        "constructor type error",
			source:      `def links(entity): return [link(url=123)]`,
			wantWarning: `for parameter "url": got int, want string`,
		},
		{
			name:        "invalid URL",
			source:      `def links(entity): return [link(url="relative/path")]`,
			wantWarning: `invalid URL from Starlark link file`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			program, err := starlarkinterp.Compile("broken.star", []byte(tt.source))
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			repo := NewRepositoryWithConfig(Config{
				StarlarkLinks: []*StarlarkLink{{
					Filter:  "kind=component",
					File:    "broken.star",
					program: program,
				}},
			})
			component := &catalog.Component{
				Metadata: &catalog.Metadata{Name: "checkout"},
				Spec:     &catalog.ComponentSpec{Type: "service"},
			}
			repo.AddEntity(component)

			repo.addGeneratedLinks()
			warnings := repo.LinkWarnings()
			if len(warnings) != 1 || !strings.Contains(warnings[0], tt.wantWarning) {
				t.Fatalf("LinkWarnings() = %v, want 1 warning containing %q", warnings, tt.wantWarning)
			}
		})
	}
}

func TestAddGeneratedLinks_PartialFailuresPreserveGoodLinks(t *testing.T) {
	goodStar, err := starlarkinterp.Compile("good.star", []byte(`
def links(entity):
    return [link(url="https://good.example.com/" + entity["metadata"]["name"], title="Good")]
`))
	if err != nil {
		t.Fatalf("Compile good.star: %v", err)
	}
	perEntityStar, err := starlarkinterp.Compile("conditional.star", []byte(`
def links(entity):
    if entity["metadata"]["name"] == "broken":
        return [1 // 0]
    return [link(url="https://ok.example.com/" + entity["metadata"]["name"], title="Conditional")]
`))
	if err != nil {
		t.Fatalf("Compile conditional.star: %v", err)
	}

	r := NewRepositoryWithConfig(Config{
		AnnotationBasedLinks: map[string]*AnnotationBasedLink{
			"bad.org/tmpl": {
				URL: "https://example.com/{{ .Unclosed",
			},
			"bad.org/url": {
				URL:   "{{ .Annotation.Value }}",
				Title: "URL from annot",
			},
			"bad.org/legacy": {
				URL:           "https://logs.example.com/{{ .MultiLink.Value }}",
				Title:         "Logs",
				MultiLinkData: "envs",
			},
		},
		StarlarkLinks: []*StarlarkLink{
			{Filter: "kind=component", File: "missing.star", loadErr: fmt.Errorf("starlarkLinks[0]: could not read file %q", "missing.star")},
			{Filter: "kind==invalid", File: "good.star", program: goodStar},
			{Filter: "kind=component", File: "good.star", program: goodStar},
			{Filter: "kind=component", File: "conditional.star", program: perEntityStar},
		},
	})
	goodComp := &catalog.Component{
		Metadata: &catalog.Metadata{
			Name: "healthy",
			Annotations: map[string]string{
				"bad.org/url": "https://healthy.example.com",
			},
		},
		Spec: &catalog.ComponentSpec{Type: "service"},
	}
	badComp := &catalog.Component{
		Metadata: &catalog.Metadata{
			Name: "broken",
			Annotations: map[string]string{
				"bad.org/url":    "not-a-valid-url",
				"bad.org/legacy": "true",
				"swcat/data-envs": "{invalid json",
			},
		},
		Spec: &catalog.ComponentSpec{Type: "service"},
	}
	r.AddEntity(goodComp)
	r.AddEntity(badComp)

	r.addGeneratedLinks()

	// Healthy component gets all three valid links (annotation + good.star + conditional.star).
	if len(goodComp.Metadata.Links) != 3 {
		t.Fatalf("healthy component links = %d, want 3: %#v", len(goodComp.Metadata.Links), goodComp.Metadata.Links)
	}
	// Broken component still gets the link from good.star despite its own failures.
	if len(badComp.Metadata.Links) != 1 || badComp.Metadata.Links[0].Title != "Good" {
		t.Fatalf("broken component links = %#v, want 1 'Good' link", badComp.Metadata.Links)
	}

	// Expect 6 distinct warnings:
	// 1. bad.org/tmpl compile error
	// 2. missing.star loadErr (once, not per entity)
	// 3. invalid starlark filter
	// 4. broken component invalid URL from bad.org/url
	// 5. broken component invalid legacy JSON from swcat/data-envs
	// 6. broken component runtime error from conditional.star
	warnings := r.LinkWarnings()
	if len(warnings) != 6 {
		t.Fatalf("len(LinkWarnings) = %d, want 6:\n%s", len(warnings), strings.Join(warnings, "\n"))
	}
}

func TestAddGeneratedLinks_StarlarkSkipsNonMatchingEntity(t *testing.T) {
	program, err := starlarkinterp.Compile("apis.star", []byte(`def links(entity): return [1 // 0]`))
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	repo := NewRepositoryWithConfig(Config{
		StarlarkLinks: []*StarlarkLink{{
			Filter:  "kind=api",
			File:    "apis.star",
			program: program,
		}},
	})
	repo.AddEntity(&catalog.Component{
		Metadata: &catalog.Metadata{Name: "checkout"},
		Spec:     &catalog.ComponentSpec{Type: "service"},
	})

	repo.addGeneratedLinks()
	if len(repo.LinkWarnings()) != 0 {
		t.Fatalf("unexpected link warnings: %v", repo.LinkWarnings())
	}
}
