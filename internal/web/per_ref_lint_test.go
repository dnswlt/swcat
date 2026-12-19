package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/dnswlt/swcat/internal/bitbucket"
	"github.com/dnswlt/swcat/internal/store"
)

// multiRefSource maps named refs (branches/tags) to independent DiskStores.
type multiRefSource struct {
	defaultRef string
	stores     map[string]*store.DiskStore
}

func (m *multiRefSource) Refresh() error     { return nil }
func (m *multiRefSource) DefaultRef() string { return m.defaultRef }
func (m *multiRefSource) Store(ref string) (store.Store, error) {
	if ref == "" {
		ref = m.defaultRef
	}
	st, ok := m.stores[ref]
	if !ok {
		return nil, store.ErrNoSuchRef
	}
	return st, nil
}

// stubBBSearcher is a minimal bitbucket.Searcher for link check tests.
type stubBBSearcher struct {
	baseURL string
	paths   map[string]bool // "PROJ/repo/path" -> exists
}

func (s *stubBBSearcher) BaseURL() string { return s.baseURL }
func (s *stubBBSearcher) ListRepositories(_ context.Context, _ string) ([]bitbucket.Repository, error) {
	return nil, nil
}
func (s *stubBBSearcher) FileExists(_ context.Context, _, _, _, _ string) (bool, error) {
	return false, nil
}
func (s *stubBBSearcher) ListFiles(_ context.Context, _, _, _ string) ([]string, error) {
	return nil, nil
}
func (s *stubBBSearcher) PathExists(_ context.Context, proj, repo, path, _ string) (bool, error) {
	return s.paths[proj+"/"+repo+"/"+path], nil
}

const twoTeamCatalogYAML = `apiVersion: swcat/v1
kind: Group
metadata:
  name: team-a
spec:
  type: team
  profile:
    displayName: Team A
---
apiVersion: swcat/v1
kind: Group
metadata:
  name: team-b
spec:
  type: team
  profile:
    displayName: Team B
---
apiVersion: swcat/v1
kind: Domain
metadata:
  name: payments
spec:
  type: business
  owner: team-a
---
apiVersion: swcat/v1
kind: System
metadata:
  name: checkout
spec:
  type: service
  owner: team-a
  domain: payments
---
apiVersion: swcat/v1
kind: Component
metadata:
  name: svc-a
  annotations:
    example.com/old: "yes"
  links:
    - type: code
      url: https://bb.example.com/projects/PROJ/repos/svc-a
spec:
  type: service
  lifecycle: production
  owner: team-a
  system: checkout
---
apiVersion: swcat/v1
kind: Component
metadata:
  name: svc-b
  annotations:
    example.com/new: "yes"
spec:
  type: service
  lifecycle: production
  owner: team-b
  system: checkout
`

