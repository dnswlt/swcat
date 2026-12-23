package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/comments"
	"github.com/dnswlt/swcat/internal/dot"
	"github.com/dnswlt/swcat/internal/lint"
	"github.com/dnswlt/swcat/internal/plugins"
	"github.com/dnswlt/swcat/internal/repo"
	"github.com/dnswlt/swcat/internal/store"
)

func TestPluginToolbarUsesRequestCatalog(t *testing.T) {
	s := newTestServer(t, store.NewDiskStore("../../testdata/test1"))
	registry, err := plugins.NewRegistry(&plugins.Config{Plugins: map[string]*plugins.Definition{
		"payments-plugin": {
			Kind: "TimestampPlugin", Trigger: "consumesApis[domain=payments]",
			Inhibit: "consumesApis[tag=restricted]",
		},
	}}, plugins.Services{})
	if err != nil {
		t.Fatal(err)
	}
	s.pluginRegistry = registry
	for _, tc := range []struct {
		domain     string
		restricted bool
		want       bool
	}{
		{"payments", false, true},
		{"other", false, false},
		{"payments", true, false},
		{"payments", false, true},
	} {
		// Reuse entity identities across snapshots to catch a resolver retained
		// from another request or catalog revision.
		api := &catalog.API{Metadata: &catalog.Metadata{Name: "api"}, Spec: &catalog.APISpec{}}
		api.SetDomain(catalog.MustParseRef("domain:" + tc.domain))
		if tc.restricted {
			api.Metadata.Tags = []string{"restricted"}
		}
		component := &catalog.Component{Metadata: &catalog.Metadata{Name: "consumer"}, Spec: &catalog.ComponentSpec{
			ConsumesAPIs: []*catalog.LabelRef{{Ref: api.GetRef()}},
		}}
		repository := repo.NewRepository()
		for _, entity := range []catalog.Entity{api, component} {
			if err := repository.AddEntity(entity); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(http.MethodGet, "/ui/components/consumer", nil)
		req = req.WithContext(context.WithValue(req.Context(), ctxRefData, &storeData{repo: repository}))
		params := map[string]any{"Entity": component, "ReadOnly": true}
		fragment, err := s.renderTemplateFragment(req, "entity_toolbar.html", params)
		if err != nil {
			t.Fatal(err)
		}
		rr := httptest.NewRecorder()
		s.serveHTMLPage(rr, req, "entity_toolbar.html", params)
		if rr.Code != http.StatusOK {
			t.Fatalf("page status %d: %s", rr.Code, rr.Body.String())
		}
		for _, html := range []string{string(fragment), rr.Body.String()} {
			if got := strings.Contains(html, "payments-plugin"); got != tc.want {
				t.Fatalf("domain=%s restricted=%v: plugin visible=%v, want %v", tc.domain, tc.restricted, got, tc.want)
			}
		}
	}
}

// fakeRunner is a fake implementation of dot.Runner.
type fakeRunner struct {
	calls atomic.Int32
}

func (f *fakeRunner) Run(ctx context.Context, dotSource string) ([]byte, error) {
	f.calls.Add(1)
	// Minimal valid SVG; enough for downstream parsing if needed
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"></svg>`), nil
}

func (f *fakeRunner) Close() error {
	return nil
}

// newServer creates a Server with real templates (BaseDir = repo root)
// and a fake dot runner.
func newTestServer(t *testing.T, st store.Source) *Server {
	t.Helper()

	s, err := NewServer(ServerOptions{
		Addr:    "127.0.0.1:0",
		BaseDir: "../..", // loads templates from <repo-root>/templates
		DotPath: "dot",
	}, st)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	fr := &fakeRunner{}
	s.dotRunner = fr // ensure we never invoke real dot in handler tests

	return s
}

// ---- Tests ------------------------------------------------------------------

func TestHealth_OK(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	h := s.Handler()

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rr := httptest.NewRecorder()

	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}
	if got := rr.Body.String(); got != "OK\n" {
		t.Fatalf("body = %q, want %q", got, "OK\n")
	}
}

func TestRoot_Redirect(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	h := s.Handler()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()

	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusTemporaryRedirect)
	}
	if loc := rr.Header().Get("Location"); loc != "/ui/components" {
		t.Fatalf("Location = %q, want %q", loc, "/ui/components")
	}
}

func TestListPages_RenderLinksForAllKinds(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	h := s.Handler()

	cases := []struct {
		name       string
		path       string
		expectHref string
	}{
		{"components", "/ui/components", "/ui/components/test-component"},
		{"systems", "/ui/systems", "/ui/systems/test-system"},
		{"resources", "/ui/resources", "/ui/resources/test-resource"},
		{"apis", "/ui/apis", "/ui/apis/test-api"},
		{"domains", "/ui/domains", "/ui/domains/test-domain"},
		{"groups", "/ui/groups", "/ui/groups/test-group"},
		{"entities", "/ui/entities", "/ui/systems/test-system"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			h.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
			}
			if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Fatalf("Content-Type = %q, want prefix %q", ct, "text/html")
			}

			body := rr.Body.String()
			if !strings.Contains(body, tc.expectHref) {
				max := min(600, len(body))
				t.Fatalf("[%s] expected link %q not found; body (truncated):\n%s",
					tc.name, tc.expectHref, body[:max])
			}
		})
	}
}

func TestComponentDetail_TriggersDotAndCaches(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")

	s := newTestServer(t, st) // real templates, fake dot runner
	h := s.Handler()

	// Access the fake runner to inspect call count
	fr, ok := s.dotRunner.(*fakeRunner)
	if !ok {
		t.Fatalf("dotRunner is not *fakeRunner (got %T)", s.dotRunner)
	}
	before := fr.calls.Load()

	// First request should render and invoke dot once
	rr1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/ui/components/test-component", nil)
	h.ServeHTTP(rr1, req1)

	if rr1.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr1.Code, http.StatusOK)
	}
	if ct := rr1.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want prefix %q", ct, "text/html")
	}
	if body := rr1.Body.String(); !strings.Contains(body, "<svg") {
		t.Fatalf("expected embedded <svg> not found in response body")
	}

	afterFirst := fr.calls.Load()
	if afterFirst != before+1 {
		t.Fatalf("dot.Run calls = %d, want %d", afterFirst, before+1)
	}

	// Second request should hit cache and NOT invoke dot again
	rr2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/ui/components/test-component", nil)
	h.ServeHTTP(rr2, req2)

	if rr2.Code != http.StatusOK {
		t.Fatalf("status (second) = %d, want %d", rr2.Code, http.StatusOK)
	}
	afterSecond := fr.calls.Load()
	if afterSecond != afterFirst {
		t.Fatalf("dot.Run calls after cache = %d, want %d", afterSecond, afterFirst)
	}
}

