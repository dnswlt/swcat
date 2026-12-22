package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/query"
	"github.com/dnswlt/swcat/internal/repo"
	"github.com/dnswlt/swcat/internal/store"
	"github.com/google/go-cmp/cmp"
)

func TestFormatLabels(t *testing.T) {
	type tc struct {
		name      string
		meta      *catalog.Metadata
		want      []string
		wantIsNil bool
	}

	cases := []tc{
		{
			name:      "nil meta",
			meta:      nil,
			want:      nil,
			wantIsNil: true,
		},
		{
			name: "no labels",
			meta: &catalog.Metadata{
				Labels: map[string]string{},
			},
			want:      nil,
			wantIsNil: true,
		},
		{
			name: "single unqualified label",
			meta: &catalog.Metadata{
				Labels: map[string]string{"env": "prod"},
			},
			want: []string{"env: prod"},
		},
		{
			name: "qualified unique tails -> show simple keys",
			meta: &catalog.Metadata{
				Labels: map[string]string{
					"example.com/role": "api",
					"acme.io/tier":     "gold",
				},
			},
			want: []string{
				"role: api",
				"tier: gold",
			},
		},
		{
			name: "ambiguous tails -> keep qualified keys",
			meta: &catalog.Metadata{
				Labels: map[string]string{
					"example.com/role": "api",
					"acme.io/role":     "db",
				},
			},
			want: []string{
				"acme.io/role: db",
				"example.com/role: api",
			},
		},
		{
			name: "mix of unique and ambiguous",
			meta: &catalog.Metadata{
				Labels: map[string]string{
					"example.com/role": "api",
					"acme.io/role":     "db",
					"region":           "eu-west",
				},
			},
			want: []string{
				"acme.io/role: db",
				"example.com/role: api",
				"region: eu-west",
			},
		},
		{
			name: "multiple slashes in key -> cut at first slash",
			meta: &catalog.Metadata{
				Labels: map[string]string{
					"a/b/c": "x",
					"d/e/f": "y",
				},
			},
			want: []string{
				"b/c: x",
				"e/f: y",
			},
		},
		{
			name: "empty values are allowed",
			meta: &catalog.Metadata{
				Labels: map[string]string{
					"team": "",
				},
			},
			want: []string{
				"team: ",
			},
		},
		{
			name: "stable order by displayed key then value",
			meta: &catalog.Metadata{
				Labels: map[string]string{
					"example.com/a": "2",
					"acme.io/a":     "1",
					"b":             "zz",
				},
			},
			want: []string{
				"acme.io/a: 1",
				"b: zz",
				"example.com/a: 2",
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := formatLabels(c.meta)

			if c.wantIsNil {
				if got != nil {
					t.Fatalf("expected nil slice, got: %v", got)
				}
				return
			}

			gotDisplay := make([]string, len(got))
			for i, chip := range got {
				gotDisplay[i] = chip.DisplayString()
			}
			if diff := cmp.Diff(c.want, gotDisplay); diff != "" {
				t.Fatalf("formatLabels() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestGroupOwnedEntities(t *testing.T) {
	owner := catalog.MustParseRef("group:owners/platform")
	otherOwner := catalog.MustParseRef("group:other/platform")
	entities := []catalog.Entity{
		&catalog.Component{
			Metadata: &catalog.Metadata{Name: "worker", Namespace: "apps"},
			Spec:     &catalog.ComponentSpec{Owner: owner},
		},
		&catalog.API{
			Metadata: &catalog.Metadata{Name: "events", Namespace: "apps"},
			Spec:     &catalog.APISpec{Owner: owner},
		},
		&catalog.Component{
			Metadata: &catalog.Metadata{Name: "api", Namespace: "apps"},
			Spec:     &catalog.ComponentSpec{Owner: owner},
		},
		&catalog.Domain{
			Metadata: &catalog.Metadata{Name: "commerce"},
			Spec:     &catalog.DomainSpec{Owner: owner},
		},
		&catalog.System{
			Metadata: &catalog.Metadata{Name: "not-owned"},
			Spec:     &catalog.SystemSpec{Owner: otherOwner},
		},
		&catalog.Resource{
			Metadata: &catalog.Metadata{Name: "unowned"},
			Spec:     &catalog.ResourceSpec{},
		},
	}

	var got []string
	for _, group := range groupOwnedEntities(entities, owner) {
		got = append(got, group.Label)
		for _, entity := range group.Entities {
			got = append(got, entity.GetRef().String())
		}
	}
	want := []string{
		"Domains", "domain:commerce",
		"Components", "component:apps/api", "component:apps/worker",
		"APIs", "api:apps/events",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("groupOwnedEntities() mismatch (-want +got):\n%s", diff)
	}
}

func TestSetQueryParam(t *testing.T) {
	tests := []struct {
		name       string
		requestURI string
		key        string
		value      string
		wantURL    string
	}{
		{
			name:       "add new param",
			requestURI: "/ui/components",
			key:        "q",
			value:      "test",
			wantURL:    "/ui/components?q=test",
		},
		{
			name:       "modify existing param",
			requestURI: "/ui/components?q=old&foo=bar",
			key:        "q",
			value:      "new",
			wantURL:    "/ui/components?foo=bar&q=new",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tt.requestURI, nil)
			gotURL := setQueryParam(req, tt.key, tt.value)

			if gotURL.RequestURI() != tt.wantURL {
				t.Errorf("setQueryParam(%q, %q, %q) got %q, want %q", tt.requestURI, tt.key, tt.value, gotURL.RequestURI(), tt.wantURL)
			}
		})
	}
}

func TestRefOptions(t *testing.T) {
	type args struct {
		refs       []string
		currentRef string
		requestURI string
	}
	tests := []struct {
		name string
		args args
		want []refOption
	}{
		{
			name: "simple path, no existing ref, check selected and URLs",
			args: args{
				refs:       []string{"main", "dev"},
				currentRef: "main",
				requestURI: "/ui/components",
			},
			want: []refOption{
				{Ref: "main", URL: "/ui/ref/main/-/components", Selected: true},
				{Ref: "dev", URL: "/ui/ref/dev/-/components", Selected: false},
			},
		},
		{
			name: "existing ref in path, switch ref, preserve query",
			args: args{
				refs:       []string{"main", "feature-x"},
				currentRef: "feature-x",
				requestURI: "/ui/ref/main/-/systems?env=prod",
			},
			want: []refOption{
				{Ref: "main", URL: "/ui/ref/main/-/systems?env=prod", Selected: false},
				{Ref: "feature-x", URL: "/ui/ref/feature-x/-/systems?env=prod", Selected: true},
			},
		},
		{
			name: "root path with query",
			args: args{
				refs:       []string{"main"},
				currentRef: "main",
				requestURI: "/ui?search=all",
			},
			want: []refOption{
				{Ref: "main", URL: "/ui/ref/main/-/?search=all", Selected: true},
			},
		},
		{
			name: "empty refs list",
			args: args{
				refs:       []string{},
				currentRef: "main",
				requestURI: "/ui/components",
			},
			want: []refOption{},
		},
		{
			name: "ref with multiple path segments",
			args: args{
				refs:       []string{"bugfix/b199", "main"},
				currentRef: "bugfix/b199",
				requestURI: "/ui/ref/main/-/components/my-component",
			},
			want: []refOption{
				{Ref: "bugfix/b199", URL: "/ui/ref/bugfix/b199/-/components/my-component", Selected: true},
				{Ref: "main", URL: "/ui/ref/main/-/components/my-component", Selected: false},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tt.args.requestURI, nil)

			got := refOptions(tt.args.refs, tt.args.currentRef, req)

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Fatalf("refOptions() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestApplyMagicLinks(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "plain text, no refs",
			input: "this is some text",
			want:  "this is some text",
		},
		{
			name:  "single component ref",
			input: "check out component:cache-loader",
			want:  "check out [component:cache-loader](/ui/components/cache-loader)",
		},
		{
			name:  "api ref with namespace",
			input: "use api:external/some-api",
			want:  "use [api:external/some-api](/ui/apis/external%2Fsome-api)",
		},
		{
			name:  "multiple refs",
			input: "system:sys1 depends on resource:res1",
			want:  "[system:sys1](/ui/systems/sys1) depends on [resource:res1](/ui/resources/res1)",
		},
		{
			name:  "ref with context",
			input: "component:c1",
			want:  "[component:c1](/ui/components/c1)",
		},
		{
			name:  "invalid ref kind",
			input: "unknown:foo",
			want:  "unknown:foo",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := applyMagicLinks(ctx, tt.input)
			if got != tt.want {
				t.Errorf("applyMagicLinks() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestApplyMagicLinksWithRepo(t *testing.T) {
	r := repo.NewRepository()
	// Add an entity
	err := r.AddEntity(&catalog.Component{
		Metadata: &catalog.Metadata{
			Name: "my-comp",
		},
	})
	if err != nil {
		t.Fatalf("failed to add entity: %v", err)
	}

	sd := &storeData{repo: r}
	ctx := context.WithValue(context.Background(), ctxRefData, sd)

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "existing entity",
			input: "see component:my-comp",
			want:  "see [component:my-comp](/ui/components/my-comp)",
		},
		{
			name:  "missing entity",
			input: "see component:missing",
			want:  "see component:missing",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := applyMagicLinks(ctx, tt.input)
			if got != tt.want {
				t.Errorf("applyMagicLinks() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMarkdownWithMagicLinks(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "magic link stays in same tab",
			input: "Please see component:my-comp for details.",
			want:  "<p>Please see <a href=\"/ui/components/my-comp\">component:my-comp</a> for details.</p>\n",
		},
		{
			name:  "external https link opens in new tab",
			input: "See [docs](https://example.com/docs).",
			want:  "<p>See <a href=\"https://example.com/docs\" target=\"_blank\" rel=\"noopener noreferrer\">docs</a>.</p>\n",
		},
		{
			name:  "external http link opens in new tab",
			input: "See [docs](http://example.com).",
			want:  "<p>See <a href=\"http://example.com\" target=\"_blank\" rel=\"noopener noreferrer\">docs</a>.</p>\n",
		},
		{
			name:  "external reference link opens in new tab",
			input: "See [docs][1].\n\n[1]: https://example.com/ref",
			want:  "<p>See <a href=\"https://example.com/ref\" target=\"_blank\" rel=\"noopener noreferrer\">docs</a>.</p>\n",
		},
		{
			name:  "external autolink opens in new tab",
			input: "Visit <https://example.com>.",
			want:  "<p>Visit <a href=\"https://example.com\" target=\"_blank\" rel=\"noopener noreferrer\">https://example.com</a>.</p>\n",
		},
		{
			name:  "bare url linkified by GFM opens in new tab",
			input: "Visit https://example.com/status for updates.",
			want:  "<p>Visit <a href=\"https://example.com/status\" target=\"_blank\" rel=\"noopener noreferrer\">https://example.com/status</a> for updates.</p>\n",
		},
		{
			name:  "GFM table renders",
			input: "| A | B |\n| --- | --- |\n| 1 | 2 |",
			want:  "<table>\n<thead>\n<tr>\n<th>A</th>\n<th>B</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td>1</td>\n<td>2</td>\n</tr>\n</tbody>\n</table>\n",
		},
		{
			name:  "relative link stays in same tab",
			input: "See [overview](/ui/systems/foo) or [section](#details).",
			want:  "<p>See <a href=\"/ui/systems/foo\">overview</a> or <a href=\"#details\">section</a>.</p>\n",
		},
		{
			name:  "mailto and email autolink stay without target blank",
			input: "Email [team](mailto:team@example.com) or <team@example.com>.",
			want:  "<p>Email <a href=\"mailto:team@example.com\">team</a> or <a href=\"mailto:team@example.com\">team@example.com</a>.</p>\n",
		},
		{
			name:  "mixed magic link and external link",
			input: "Used by component:my-comp; see [runbook](https://wiki.example.com).",
			want:  "<p>Used by <a href=\"/ui/components/my-comp\">component:my-comp</a>; see <a href=\"https://wiki.example.com\" target=\"_blank\" rel=\"noopener noreferrer\">runbook</a>.</p>\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := markdownWithMagicLinks(ctx, tt.input)
			if err != nil {
				t.Fatalf("markdownWithMagicLinks() error: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("markdownWithMagicLinks() = %q, want %q", string(got), tt.want)
			}
		})
	}
}

func TestExtractEntityRefFromURL(t *testing.T) {
	tests := []struct {
		name    string
		urlPath string
		want    *catalog.Ref
		wantErr bool
	}{
		{
			name:    "simple component URL",
			urlPath: "/ui/components/my-comp",
			want:    catalog.MustParseRef("component:my-comp"),
		},
		{
			name:    "component URL with namespace",
			urlPath: "/ui/components/ns1%2Fmy-comp",
			want:    catalog.MustParseRef("component:ns1/my-comp"),
		},
		{
			name:    "ref URL with component",
			urlPath: "/ui/ref/main/-/components/my-comp",
			want:    catalog.MustParseRef("component:my-comp"),
		},
		{
			name:    "ref URL with namespace",
			urlPath: "/ui/ref/feature/branch/-/components/ns1%2Fmy-comp",
			want:    catalog.MustParseRef("component:ns1/my-comp"),
		},
		{
			name:    "api URL",
			urlPath: "/ui/apis/my-api",
			want:    catalog.MustParseRef("api:my-api"),
		},
		{
			name:    "system URL",
			urlPath: "/ui/systems/my-system",
			want:    catalog.MustParseRef("system:my-system"),
		},
		{
			name:    "domain URL",
			urlPath: "/ui/domains/my-domain",
			want:    catalog.MustParseRef("domain:my-domain"),
		},
		{
			name:    "resource URL",
			urlPath: "/ui/resources/my-resource",
			want:    catalog.MustParseRef("resource:my-resource"),
		},
		{
			name:    "group URL",
			urlPath: "/ui/groups/my-group",
			want:    catalog.MustParseRef("group:my-group"),
		},
		{
			name:    "invalid kind part",
			urlPath: "/ui/unknown/foo",
			wantErr: true,
		},
		{
			name:    "trailing stuff",
			urlPath: "/ui/components/foo/other",
			wantErr: true,
		},
		{
			name:    "too few segments",
			urlPath: "/ui/components",
			wantErr: true,
		},
		{
			name:    "empty path",
			urlPath: "",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := extractEntityRef(tt.urlPath)
			if (err != nil) != tt.wantErr {
				t.Errorf("extractEntityRef() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr {
				if diff := cmp.Diff(tt.want, got); diff != "" {
					t.Errorf("extractEntityRef() mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}

func TestQueryTermAndChipQuery(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{
			name: "plain tag",
			got:  (&FormattedChip{Type: "tag", Value: "java"}).Query(),
			want: "tag=java",
		},
		{
			name: "tag with spaces",
			got:  (&FormattedChip{Type: "tag", Value: "my tag"}).Query(),
			want: "tag='my tag'",
		},
		{
			name: "tag matching keyword AND",
			got:  (&FormattedChip{Type: "tag", Value: "AND"}).Query(),
			want: "tag='AND'",
		},
		{
			name: "tag with single quote uses double quotes",
			got:  (&FormattedChip{Type: "tag", Value: "don't"}).Query(),
			want: `tag="don't"`,
		},
		{
			name: "simple label",
			got:  (&FormattedChip{Type: "label", Key: "env", Value: "prod"}).Query(),
			want: "label='env=prod'",
		},
		{
			name: "qualified label",
			got:  (&FormattedChip{Type: "label", Key: "example.com/tier", Value: "1"}).Query(),
			want: "label='example.com/tier=1'",
		},
		{
			name: "type facet",
			got:  queryTerm("type", "service"),
			want: "type=service",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
			if _, err := query.Parse(tt.got); err != nil {
				t.Errorf("query.Parse(%q) failed: %v", tt.got, err)
			}
		})
	}
}

func TestClickableFacetsRendered(t *testing.T) {
	s := newTestServer(t, store.NewDiskStore("../../examples/flights"))
	h := s.Handler()

	t.Run("components list links owner", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/ui/components", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `href="/ui/groups/`) {
			t.Errorf("expected clickable owner group link in components table")
		}
	})

	t.Run("detail page renders clickable tag and label chips", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/ui/components/flights-avail-checker", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `href='/ui/entities?q=tag%3dtier-1'`) {
			t.Errorf("expected clickable tag chip link in detail page")
		}
		if !strings.Contains(body, `href='/ui/entities?q=label%3d%27flights%2flanguage%3djava%27'`) {
			t.Errorf("expected clickable label chip link in detail page")
		}
	})

	t.Run("following rendered tag and label chip URLs filters matching entities", func(t *testing.T) {
		for _, url := range []string{
			"/ui/entities?q=tag%3dtier-1",
			"/ui/entities?q=label%3d%27flights%2flanguage%3djava%27",
		} {
			req := httptest.NewRequest(http.MethodGet, url, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: status = %d, want 200", url, rec.Code)
			}
			body := rec.Body.String()
			if strings.Contains(body, "Invalid query") {
				t.Fatalf("%s: chip query failed to parse:\n%s", url, body)
			}
			if !strings.Contains(body, `flights-avail-checker`) {
				t.Errorf("%s: expected flights-avail-checker in filtered search results", url)
			}
		}
	})
}