func TestPerRefLint_DifferentRulesAndReportedGroupsPerRef(t *testing.T) {
	// Default branch "main" requires example.com/new (so svc-a fails, svc-b passes)
	// and reports team-a individually.
	mainDir := writeCatalogFixture(t, map[string]string{
		"catalog/catalog.yml": twoTeamCatalogYAML,
		"lint.yml": `
reportedGroups:
  - team-a
celRules:
  - name: require-new
    severity: error
    condition: 'kind == "Component"'
    check: '"example.com/new" in metadata.annotations'
    message: "Missing new annotation"
`,
	})
	// Tag "v1.0" requires example.com/old (so svc-b fails, svc-a passes)
	// and reports team-b individually.
	tagDir := writeCatalogFixture(t, map[string]string{
		"catalog/catalog.yml": twoTeamCatalogYAML,
		"lint.yml": `
reportedGroups:
  - team-b
celRules:
  - name: require-old
    severity: error
    condition: 'kind == "Component"'
    check: '"example.com/old" in metadata.annotations'
    message: "Missing old annotation"
`,
	})

	src := &multiRefSource{
		defaultRef: "main",
		stores: map[string]*store.DiskStore{
			"main": store.NewDiskStore(mainDir),
			"v1.0": store.NewDiskStore(tagDir),
		},
	}
	srv := newTestServerWithOpts(t, ServerOptions{Strict: false}, src)
	h := srv.Handler()

	get := func(path string) string {
		t.Helper()
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d; body: %s", path, rr.Code, rr.Body.String())
		}
		return rr.Body.String()
	}

	// On main: svc-a violates require-new; svc-b is clean.
	mainSvcA := get("/ui/components/svc-a")
	if !strings.Contains(mainSvcA, "[require-new]") || strings.Contains(mainSvcA, "[require-old]") {
		t.Errorf("main svc-a should show [require-new] only")
	}
	mainSvcB := get("/ui/components/svc-b")
	if strings.Contains(mainSvcB, "[require-new]") || strings.Contains(mainSvcB, "[require-old]") {
		t.Errorf("main svc-b should have no findings")
	}

	// On v1.0: svc-a is clean; svc-b violates require-old.
	tagSvcA := get("/ui/ref/v1.0/-/components/svc-a")
	if strings.Contains(tagSvcA, "[require-new]") || strings.Contains(tagSvcA, "[require-old]") {
		t.Errorf("v1.0 svc-a should have no findings")
	}
	tagSvcB := get("/ui/ref/v1.0/-/components/svc-b")
	if !strings.Contains(tagSvcB, "[require-old]") || strings.Contains(tagSvcB, "[require-new]") {
		t.Errorf("v1.0 svc-b should show [require-old] only")
	}

	// /lint on main shows team-a card with require-new; /lint on v1.0 shows team-b card with require-old.
	mainLint := get("/ui/lint")
	if !strings.Contains(mainLint, "Owner: team-a") || !strings.Contains(mainLint, "[require-new]") || strings.Contains(mainLint, "[require-old]") {
		t.Errorf("main /ui/lint did not use main's rules and reportedGroups")
	}
	tagLint := get("/ui/ref/v1.0/-/lint")
	if !strings.Contains(tagLint, "Owner: team-b") || !strings.Contains(tagLint, "[require-old]") || strings.Contains(tagLint, "[require-new]") {
		t.Errorf("v1.0 /lint did not use v1.0's rules and reportedGroups")
	}

	// POST /catalog/findings uses the default ref's linter (main -> require-new).
	code, out := postFindings(t, h, "{}")
	if code != http.StatusOK {
		t.Fatalf("POST /catalog/findings: status = %d", code)
	}
	findings := out["lint"].(map[string]any)["findings"].([]any)
	if len(findings) != 1 || findings[0].(map[string]any)["ruleName"] != "require-new" {
		t.Fatalf("POST /catalog/findings = %#v, want 1 finding for require-new", findings)
	}
}

func TestPerRefLint_NoLintFileAndLinkCheckWithoutLintYML(t *testing.T) {
	noLintDir := writeCatalogFixture(t, map[string]string{
		"catalog/catalog.yml": twoTeamCatalogYAML,
	})

	// 1. Without any scan enabled: no Bug icon, /ui/lint is 404, lint: queries succeed with 0 matches,
	//    and POST /catalog/findings returns STATE_NOT_CONFIGURED.
	srvNoScans := newTestServerWithOpts(t, ServerOptions{Strict: true}, store.NewDiskStore(noLintDir))
	h := srvNoScans.Handler()

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/components", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /ui/components: status = %d", rr.Code)
	}
	if strings.Contains(rr.Body.String(), `title="Lint findings"`) {
		t.Errorf("expected no Bug nav icon when lint.yml is absent and no scans are enabled")
	}

	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/lint", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("GET /ui/lint without lint.yml or scans: status = %d, want 404", rr.Code)
	}

	// lint: query must succeed with 0 matches rather than failing as unknown attribute.
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/catalog/entities?q=lint:error", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /catalog/entities?q=lint:error: status = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}

	code, out := postFindings(t, h, "{}")
	if code != http.StatusOK {
		t.Fatalf("POST /catalog/findings: status = %d", code)
	}
	lintSec := out["lint"].(map[string]any)
	if got := lintSec["status"].(map[string]any)["state"]; got != "STATE_NOT_CONFIGURED" {
		t.Errorf("lint status = %v, want STATE_NOT_CONFIGURED", got)
	}

	// 2. With a Bitbucket client configured (no lint.yml): Bug icon appears, /ui/lint works
	//    (and suppresses the green clean-catalog state), and SCAN_LINK_CHECK runs!
	bb := &stubBBSearcher{
		baseURL: "https://bb.example.com",
		paths:   map[string]bool{"PROJ/svc-a/": true},
	}
	srvWithBB, err := NewServer(ServerOptions{
		Addr:    "127.0.0.1:0",
		BaseDir: "../..",
		DotPath: "dot",
		Strict:  true,
	}, store.NewDiskStore(noLintDir), WithBitbucketClient(bb))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	srvWithBB.dotRunner = &fakeRunner{}
	hBB := srvWithBB.Handler()

	rr = httptest.NewRecorder()
	hBB.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/components", nil))
	if !strings.Contains(rr.Body.String(), `title="Lint findings"`) {
		t.Errorf("expected Bug nav icon when link check is enabled without lint.yml")
	}

	rr = httptest.NewRecorder()
	hBB.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/lint", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /ui/lint with link check: status = %d, want 200", rr.Code)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "Link Check") {
		t.Errorf("expected Link Check card on /ui/lint")
	}
	if strings.Contains(body, "Your catalog is clean.") {
		t.Errorf("clean empty state must be suppressed when lint.yml is absent")
	}

	code, out = postFindings(t, hBB, `{"scans": ["SCAN_LINK_CHECK"]}`)
	if code != http.StatusOK {
		t.Fatalf("POST /catalog/findings with link check: status = %d", code)
	}
	if got := out["lint"].(map[string]any)["status"].(map[string]any)["state"]; got != "STATE_NOT_CONFIGURED" {
		t.Errorf("lint state = %v, want STATE_NOT_CONFIGURED", got)
	}
	lcSec := out["linkCheck"].(map[string]any)
	if got := lcSec["status"].(map[string]any)["state"]; got != "STATE_OK" {
		t.Errorf("linkCheck state = %v, want STATE_OK", got)
	}
	links := lcSec["links"].([]any)
	if len(links) != 1 || links[0].(map[string]any)["status"] != "ok" {
		t.Errorf("linkCheck links = %#v, want 1 ok link", links)
	}
}