// The neighbors view of a component has a tab next to the details view, which
// stays the default, so that links from before it existed show what they did.
func TestComponentDetail_NeighborsView(t *testing.T) {
	s := newTestServer(t, store.NewDiskStore("../../testdata/neighbors"))
	h := s.Handler()
	get := func(query string) string {
		t.Helper()
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/components/focal"+query, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", query, rr.Code)
		}
		return rr.Body.String()
	}
	fr := s.dotRunner.(*fakeRunner)

	for _, query := range []string{"", "?e=api:own-api", "?view=details"} {
		body := get(query)
		if !strings.Contains(body, "Expand APIs") || strings.Contains(body, `class="api-port"`) {
			t.Errorf("GET %q does not show the details view", query)
		}
		if !strings.Contains(body, "view=neighbors") {
			t.Errorf("GET %q has no tab for the neighbors view", query)
		}
	}

	before := fr.calls.Load()
	body := get("?view=neighbors&e=api:own-api")
	if n := fr.calls.Load() - before; n != 0 {
		t.Errorf("neighbors view: %d dot calls, want 0", n)
	}
	if strings.Contains(body, "Expand APIs") || !strings.Contains(body, `class="api-port"`) {
		t.Error("view=neighbors does not show the neighbors view")
	}
	// Switching back finds the expanded APIs as they were left.
	if !strings.Contains(body, "e=api%3Aown-api&amp;view=details") {
		t.Error("the details tab drops e=")
	}

	// Clicking a port opens its API, which is not a node of the diagram.
	meta := relationshipsSidecar(t, body)
	if len(meta.Ports) == 0 {
		t.Fatal("sidecar has no ports")
	}
	for id, p := range meta.Ports {
		if meta.Routes.Entities[p.Ref] == "" {
			t.Errorf("port %s: no route for %s", id, p.Ref)
		}
	}

	// Clicking a component stays in the view, and only that view's links say so.
	for ref, want := range map[string]string{
		"component:consumer": "/ui/components/consumer?view=neighbors",
		"resource:db":        "/ui/resources/db",
		"api:own-api":        "/ui/apis/own-api",
	} {
		if got := meta.Routes.Entities[ref]; got != want {
			t.Errorf("neighbors view: route for %s = %q, want %q", ref, got, want)
		}
	}
	details := relationshipsSidecar(t, get("?e=api:own-api"))
	if got, want := details.Routes.Entities["component:consumer"], "/ui/components/consumer"; got != want {
		t.Errorf("details view: route for consumer = %q, want %q", got, want)
	}
}

// Following the data-toggle of an API, as the frontend does on shift-click,
// collapses or expands it, and following it again undoes that.
func TestComponentDetail_NeighborsToggle(t *testing.T) {
	s := newTestServer(t, store.NewDiskStore("../../testdata/neighbors"))
	h := s.Handler()
	get := func(query string) string {
		t.Helper()
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/components/hub?view=neighbors"+query, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", query, rr.Code)
		}
		return rr.Body.String()
	}
	const (
		widePile      = `class="node summary-node" data-api="api:wide-api" data-toggle="expand">`
		widePort      = `class="api-port" data-api="api:wide-api" data-toggle="expand">`
		wide4         = `<g id="component:wide-4"`
		providersPile = `class="node summary-node" data-api="api:hub-api" data-toggle="collapse">`
		hubPort       = `class="api-port" data-api="api:hub-api" data-toggle="collapse">`
		consumersPile = `class="node summary-node" data-api="api:hub-api" data-toggle="cc">`
		ownPort       = `class="api-port" data-api="api:hub-api" data-toggle="cc">`
	)
	// A port stays when its API is collapsed, so that the API can be opened.
	for _, tc := range []struct {
		query     string
		has, lack []string
	}{
		{"", []string{widePile, widePort, ">4 providers<", hubPort, ownPort}, []string{wide4, providersPile, consumersPile}},
		{"&expand=api:wide-api", []string{wide4, widePort}, []string{widePile}},
		{"&collapse=api:hub-api", []string{providersPile, hubPort, ">1 provider<"}, []string{consumersPile}},
		{"&cc=api:hub-api", []string{consumersPile, ownPort, ">2 consumers<"}, []string{providersPile}},
	} {
		body := get(tc.query)
		for _, want := range tc.has {
			if !strings.Contains(body, want) {
				t.Errorf("GET %q lacks %s", tc.query, want)
			}
		}
		for _, bad := range tc.lack {
			if strings.Contains(body, bad) {
				t.Errorf("GET %q has %s", tc.query, bad)
			}
		}
		// Collapsed components are linked from the tooltips that list them.
		if meta := relationshipsSidecar(t, body); meta.Routes.Entities["component:wide-2"] == "" {
			t.Errorf("GET %q: no route for wide-2", tc.query)
		}
	}

	// Values that change nothing give the same diagram.
	diagram := func(query string) string {
		t.Helper()
		_, rest, _ := strings.Cut(get(query), `graphviz-svg"`)
		svg, _, ok := strings.Cut(rest, "</svg>")
		if !ok {
			t.Fatalf("GET %q has no diagram", query)
		}
		return svg
	}
	if diagram("") != diagram("&collapse=api:wide-api&expand=api:hub-api&expand=not-a-ref&cc=api:own-api") {
		t.Error("params that change nothing change the diagram")
	}
}

// The limits come from swcat.yml, and the diagram names the param that undoes
// what they collapse.
func TestComponentDetail_NeighborLimitsFromConfig(t *testing.T) {
	catalogYAML, err := os.ReadFile("../../testdata/neighbors/catalog/neighbors.yml")
	if err != nil {
		t.Fatal(err)
	}
	dir := writeCatalogFixture(t, map[string]string{
		"catalog/neighbors.yml": string(catalogYAML),
		"swcat.yml":             "svg:\n  neighborsMaxProviders: 4\n  neighborsMaxConsumers: 1\n",
	})
	h := newTestServer(t, store.NewDiskStore(dir)).Handler()
	const (
		wide4         = `<g id="component:wide-4"`
		widePort      = `data-api="api:wide-api" data-toggle="collapse">`
		consumersPile = `class="node summary-node" data-api="api:hub-api" data-toggle="ec">`
		ownPort       = `class="api-port" data-api="api:hub-api" data-toggle="ec">`
	)
	for query, pile := range map[string]bool{"": true, "&ec=api:hub-api": false} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/components/hub?view=neighbors"+query, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %q: status = %d", query, rr.Code)
		}
		body := rr.Body.String()
		for _, want := range []string{wide4, widePort, ownPort} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %q lacks %s", query, want)
			}
		}
		if got := strings.Contains(body, consumersPile); got != pile {
			t.Errorf("GET %q: consumers collapsed = %t, want %t", query, got, pile)
		}
	}
}

// A param one view ignores must not make it render and cache the same diagram
// again: the internal view ignores s= and detail=.
func TestSystemDetail_CacheKeyHasOnlyParamsTheViewUses(t *testing.T) {
	s := newTestServer(t, store.NewDiskStore("../../testdata/test1"))
	h := s.Handler()
	get := func(query string) {
		t.Helper()
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/systems/test-system"+query, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", query, rr.Code)
		}
	}
	fr := s.dotRunner.(*fakeRunner)

	// The internal view goes through dot, so a cache hit shows as no new call.
	get("?view=internal")
	get("?view=internal&detail=all&s=system:other")
	if n := fr.calls.Load(); n != 1 {
		t.Errorf("internal view: dot calls = %d, want 1", n)
	}
	get("?view=internal&labels=off")
	if n := fr.calls.Load(); n != 2 {
		t.Errorf("internal view without labels: dot calls = %d, want 2", n)
	}
}

// Views that are laid out in process are cheap to render, so they leave the
// cache to those that need dot.
func TestInProcessViewsAreNotCached(t *testing.T) {
	s := newTestServer(t, store.NewDiskStore("../../testdata/mutual"))
	h := s.Handler()
	data, err := s.loadStoreData("")
	if err != nil {
		t.Fatal(err)
	}
	fr := s.dotRunner.(*fakeRunner)
	for _, tc := range []struct {
		path string
		want int // cached diagrams, and dot calls, after all requests so far
	}{
		{"/ui/systems/a?view=external", 0},
		{"/ui/systems/a?view=external&detail=systems", 0},
		{"/ui/domains/left?view=external", 0},
		{"/ui/components/a-service?view=neighbors", 0},
		{"/ui/systems/a?view=internal", 1},
		{"/ui/components/a-service", 2},
	} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", tc.path, rr.Code)
		}
		if cached, calls := data.svgCache.Len(), int(fr.calls.Load()); cached != tc.want || calls != tc.want {
			t.Errorf("after GET %s: %d cached diagrams, %d dot calls, want %d", tc.path, cached, calls, tc.want)
		}
	}
}

// hide= leaves entities out of the internal view, each with a chip that brings
// it back. Values that name no part of the system are ignored.
func TestSystemDetail_HiddenEntities(t *testing.T) {
	s := newTestServer(t, store.NewDiskStore("../../testdata/test1"))
	h := s.Handler()
	get := func(query string) string {
		t.Helper()
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/systems/test-system"+query, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d", query, rr.Code)
		}
		return rr.Body.String()
	}
	chipRe := regexp.MustCompile(`title="Show ([^"]+) again"`)
	chips := func(body string) []string {
		var names []string
		for _, m := range chipRe.FindAllStringSubmatch(body, -1) {
			names = append(names, m[1])
		}
		return names
	}

	body := get("?view=internal")
	if !strings.Contains(body, `data-shift-click="hide"`) || !strings.Contains(body, "Shift-click an entity to hide it.") {
		t.Error("internal view without hidden entities lacks the shift-click marker or the hint")
	}

	// test-domain is no part of the system, the system itself is not drawn in
	// its internal view, and not-a-ref is no ref at all.
	body = get("?view=internal&hide=resource:test-resource&hide=api:test-api" +
		"&hide=domain:test-domain&hide=system:test-system&hide=not-a-ref")
	if got, want := chips(body), []string{"test-api", "test-resource"}; !slices.Equal(got, want) {
		t.Errorf("chips = %v, want %v", got, want)
	}
	// Each chip names only its own entity; relationships.js builds the request.
	if !strings.Contains(body, `data-chip-action="unhide"`) || !strings.Contains(body, `data-entity-ref="api:test-api"`) {
		t.Errorf("no chip that shows test-api again; body:\n%s", body)
	}

	// The same hidden set, in another order, is the same diagram.
	fr := s.dotRunner.(*fakeRunner)
	before := fr.calls.Load()
	get("?view=internal&hide=api:test-api&hide=resource:test-resource")
	if n := fr.calls.Load() - before; n != 0 {
		t.Errorf("reordered hide=: %d new dot calls, want 0", n)
	}

	if body := get("?hide=api:test-api"); strings.Contains(body, "data-shift-click") || len(chips(body)) > 0 {
		t.Error("the external view offers hiding")
	}
}

func TestDetailPages_RenderSVGAndName(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")

	s := newTestServer(t, st)
	h := s.Handler()

	cases := []struct {
		name       string
		path       string
		expectText string // substring we expect to see (entity id)
	}{
		{"component", "/ui/components/test-component", "test-component"},
		{"system", "/ui/systems/test-system", "test-system"},
		{"api", "/ui/apis/test-api", "test-api"},
		{"resource", "/ui/resources/test-resource", "test-resource"},
		{"domain", "/ui/domains/test-domain", "test-domain"},
		// NOTE: groups do NOT render SVG
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			h.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
			}
			if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Fatalf("Content-Type = %q, want prefix %q", ct, "text/html")
			}

			body := rr.Body.String()
			if !strings.Contains(body, "<svg") {
				t.Fatalf("[%s] expected embedded <svg> not found", tc.name)
			}
			if !strings.Contains(body, tc.expectText) {
				max := min(600, len(body))
				t.Fatalf("[%s] expected text %q not found; body (truncated):\n%s",
					tc.name, tc.expectText, body[:max])
			}
		})
	}
}