func TestPerRefLint_EmptyAndLegacyLintYML(t *testing.T) {
	emptyDir := writeCatalogFixture(t, map[string]string{
		"catalog/catalog.yml": twoTeamCatalogYAML,
		"lint.yml":            "# comment-only lint.yml\n",
	})
	srv := newTestServerWithOpts(t, ServerOptions{Strict: true}, store.NewDiskStore(emptyDir))
	if _, err := srv.ValidateCatalog(""); err != nil {
		t.Fatalf("comment-only lint.yml failed Strict=true: %v", err)
	}

	legacyDir := writeCatalogFixture(t, map[string]string{
		"catalog/catalog.yml": twoTeamCatalogYAML,
		"lint.yml": `
kube:
  enabled: true
prometheus:
  enabled: true
  workloadsQuery: up
  workloadNameLabel: app
celRules:
  - name: require-new
    severity: error
    condition: 'kind == "Component"'
    check: '"example.com/new" in metadata.annotations'
    message: "Missing new"
`,
	})
	legacySrv := newTestServerWithOpts(t, ServerOptions{Strict: true}, store.NewDiskStore(legacyDir))
	if _, err := legacySrv.ValidateCatalog(""); err != nil {
		t.Fatalf("legacy lint.yml with kube/prometheus failed: %v", err)
	}
	code, out := postFindings(t, legacySrv.Handler(), "{}")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	findings := out["lint"].(map[string]any)["findings"].([]any)
	if len(findings) != 1 || findings[0].(map[string]any)["ruleName"] != "require-new" {
		t.Fatalf("findings = %#v, want 1 require-new finding", findings)
	}
}