func TestDetail_LintFindings(t *testing.T) {
	testDataDir := "../../testdata/linting"
	st := store.NewDiskStore(testDataDir)

	s, err := NewServer(ServerOptions{
		Addr:    "127.0.0.1:0",
		BaseDir: "../..",
		DotPath: "dot",
	}, st)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	s.dotRunner = &fakeRunner{}
	h := s.Handler()

	testCases := []struct {
		name     string
		url      string
		expected []string
	}{
		{
			"System findings",
			"/ui/systems/lint-test-system",
			[]string{"2 lint findings", "Missing description", "[has-description]", "[has-docs-link]"},
		},
		{
			"API provider violation",
			"/ui/apis/providerless-api",
			[]string{"api-has-provider", "The API must have at least one provider component"},
		},
		{
			"Domain label violation",
			"/ui/domains/test-domain",
			[]string{"domain-has-org"},
		},
		{
			"Component link type violation",
			"/ui/components/docless-component",
			[]string{"has-docs-link", "Consider adding a link of type &#39;docs&#39;"},
		},
		{
			"Search by lint severity",
			"/ui/entities?q=lint:error",
			[]string{"providerless-api"},
		},
		{
			"Lint findings page",
			"/ui/lint",
			[]string{"Lint findings", "Owner: test-group", "System", "lint-test-system", "providerless-api", "[api-has-provider]"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.url, nil)
			h.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
			}

			body := rr.Body.String()
			for _, exp := range tc.expected {
				if !strings.Contains(body, exp) {
					t.Errorf("expected string %q not found in response for %s", exp, tc.url)
				}
			}

			// Negative check for search
			if tc.name == "Search by lint severity" {
				if strings.Contains(body, "lint-test-system") {
					t.Errorf("expected 'lint-test-system' (severity: warn) to be absent in search results for 'lint:error'")
				}
			}
		})
	}
}