func TestPerRefLint_ErrorsStrictAndLenient(t *testing.T) {
	t.Run("malformed lint.yml", func(t *testing.T) {
		dir := writeCatalogFixture(t, map[string]string{
			"catalog/catalog.yml": twoTeamCatalogYAML,
			"lint.yml":            "celRules: [unclosed\n",
		})
		strictSrv := newTestServerWithOpts(t, ServerOptions{Strict: true}, store.NewDiskStore(dir))
		if _, err := strictSrv.ValidateCatalog(""); err == nil {
			t.Fatal("expected malformed lint.yml to fail under Strict=true")
		}

		lenientSrv := newTestServerWithOpts(t, ServerOptions{Strict: false}, store.NewDiskStore(dir))
		h := lenientSrv.Handler()

		// /ui/lint is reachable, shows warning in footer, and suppresses clean state.
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/lint", nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET /ui/lint: status = %d, want 200", rr.Code)
		}
		body := rr.Body.String()
		if !strings.Contains(body, `id="ref-warnings-btn"`) {
			t.Errorf("expected footer warning popover for malformed lint.yml")
		}
		if strings.Contains(body, "Your catalog is clean.") {
			t.Errorf("expected clean empty state to be suppressed for malformed lint.yml")
		}

		// POST /catalog/findings returns STATE_FAILED for lint, while leaving scans independent.
		code, out := postFindings(t, h, `{"scans": ["SCAN_PROMETHEUS_WORKLOADS"]}`)
		if code != http.StatusOK {
			t.Fatalf("POST /catalog/findings: status = %d", code)
		}
		lintStatus := out["lint"].(map[string]any)["status"].(map[string]any)
		if lintStatus["state"] != "STATE_FAILED" || lintStatus["error"] == "" {
			t.Errorf("lint status = %#v, want STATE_FAILED with reason", lintStatus)
		}
		promStatus := out["prometheusWorkloads"].(map[string]any)["status"].(map[string]any)
		if promStatus["state"] != "STATE_NOT_CONFIGURED" {
			t.Errorf("prometheusWorkloads status = %#v, want STATE_NOT_CONFIGURED", promStatus)
		}
	})

	t.Run("skipped CEL rule keeps valid findings and reports STATE_FAILED", func(t *testing.T) {
		dir := writeCatalogFixture(t, map[string]string{
			"catalog/catalog.yml": twoTeamCatalogYAML,
			"lint.yml": `
celRules:
  - name: valid-rule
    severity: error
    condition: 'kind == "Component"'
    check: '"example.com/new" in metadata.annotations'
    message: "Missing new annotation"
  - name: broken-rule
    severity: error
    check: 'metadata.doesNotExist == "x"'
    message: "Broken"
`,
		})
		strictSrv := newTestServerWithOpts(t, ServerOptions{Strict: true}, store.NewDiskStore(dir))
		if _, err := strictSrv.ValidateCatalog(""); err == nil {
			t.Fatal("expected CEL compile error to fail under Strict=true")
		}

		lenientSrv := newTestServerWithOpts(t, ServerOptions{Strict: false}, store.NewDiskStore(dir))
		h := lenientSrv.Handler()

		// /ui/lint shows findings from valid-rule and warning popover in footer.
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/lint", nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET /ui/lint: status = %d", rr.Code)
		}
		body := rr.Body.String()
		if !strings.Contains(body, "[valid-rule]") {
			t.Errorf("expected findings from valid-rule on /ui/lint")
		}
		if !strings.Contains(body, `id="ref-warnings-btn"`) {
			t.Errorf("expected footer warning popover")
		}

		// POST /catalog/findings returns STATE_FAILED AND preserves findings from valid-rule.
		code, out := postFindings(t, h, "{}")
		if code != http.StatusOK {
			t.Fatalf("POST /catalog/findings: status = %d", code)
		}
		lintSec := out["lint"].(map[string]any)
		lintStatus := lintSec["status"].(map[string]any)
		if lintStatus["state"] != "STATE_FAILED" || !strings.Contains(lintStatus["error"].(string), "broken-rule") {
			t.Errorf("lint status = %#v, want STATE_FAILED mentioning broken-rule", lintStatus)
		}
		findings := lintSec["findings"].([]any)
		if len(findings) != 1 || findings[0].(map[string]any)["ruleName"] != "valid-rule" {
			t.Errorf("findings = %#v, want 1 finding from valid-rule", findings)
		}
	})

	t.Run("skipped CEL rule with 0 findings suppresses clean state on /lint", func(t *testing.T) {
		dir := writeCatalogFixture(t, map[string]string{
			"catalog/catalog.yml": twoTeamCatalogYAML,
			"lint.yml": `
celRules:
  - name: always-ok
    severity: error
    check: 'true'
    message: "ok"
  - name: broken-rule
    severity: error
    check: 'metadata.doesNotExist == "x"'
    message: "Broken"
`,
		})
		lenientSrv := newTestServerWithOpts(t, ServerOptions{Strict: false}, store.NewDiskStore(dir))
		rr := httptest.NewRecorder()
		lenientSrv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/lint", nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("GET /ui/lint: status = %d", rr.Code)
		}
		if strings.Contains(rr.Body.String(), "Your catalog is clean.") {
			t.Errorf("expected clean empty state to be suppressed when a CEL rule was skipped")
		}
	})

	t.Run("invalid reportedGroups warns but does not fail lint evaluation", func(t *testing.T) {
		dir := writeCatalogFixture(t, map[string]string{
			"catalog/catalog.yml": twoTeamCatalogYAML,
			"lint.yml": `
reportedGroups:
  - "bad:group:ref:extra"
celRules:
  - name: always-ok
    severity: error
    check: 'true'
    message: "ok"
`,
		})
		strictSrv := newTestServerWithOpts(t, ServerOptions{Strict: true}, store.NewDiskStore(dir))
		if _, err := strictSrv.ValidateCatalog(""); err == nil {
			t.Fatal("expected invalid reportedGroups to fail under Strict=true")
		}

		lenientSrv := newTestServerWithOpts(t, ServerOptions{Strict: false}, store.NewDiskStore(dir))
		h := lenientSrv.Handler()

		code, out := postFindings(t, h, "{}")
		if code != http.StatusOK {
			t.Fatalf("POST /catalog/findings: status = %d", code)
		}
		if got := out["lint"].(map[string]any)["status"].(map[string]any)["state"]; got != "STATE_OK" {
			t.Errorf("lint status = %v, want STATE_OK (only reportedGroups was invalid)", got)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/lint", nil))
		if !strings.Contains(rr.Body.String(), `id="ref-warnings-btn"`) {
			t.Errorf("expected footer warning popover for invalid reportedGroups")
		}
	})
}