func TestDetail_NotFound_AllKinds(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	h := s.Handler()

	fr := s.dotRunner.(*fakeRunner)
	start := fr.calls.Load()

	for _, url := range []string{
		"/ui/components/nope",
		"/ui/systems/nope",
		"/ui/resources/nope",
		"/ui/apis/nope",
		"/ui/domains/nope",
		"/ui/groups/nope",
	} {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, url, nil)
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want %d", url, rr.Code, http.StatusNotFound)
		}
	}

	if got := fr.calls.Load(); got != start {
		t.Fatalf("dot.Run should not be called on 404s; calls %d -> %d", start, got)
	}
}
func TestGroupDetail_OK_NoSVG(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	h := s.Handler()

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/ui/groups/test-group", nil)
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}
	if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want prefix %q", ct, "text/html")
	}

	body := rr.Body.String()
	if !strings.Contains(body, "test-group") {
		t.Fatalf("expected text %q not found; body (truncated):\n%s",
			"test-group", body[:min(600, len(body))])
	}

	for _, want := range []string{
		"Owned entities",
		"Domains",
		`href="/ui/domains/test-domain"`,
		"Systems",
		`href="/ui/systems/test-system"`,
		"Components",
		`href="/ui/components/test-component"`,
		"APIs",
		`href="/ui/apis/test-api"`,
		"Resources",
		`href="/ui/resources/test-resource"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("expected %q in group detail page", want)
		}
	}
}

func TestServeEntitiesJSON_OK(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	h := s.Handler()

	req := httptest.NewRequest(http.MethodGet, "/catalog/entities", nil)
	rr := httptest.NewRecorder()

	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/json; charset=UTF-8" {
		t.Fatalf("Content-Type = %q, want %q", ct, "application/json; charset=UTF-8")
	}

	var response map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("failed to unmarshal JSON response: %v", err)
	}

	entities, ok := response["entities"].([]any)
	if !ok {
		t.Fatalf("response does not contain 'entities' array")
	}
	if len(entities) == 0 {
		t.Fatalf("expected at least one entity, got 0")
	}

	// Check for a known entity
	foundComponent := false
	for _, entity := range entities {
		eMap, ok := entity.(map[string]any)
		if !ok {
			continue
		}
		metadata, ok := eMap["metadata"].(map[string]any)
		if !ok {
			continue
		}
		if name, ok := metadata["name"].(string); ok && name == "test-component" {
			foundComponent = true
			break
		}
	}
	if !foundComponent {
		t.Fatalf("expected to find 'test-component' in the response")
	}
}

func TestServeEntitiesJSON_WithQuery(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	h := s.Handler()

	req := httptest.NewRequest(http.MethodGet, "/catalog/entities?q=kind:component", nil)
	rr := httptest.NewRecorder()

	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/json; charset=UTF-8" {
		t.Fatalf("Content-Type = %q, want %q", ct, "application/json; charset=UTF-8")
	}

	var response map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("failed to unmarshal JSON response: %v", err)
	}

	entities, ok := response["entities"].([]any)
	if !ok {
		t.Fatalf("response does not contain 'entities' array")
	}
	if len(entities) == 0 {
		t.Fatalf("expected at least one entity, got 0")
	}

	// Check that only components are returned
	for _, entity := range entities {
		eMap, ok := entity.(map[string]any)
		if !ok {
			t.Fatalf("entity is not a map")
		}
		kind, ok := eMap["kind"].(string)
		if !ok {
			t.Fatalf("entity does not have a 'kind' field")
		}
		if kind != "Component" {
			t.Fatalf("expected only entities of kind 'Component', got %q", kind)
		}
	}
}

func testCopyCatalog(t *testing.T) (store.Source, string) {
	t.Helper()
	dir := t.TempDir()
	catDir := filepath.Join(dir, store.CatalogDir)
	if err := os.Mkdir(catDir, 0755); err != nil {
		t.Fatal(err)
	}
	tmpfile, err := os.CreateTemp(catDir, "catalog-*.yml")
	if err != nil {
		t.Fatal(err)
	}

	src, err := os.Open("../../testdata/test1/catalog/catalog.yml")
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()

	_, err = io.Copy(tmpfile, src)
	if err != nil {
		t.Fatal(err)
	}
	tmpfile.Close()

	return store.NewDiskStore(dir), tmpfile.Name()
}

func TestCreateEntity_OK(t *testing.T) {
	// Create a temporary copy of the catalog file
	st, tmpfile := testCopyCatalog(t)
	s := newTestServer(t, st)
	h := s.Handler()

	newEntityYAML := `
apiVersion: swcat/v1
kind: Component
metadata:
  name: new-component
spec:
  type: service
  lifecycle: experimental
  owner: test-group
  system: test-system
`
	form := url.Values{}
	form.Set("cloned_from", "component:default/test-component")
	form.Set("yaml", newEntityYAML)

	req := httptest.NewRequest(http.MethodPost, "/ui/entities", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}

	redirectURL := rr.Header().Get("HX-Redirect")
	if redirectURL != "/ui/components/new-component" {
		t.Fatalf("HX-Redirect = %q, want %q", redirectURL, "/ui/components/new-component")
	}

	// Check if the entity was actually created in the repo
	ref, _ := catalog.ParseRef("component:default/new-component")
	rd, err := s.loadStoreData("")
	if err != nil {
		t.Fatalf("no data for default ref in store?")
	}
	if rd.repo.Entity(ref) == nil {
		t.Fatalf("entity was not created in the repository")
	}

	// Check if the file was updated
	updatedContent, err := os.ReadFile(tmpfile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updatedContent), "new-component") {
		t.Fatalf("new component was not written to the catalog file")
	}
}

func TestCreateEntity_ReadOnly(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	s.opts.ReadOnly = true // Set read-only mode
	h := s.Handler()

	newEntityYAML := `
apiVersion: swcat/v1
kind: Component
metadata:
  name: new-component
spec:
  type: service
  lifecycle: experimental
  owner: test-group
  system: test-system
`
	form := url.Values{}
	form.Set("cloned_from", "component:default/test-component")
	form.Set("yaml", newEntityYAML)

	req := httptest.NewRequest(http.MethodPost, "/ui/entities", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusPreconditionFailed {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusPreconditionFailed)
	}
}

func TestCreateEntity_MissingSystem(t *testing.T) {
	// Create a temporary copy of the catalog file
	st, _ := testCopyCatalog(t)
	s := newTestServer(t, st)
	h := s.Handler()

	newEntityYAML := `
apiVersion: swcat/v1
kind: Component
metadata:
  name: new-component
spec:
  type: service
  lifecycle: experimental
  owner: test-group
`
	form := url.Values{}
	form.Set("cloned_from", "component:default/test-component")
	form.Set("yaml", newEntityYAML)

	req := httptest.NewRequest(http.MethodPost, "/ui/entities", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}

	body := rr.Body.String()
	expectedError := "Invalid entity"
	if !strings.Contains(body, expectedError) {
		t.Fatalf("expected validation error %q not found in body: %s", expectedError, body)
	}
}

func TestUpdateEntity_OK(t *testing.T) {
	// Create a temporary copy of the catalog file
	st, tmpfile := testCopyCatalog(t)
	s := newTestServer(t, st)
	h := s.Handler()

	updatedEntityYAML := `
apiVersion: swcat/v1
kind: Component
metadata:
  name: test-component
  title: Updated Test Component
spec:
  type: service
  lifecycle: production
  owner: test-group
  system: test-system
`
	form := url.Values{}
	form.Set("yaml", updatedEntityYAML)

	req := httptest.NewRequest(http.MethodPost, "/ui/entities/component:default%2Ftest-component/edit", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}

	redirectURL := rr.Header().Get("HX-Redirect")
	if redirectURL != "/ui/components/test-component" {
		t.Fatalf("HX-Redirect = %q, want %q", redirectURL, "/ui/components/test-component")
	}

	// Check if the entity was actually updated in the repo
	ref, _ := catalog.ParseRef("component:default/test-component")
	rd, err := s.loadStoreData("")
	if err != nil {
		t.Fatalf("no data for default ref in store?")
	}
	entity := rd.repo.Entity(ref)
	if entity == nil {
		t.Fatalf("entity not found in the repository")
	}
	if entity.GetMetadata().Title != "Updated Test Component" {
		t.Fatalf("entity was not updated in the repository")
	}

	// Check if the file was updated
	updatedContent, err := os.ReadFile(tmpfile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updatedContent), "Updated Test Component") {
		t.Fatalf("updated component was not written to the catalog file")
	}
}

func TestUpdateEntity_ReadOnly(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	s.opts.ReadOnly = true // Set read-only mode
	h := s.Handler()

	updatedEntityYAML := `
apiVersion: swcat/v1
kind: Component
metadata:
  name: test-component
  title: Updated Test Component
spec:
  type: service
  lifecycle: production
  owner: test-group
  system: test-system
`
	form := url.Values{}
	form.Set("yaml", updatedEntityYAML)

	req := httptest.NewRequest(http.MethodPost, "/ui/entities/component:default%2Ftest-component/edit", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusPreconditionFailed {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusPreconditionFailed)
	}
}

func TestUpdateEntity_NotFound(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	h := s.Handler()

	updatedEntityYAML := `
apiVersion: swcat/v1
kind: Component
metadata:
  name: not-found-component
  title: Updated Test Component
spec:
  type: service
  lifecycle: production
  owner: test-group
  system: test-system
`
	form := url.Values{}
	form.Set("yaml", updatedEntityYAML)

	req := httptest.NewRequest(http.MethodPost, "/ui/entities/component:default%2Fnot-found-component/edit", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusNotFound)
	}
}

func TestUpdateEntity_IDChange(t *testing.T) {
	// Create a temporary copy of the catalog file
	st, _ := testCopyCatalog(t)
	s := newTestServer(t, st)
	h := s.Handler()

	updatedEntityYAML := `
apiVersion: swcat/v1
kind: Component
metadata:
  name: new-name-for-component
  title: Updated Test Component
spec:
  type: service
  lifecycle: production
  owner: test-group
  system: test-system
`
	form := url.Values{}
	form.Set("yaml", updatedEntityYAML)

	req := httptest.NewRequest(http.MethodPost, "/ui/entities/component:default%2Ftest-component/edit", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}

	body := rr.Body.String()
	if !strings.Contains(body, "Updated entity ID does not match original") {
		t.Fatalf("expected error message not found in body: %s", body)
	}
}

func TestDeleteEntity_OK(t *testing.T) {
	// Create a temporary copy of the catalog file
	st, tmpfile := testCopyCatalog(t)
	s := newTestServer(t, st)
	h := s.Handler()

	req := httptest.NewRequest(http.MethodPost, "/ui/entities/component:default%2Ftest-component/delete", nil)
	req.Header.Set("HX-Request", "true")

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}

	redirectURL := rr.Header().Get("HX-Redirect")
	if redirectURL != "/ui/systems/test-system" {
		t.Fatalf("HX-Redirect = %q, want %q", redirectURL, "/ui/systems/test-system")
	}

	// Check if the entity was actually deleted from the repo
	ref, _ := catalog.ParseRef("component:default/test-component")
	rd, err := s.loadStoreData("")
	if err != nil {
		t.Fatalf("no data for default ref in store?")
	}
	if rd.repo.Entity(ref) != nil {
		t.Fatalf("entity was not deleted from the repository")
	}

	// Check if the file was updated
	updatedContent, err := os.ReadFile(tmpfile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(updatedContent), "name: test-component") {
		t.Fatalf("deleted component was found in the catalog file")
	}
}

func TestDeleteEntity_ReadOnly(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	s.opts.ReadOnly = true // Set read-only mode
	h := s.Handler()

	req := httptest.NewRequest(http.MethodPost, "/ui/entities/component:default%2Ftest-component/delete", nil)
	req.Header.Set("HX-Request", "true")

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusPreconditionFailed {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusPreconditionFailed)
	}
}

func TestDeleteEntity_NotFound(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	h := s.Handler()

	req := httptest.NewRequest(http.MethodPost, "/ui/entities/component:default%2Fnot-found-component/delete", nil)
	req.Header.Set("HX-Request", "true")

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusNotFound)
	}
}

func TestExtractEntityRef(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		want    string
		wantErr bool
	}{
		{
			name: "Standard with edit suffix",
			url:  "http://localhost/ui/entities/component:my-service/edit",
			want: "component:my-service",
		},
		{
			name: "Encoded slash in ref (namespace/name)",
			url:  "http://localhost/ui/entities/component:my-ns%2Fmy-service/edit",
			want: "component:my-ns/my-service",
		},
		{
			name: "No suffix",
			url:  "http://localhost/ui/entities/component:simple-ref",
			want: "component:simple-ref",
		},
		{
			name: "Trailing slash only",
			url:  "http://localhost/ui/entities/component:plain-ref/",
			want: "component:plain-ref",
		},
		{
			name: "With query parameters",
			url:  "http://localhost/ui/entities/component:param-ref/edit?foo=bar&baz=qux",
			want: "component:param-ref",
		},
		{
			name:    "Missing entity ref",
			url:     "http://localhost/ui/entities/",
			want:    "",
			wantErr: true, // Assuming your function returns error or empty on failure
		},
		{
			name:    "No entities segment",
			url:     "http://localhost/ui/dashboard",
			want:    "",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := entityRefFromReferer(tt.url)

			// Check error expectations
			if (err != nil) != tt.wantErr {
				t.Errorf("ExtractEntityRef() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			// Check value expectations
			if err == nil && got.String() != tt.want {
				t.Errorf("ExtractEntityRef() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCORS(t *testing.T) {
	st := store.NewDiskStore("../../testdata/test1")
	s := newTestServer(t, st)
	h := s.Handler()

	// Check OPTIONS request
	req := httptest.NewRequest(http.MethodOptions, "/health", nil)
	rr := httptest.NewRecorder()

	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusNoContent)
	}
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "*")
	}
	if got := rr.Header().Get("Access-Control-Allow-Methods"); !strings.Contains(got, "GET") {
		t.Errorf("Access-Control-Allow-Methods = %q, want it to contain GET", got)
	}

	// Check requested headers are echoed
	req = httptest.NewRequest(http.MethodOptions, "/health", nil)
	req.Header.Set("Access-Control-Request-Headers", "X-Custom-Header, HX-Request")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if got := rr.Header().Get("Access-Control-Allow-Headers"); got != "X-Custom-Header, HX-Request" {
		t.Errorf("Access-Control-Allow-Headers = %q, want %q", got, "X-Custom-Header, HX-Request")
	}

	// Check GET request
	req = httptest.NewRequest(http.MethodGet, "/health", nil)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "*")
	}
}

// setObservedDep attaches an "swcat-endpoints/<tool>" status observation to c,
// naming target as the counterpart of an inbound event endpoint, i.e. as a
// machine-detected dependency of c.
func setObservedDep(t *testing.T, c *catalog.Component, tool, target string) {
	t.Helper()
	val, err := json.Marshal(catalog.ObservedEndpoints{
		Endpoints: []catalog.ObservedEndpoint{{
			Address:      "some/topic",
			Direction:    catalog.EndpointInbound,
			Kind:         catalog.EndpointKindEvent,
			Counterparts: []catalog.ObservedCounterpart{{Entity: catalog.MustParseRef(target)}},
		}},
	})
	if err != nil {
		t.Fatalf("marshal observed endpoints: %v", err)
	}
	if !catalog.MergeObservations(c, map[string]catalog.Observation{
		catalog.ObservedEndpointsKeyPrefix + "/" + tool: {Value: val, Producer: tool},
	}) {
		t.Fatal("MergeObservations returned false")
	}
}

// TestLintQuery_ResolvesGraphChecks pins the wiring of the "lint:" query
// property. Its provider is registered per storeData (see newFinder), so it
// lints through getFindings, i.e. with data.repo as the resolver.
//
// The dependency-candidate check is what tells the two paths apart: it is
// skipped entirely when the resolver is nil (see LintWithResolver), so a query
// for it matches nothing unless the provider is bound to a repository. A CEL
// rule would not distinguish them — it fires either way.
func TestLintQuery_ResolvesGraphChecks(t *testing.T) {
	st := store.NewDiskStore("../../testdata/linting")

	linter, err := lint.NewLinter(&lint.Config{CheckDependencyCandidates: true})
	if err != nil {
		t.Fatalf("failed to create linter: %v", err)
	}

	s, err := NewServer(ServerOptions{
		Addr:    "127.0.0.1:0",
		BaseDir: "../..",
		DotPath: "dot",
	}, st)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	data, err := s.loadStoreData("")
	if err != nil {
		t.Fatalf("loadStoreData: %v", err)
	}
	data.lint = lintState{linter: linter}
	data.findingsCache.Purge()

	// Give a component an observed dependency that its spec does not declare,
	// which is exactly what the dependency-candidate check reports.
	c := data.repo.Component(catalog.MustParseRef("component:docless-component"))
	if c == nil {
		t.Fatal("component docless-component not found in testdata/linting")
	}
	setObservedDep(t, c, "test-tool", "component:default/undeclared-target")

	// Precondition: this finding exists only on the resolver-aware path.
	if findings := linter.Lint(c); len(findings) != 0 {
		t.Fatalf("Linter.Lint without resolver produced %v, want no findings", findings)
	}
	findings := linter.LintWithResolver(c, data.repo)
	if len(findings) != 1 || findings[0].RuleName != lint.DependencyCandidateRuleName {
		t.Fatalf("LintWithResolver produced %v, want one %s finding",
			findings, lint.DependencyCandidateRuleName)
	}

	// The query must see it too, which it can only do through a bound repo.
	got, err := data.finder.FindEntities(data.repo, "lint:"+lint.DependencyCandidateRuleName)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("query lint:%s matched %d entities, want 1 (%s)",
			lint.DependencyCandidateRuleName, len(got), c.GetRef())
	}
	if got[0].GetRef().String() != c.GetRef().String() {
		t.Errorf("query matched %s, want %s", got[0].GetRef(), c.GetRef())
	}

	// Findings were resolved through the per-ref cache, not recomputed ad hoc.
	if data.findingsCache.Len() == 0 {
		t.Error("findings cache empty: the lint provider bypassed getFindings")
	}
}

func TestSearchShowsQueryErrors(t *testing.T) {
	s := newTestServer(t, store.NewDiskStore("../../testdata/test1"))
	h := s.Handler()
	paths := []string{
		"/ui/components", "/ui/systems", "/ui/apis", "/ui/resources",
		"/ui/domains", "/ui/groups", "/ui/entities", "/ui/graph",
	}
	tests := []struct {
		query string
		want  string // empty: the query is valid
	}{
		{"systems[components[name:'flights-search']", "close relationship predicate"},
		{"name~'[a-'", "invalid regular expression"},
		{"kind:component", ""},
	}
	for _, path := range paths {
		for _, tt := range tests {
			for _, htmx := range []bool{false, true} {
				t.Run(path+"?q="+tt.query+"/htmx="+strconv.FormatBool(htmx), func(t *testing.T) {
					req := httptest.NewRequest(http.MethodGet, path+"?"+url.Values{"q": {tt.query}}.Encode(), nil)
					if htmx {
						req.Header.Set("HX-Request", "true")
					}
					rr := httptest.NewRecorder()
					h.ServeHTTP(rr, req)
					if rr.Code != http.StatusOK {
						t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
					}
					body := rr.Body.String()
					if tt.want == "" {
						if strings.Contains(body, "Invalid query") || !strings.Contains(body, "<table") {
							t.Fatalf("valid query did not render a results table:\n%s", body)
						}
					} else if !strings.Contains(body, "Invalid query") || !strings.Contains(body, tt.want) {
						t.Fatalf("body does not report %q:\n%s", tt.want, body)
					} else if strings.Contains(body, "<table") {
						// The error replaces the results instead of appearing inside them.
						t.Fatalf("error rendered alongside a results table:\n%s", body)
					}
				})
			}
		}
	}
}

func TestServeEntitiesJSON_InvalidQuery(t *testing.T) {
	s := newTestServer(t, store.NewDiskStore("../../testdata/test1"))
	for _, q := range []string{"consumesApis[name=x", "name~'[a-'"} {
		req := httptest.NewRequest(http.MethodGet, "/catalog/entities?"+url.Values{"q": {q}}.Encode(), nil)
		rr := httptest.NewRecorder()
		s.Handler().ServeHTTP(rr, req)
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "Invalid query") {
			t.Fatalf("q=%s: status %d, body %q; want 400 with an error", q, rr.Code, rr.Body.String())
		}
	}
}

// failingCommentsStore fails every read, like an unreachable comments backend.
type failingCommentsStore struct{ comments.EmptyStore }

func (failingCommentsStore) GetOpenComments(string) ([]comments.Comment, error) {
	return nil, errors.New("comments backend unavailable")
}

// A storage failure while answering a query is logged and treated as "no
// comments": it is not a problem with the query, so it must not be reported as one.
func TestCommentStoreFailureIsNotAQueryError(t *testing.T) {
	s, err := NewServer(ServerOptions{Addr: "127.0.0.1:0", BaseDir: "../.."},
		store.NewDiskStore("../../testdata/test1"), WithCommentsStore(failingCommentsStore{}))
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	for _, path := range []string{"/ui/entities", "/catalog/entities"} {
		req := httptest.NewRequest(http.MethodGet, path+"?"+url.Values{"q": {"comment:foo"}}.Encode(), nil)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), "Invalid query") {
			t.Fatalf("%s: status %d, body %q; want 200 without a query error", path, rr.Code, rr.Body.String())
		}
	}
}

// relationshipsSidecar extracts the diagram's JSON sidecar from a page.
func relationshipsSidecar(t *testing.T, html string) svgSidecar {
	t.Helper()
	const open = `id="relationships-svg-sidecar"`
	i := strings.Index(html, open)
	if i < 0 {
		t.Fatal("page has no relationships-svg-sidecar")
	}
	start := i + strings.Index(html[i:], ">") + 1
	end := start + strings.Index(html[start:], "</script>")
	var meta svgSidecar
	if err := json.Unmarshal([]byte(html[start:end]), &meta); err != nil {
		t.Fatalf("cannot parse sidecar: %v", err)
	}
	return meta
}

// Tooltips list entities the diagram does not draw, and link them: the sidecar
// carries a route for each of them as for the drawn nodes.
func TestTooltipEntitiesHaveRoutes(t *testing.T) {
	s := newTestServer(t, store.NewDiskStore("../../testdata/mutual"))
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet,
		"/ui/systems/a?view=external&detail=systems", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	meta := relationshipsSidecar(t, rr.Body.String())

	want := map[string]string{
		"api:b-api":         "/ui/apis/b-api",
		"component:b-store": "/ui/components/b-store",
		"resource:b-db":     "/ui/resources/b-db",
	}
	listed := map[string]bool{}
	for _, e := range meta.Edges {
		for _, sec := range e.Sections {
			for _, item := range sec.Items {
				listed[item.Ref] = true
				if _, drawn := meta.Nodes[item.Ref]; drawn {
					t.Errorf("%s is drawn, yet listed in a tooltip", item.Ref)
				}
			}
		}
	}
	for ref, u := range want {
		if !listed[ref] {
			t.Errorf("%s is not listed in any tooltip", ref)
		}
		if got := meta.Routes.Entities[ref]; got != u {
			t.Errorf("route for %s = %q, want %q", ref, got, u)
		}
	}
}

// Viewing a git ref, the links in tooltips stay within that ref.
func TestTooltipRoutesKeepTheGitRef(t *testing.T) {
	meta := &dot.SVGGraphMetadata{
		Nodes: map[string]*dot.NodeInfo{"system:a": {}},
		Edges: map[string]*dot.EdgeInfo{"svg-edge-0": {
			Tooltip: dot.Tooltip{Sections: []dot.TooltipSection{{Title: "APIs", Items: []dot.TooltipItem{{Ref: "api:b-api", Label: "b-api"}}}}},
		}},
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r = r.WithContext(context.WithValue(r.Context(), ctxRef, "feature/x"))

	js, err := (&Server{}).svgSidecarJSON(r, meta, nil)
	if err != nil {
		t.Fatalf("svgSidecarJSON: %v", err)
	}
	var got svgSidecar
	if err := json.Unmarshal([]byte(js), &got); err != nil {
		t.Fatalf("cannot parse: %v", err)
	}
	if u := got.Routes.Entities["api:b-api"]; u != "/ui/ref/feature/x/-/apis/b-api" {
		t.Errorf("route = %q, want it within the ref", u)
	}
}

// The same goes for the links of a neighbors view, which name the view as well.
func TestNeighborRoutesKeepTheGitRef(t *testing.T) {
	src := &multiRefSource{
		defaultRef: "main",
		stores: map[string]*store.DiskStore{
			"main": store.NewDiskStore("../../testdata/test1"),
			"v1.0": store.NewDiskStore("../../testdata/neighbors"),
		},
	}
	h := newTestServerWithOpts(t, ServerOptions{}, src).Handler()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/ref/v1.0/-/components/focal?view=neighbors", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	meta := relationshipsSidecar(t, rr.Body.String())
	if got, want := meta.Routes.Entities["component:consumer"], "/ui/ref/v1.0/-/components/consumer?view=neighbors"; got != want {
		t.Errorf("route = %q, want %q", got, want)
	}
}

func TestExpandOptions(t *testing.T) {
	refs := func(names ...string) []*catalog.Ref {
		var out []*catalog.Ref
		for _, n := range names {
			out = append(out, &catalog.Ref{Kind: catalog.KindAPI, Name: n})
		}
		return out
	}
	type opt struct {
		name, href string
		active     bool
	}
	tests := []struct {
		name                         string
		provided, consumed, expanded []*catalog.Ref
		want                         []opt
	}{
		{
			name:     "both directions, nothing expanded",
			provided: refs("p"), consumed: refs("c2", "c1"),
			want: []opt{
				{"None", "/ui/components/x", true},
				{"Provided", "/ui/components/x?e=api%3Ap", false},
				{"Consumed", "/ui/components/x?e=api%3Ac1&e=api%3Ac2", false},
				{"All", "/ui/components/x?e=api%3Ac1&e=api%3Ac2&e=api%3Ap", false},
			},
		},
		{
			// Order does not matter, and refs that are not the component's
			// APIs are ignored.
			name:     "exactly the consumed ones",
			provided: refs("p"), consumed: refs("c1", "c2"), expanded: refs("c2", "other", "c1"),
			want: []opt{
				{"None", "/ui/components/x", false},
				{"Provided", "/ui/components/x?e=api%3Ap", false},
				{"Consumed", "/ui/components/x?e=api%3Ac1&e=api%3Ac2", true},
				{"All", "/ui/components/x?e=api%3Ac1&e=api%3Ac2&e=api%3Ap", false},
			},
		},
		{
			name:     "a set no option stands for",
			provided: refs("p"), consumed: refs("c1", "c2"), expanded: refs("c1"),
			want: []opt{
				{"None", "/ui/components/x", false},
				{"Provided", "/ui/components/x?e=api%3Ap", false},
				{"Consumed", "/ui/components/x?e=api%3Ac1&e=api%3Ac2", false},
				{"All", "/ui/components/x?e=api%3Ac1&e=api%3Ac2&e=api%3Ap", false},
			},
		},
		{
			// "Provided" would do what "None" does; "All" stays, and is the
			// same as "Consumed".
			name:     "one direction only",
			consumed: refs("c1"), expanded: refs("c1"),
			want: []opt{
				{"None", "/ui/components/x", false},
				{"Consumed", "/ui/components/x?e=api%3Ac1", true},
				{"All", "/ui/components/x?e=api%3Ac1", true},
			},
		},
		{
			// A component that consumes the API it provides: all of its APIs
			// are consumed ones, so "Consumed" and "All" are both true.
			name:     "provided APIs are consumed too",
			provided: refs("p"), consumed: refs("c1", "p"), expanded: refs("c1", "p"),
			want: []opt{
				{"None", "/ui/components/x", false},
				{"Provided", "/ui/components/x?e=api%3Ap", false},
				{"Consumed", "/ui/components/x?e=api%3Ac1&e=api%3Ap", true},
				{"All", "/ui/components/x?e=api%3Ac1&e=api%3Ap", true},
			},
		},
		{
			name: "no APIs",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []opt
			r := httptest.NewRequest(http.MethodGet, "/ui/components/x", nil)
			for _, o := range expandOptions(r, tc.provided, tc.consumed, tc.expanded) {
				got = append(got, opt{o.Name, o.Href, o.Active})
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got  %v\nwant %v", got, tc.want)
			}
		})
	}
}

// The params of the neighbors view survive a change of the expanded APIs, which
// belong to the details view, and the other way round.
func TestExpandOptions_KeepsOtherParams(t *testing.T) {
	refs := []*catalog.Ref{{Kind: catalog.KindAPI, Name: "p"}}
	r := httptest.NewRequest(http.MethodGet,
		"/ui/ref/v1/-/components/x?view=details&e=api:old&expand=api:a&collapse=api:b&cc=api:c&cc=api:d", nil)
	const others = "cc=api%3Ac&cc=api%3Ad&collapse=api%3Ab"
	want := map[string]string{
		"None":     "/ui/ref/v1/-/components/x?" + others + "&expand=api%3Aa&view=details",
		"Provided": "/ui/ref/v1/-/components/x?" + others + "&e=api%3Ap&expand=api%3Aa&view=details",
		"All":      "/ui/ref/v1/-/components/x?" + others + "&e=api%3Ap&expand=api%3Aa&view=details",
	}
	got := map[string]string{}
	for _, o := range expandOptions(r, refs, nil, nil) {
		got[o.Name] = o.Href
	}
	if !maps.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

// An htmx request for the diagram gets the diagram only, with the event that
// makes the frontend wire it up; the full page has the control as well.
func TestComponentDiagramSwap(t *testing.T) {
	s := newTestServer(t, store.NewDiskStore("../../testdata/mutual"))

	req := httptest.NewRequest(http.MethodGet, "/ui/components/a-service?e=api:b-api", nil)
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Target", "svg-wrapper")
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if got := rr.Header().Get("HX-Trigger-After-Swap"); got != "svgUpdated" {
		t.Errorf("HX-Trigger-After-Swap = %q, want svgUpdated", got)
	}
	if strings.Contains(body, "<html") {
		t.Error("got the full page, want the diagram only")
	}
	if !strings.Contains(body, `id="svg-wrapper"`) || !strings.Contains(body, "Expand APIs") {
		t.Error("diagram or Expand control missing")
	}
	// b-api is the only API a-service consumes, so "Consumed" is active.
	active := regexp.MustCompile(`href="([^"]*)"\s+aria-pressed="true"`).FindAllStringSubmatch(body, -1)
	if len(active) != 1 || active[0][1] != "/ui/components/a-service?e=api%3Ab-api" {
		t.Errorf("active options = %v, want only Consumed", active)
	}

	rr = httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/components/a-service", nil))
	if body := rr.Body.String(); !strings.Contains(body, "<html") || !strings.Contains(body, "Expand APIs") {
		t.Error("full page lacks the Expand control")
	}
}