func TestPerRefLint_PreservedAcrossEntityEdit(t *testing.T) {
	dir := writeCatalogFixture(t, map[string]string{
		"catalog/catalog.yml": twoTeamCatalogYAML,
		"lint.yml": `
celRules:
  - name: require-new
    severity: error
    condition: 'kind == "Component"'
    check: '"example.com/new" in metadata.annotations'
    message: "Missing new annotation"
  - name: broken-rule
    severity: error
    check: 'metadata.doesNotExist == "x"'
    message: "Broken"
`,
	})
	srv := newTestServerWithOpts(t, ServerOptions{Strict: false}, store.NewDiskStore(dir))
	h := srv.Handler()

	// Edit svc-a to add example.com/new (fixing its require-new finding).
	updatedYAML := `apiVersion: swcat/v1
kind: Component
metadata:
  name: svc-a
  annotations:
    example.com/old: "yes"
    example.com/new: "yes"
spec:
  type: service
  lifecycle: production
  owner: team-a
  system: checkout
`
	form := url.Values{"yaml": {updatedYAML}}
	req := httptest.NewRequest(http.MethodPost, "/ui/entities/component:default/svc-a/edit", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || rr.Header().Get("HX-Redirect") == "" {
		t.Fatalf("edit failed: code=%d redirect=%q body=%s", rr.Code, rr.Header().Get("HX-Redirect"), rr.Body.String())
	}

	// After edit: svc-a no longer triggers require-new, AND the lint.yml warning is still preserved.
	page := httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/ui/components/svc-a", nil))
	if page.Code != http.StatusOK {
		t.Fatalf("GET svc-a after edit: status = %d", page.Code)
	}
	body := page.Body.String()
	if strings.Contains(body, "[require-new]") {
		t.Errorf("svc-a should no longer have [require-new] after edit")
	}
	if !strings.Contains(body, `id="ref-warnings-btn"`) || !strings.Contains(body, "broken-rule") {
		t.Errorf("expected lint.yml warning to be preserved after updateStoreData")
	}

	// Edit svc-b to remove example.com/new -> findings cache was reset, so svc-b now triggers require-new.
	brokenSvcB := `apiVersion: swcat/v1
kind: Component
metadata:
  name: svc-b
spec:
  type: service
  lifecycle: production
  owner: team-b
  system: checkout
`
	form = url.Values{"yaml": {brokenSvcB}}
	req = httptest.NewRequest(http.MethodPost, "/ui/entities/component:default/svc-b/edit", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || rr.Header().Get("HX-Redirect") == "" {
		t.Fatalf("edit svc-b failed: code=%d", rr.Code)
	}
	page = httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/ui/components/svc-b", nil))
	if !strings.Contains(page.Body.String(), "[require-new]") {
		t.Errorf("expected svc-b to show [require-new] from ref's linter after edit")
	}
}
