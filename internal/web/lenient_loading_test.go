package web

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/store"
)

func writeCatalogFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for p, content := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
	return root
}

func newTestServerWithOpts(t *testing.T, opts ServerOptions, src store.Source) *Server {
	t.Helper()
	if opts.Addr == "" {
		opts.Addr = "127.0.0.1:0"
	}
	if opts.BaseDir == "" {
		opts.BaseDir = "../.."
	}
	if opts.DotPath == "" {
		opts.DotPath = "dot"
	}
	s, err := NewServer(opts, src)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	s.dotRunner = &fakeRunner{}
	return s
}

const minimalCatalogYAML = `apiVersion: swcat/v1
kind: Group
metadata:
  name: team
spec:
  type: team
  profile:
    displayName: Team
---
apiVersion: swcat/v1
kind: Domain
metadata:
  name: payments
spec:
  type: business
  owner: team
---
apiVersion: swcat/v1
kind: System
metadata:
  name: checkout
spec:
  type: service
  owner: team
  domain: payments
---
apiVersion: swcat/v1
kind: Component
metadata:
  name: good-svc
  annotations:
    example.com/url: https://good.example.com/svc
    example.com/custom: '{"msg":"hi"}'
spec:
  type: service
  lifecycle: production
  owner: team
  system: checkout
---
apiVersion: swcat/v1
kind: Component
metadata:
  name: bad-svc
  annotations:
    example.com/url: not-a-url
    example.com/custom: '{"msg":"hi"}'
spec:
  type: service
  lifecycle: production
  owner: team
  system: checkout
`

func TestLenientLoading_BrokenCustomContent(t *testing.T) {
	root := writeCatalogFixture(t, map[string]string{
		"catalog/catalog.yml": minimalCatalogYAML,
		"swcat.yml": `
ui:
  annotationBasedContent:
    example.com/custom:
      heading: Custom Info
      templateFile: missing.html
`,
	})

	// Strict mode fails catalog load.
	strictSrv := newTestServerWithOpts(t, ServerOptions{Strict: true}, store.NewDiskStore(root))
	if _, err := strictSrv.ValidateCatalog(""); err == nil {
		t.Fatal("expected ValidateCatalog to fail under Strict=true")
	} else if !strings.Contains(err.Error(), "missing.html") {
		t.Fatalf("Strict error = %v, want mention of missing.html", err)
	}

	// Lenient mode loads ref, shows warning in footer, and renders inline error card on entity page.
	lenientSrv := newTestServerWithOpts(t, ServerOptions{Strict: false}, store.NewDiskStore(root))
	h := lenientSrv.Handler()

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/components/good-svc", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if !strings.Contains(body, `id="ref-warnings-btn"`) {
		t.Errorf("expected footer warning button in body")
	}
	if !strings.Contains(body, `id="ref-warnings-popover"`) || !strings.Contains(body, "missing.html") {
		t.Errorf("expected footer warning popover mentioning missing.html")
	}
	if !strings.Contains(body, `class="custom-content-error"`) {
		t.Errorf("expected inline custom-content-error card on entity page")
	}
}

func TestLenientLoading_BrokenLinksAndStarlark(t *testing.T) {
	root := writeCatalogFixture(t, map[string]string{
		"catalog/catalog.yml": minimalCatalogYAML,
		"swcat.yml": `
catalog:
  annotationBasedLinks:
    example.com/url:
      url: "{{ .Annotation.Value }}"
      title: Direct URL
    example.com/broken-tmpl:
      url: "https://example.com/{{ .Unclosed"
      title: Broken Template
  starlarkLinks:
    - filter: kind=component
      file: missing.star
    - filter: kind=component
      file: syntax.star
    - filter: kind==invalid
      file: ok.star
    - filter: kind=component
      file: runtime.star
    - filter: kind=component
      file: ok.star
`,
		"syntax.star": `def links(:`,
		"runtime.star": `
def links(entity):
    if entity["metadata"]["name"] == "bad-svc":
        return [1 // 0]
    return [link(url="https://runtime.example.com/" + entity["metadata"]["name"], title="Runtime Link")]
`,
		"ok.star": `
def links(entity):
    return [link(url="https://ok.example.com/" + entity["metadata"]["name"], title="OK Link")]
`,
	})

	// Strict mode fails catalog load.
	strictSrv := newTestServerWithOpts(t, ServerOptions{Strict: true}, store.NewDiskStore(root))
	if _, err := strictSrv.ValidateCatalog(""); err == nil {
		t.Fatal("expected ValidateCatalog to fail under Strict=true")
	}

	// Lenient mode loads ref, generates unaffected links, reports each failure once, and shows footer popover.
	lenientSrv := newTestServerWithOpts(t, ServerOptions{Strict: false}, store.NewDiskStore(root))
	sd, err := lenientSrv.loadStoreData("")
	if err != nil {
		t.Fatalf("loadStoreData under Strict=false: %v", err)
	}

	// Expect 6 warnings:
	// 1. example.com/broken-tmpl template parse error
	// 2. missing.star read error (reported once)
	// 3. syntax.star compile error (reported once)
	// 4. invalid filter expression (reported once)
	// 5. bad-svc invalid URL from example.com/url
	// 6. bad-svc runtime error from runtime.star
	warnings := sd.warnings()
	if len(warnings) != 6 {
		t.Fatalf("len(warnings) = %d, want 6:\n%s", len(warnings), strings.Join(warnings, "\n"))
	}
	// Verify missing.star is reported exactly once.
	missingCount := 0
	for _, w := range warnings {
		if strings.Contains(w, "missing.star") {
			missingCount++
		}
	}
	if missingCount != 1 {
		t.Errorf("missing.star warned %d times, want 1", missingCount)
	}

	// Unaffected links still generated on good-svc (Direct URL + OK Link + Runtime Link).
	good := sd.repo.Component(catalog.MustParseRef("component:default/good-svc"))
	if good == nil {
		t.Fatal("good-svc not found")
	}
	if len(good.Metadata.Links) != 3 {
		t.Errorf("good-svc links = %d, want 3: %#v", len(good.Metadata.Links), good.Metadata.Links)
	}

	// Footer contains warning popover.
	rr := httptest.NewRecorder()
	lenientSrv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/components", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /ui/components: status = %d", rr.Code)
	}
	body := rr.Body.String()
	if !strings.Contains(body, `id="ref-warnings-btn"`) || !strings.Contains(body, "Catalog warnings (6)") {
		t.Errorf("expected footer warning popover with 6 warnings")
	}
}

func TestLenientLoading_CleanRefShowsNoFooterWarnings(t *testing.T) {
	srv := newTestServerWithOpts(t, ServerOptions{Strict: false}, store.NewDiskStore("../../testdata/test1"))
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/ui/components", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	if strings.Contains(rr.Body.String(), "ref-warnings-btn") {
		t.Errorf("clean ref should not render footer warning button")
	}
}

func TestUIEdits_StrictVsLenientAndWarningClearedOnFix(t *testing.T) {
	root := writeCatalogFixture(t, map[string]string{
		"catalog/catalog.yml": `apiVersion: swcat/v1
kind: Group
metadata:
  name: team
spec:
  type: team
  profile:
    displayName: Team
---
apiVersion: swcat/v1
kind: Domain
metadata:
  name: payments
spec:
  type: business
  owner: team
---
apiVersion: swcat/v1
kind: System
metadata:
  name: checkout
spec:
  type: service
  owner: team
  domain: payments
---
apiVersion: swcat/v1
kind: Component
metadata:
  name: svc
  annotations:
    example.com/url: https://ok.example.com
spec:
  type: service
  lifecycle: production
  owner: team
  system: checkout
`,
		"swcat.yml": `
catalog:
  annotationBasedLinks:
    example.com/url:
      url: "{{ .Annotation.Value }}"
      title: Service URL
`,
	})

	brokenYAML := `apiVersion: swcat/v1
kind: Component
metadata:
  name: svc
  annotations:
    example.com/url: not-a-url
spec:
  type: service
  lifecycle: production
  owner: team
  system: checkout
`
	fixedYAML := `apiVersion: swcat/v1
kind: Component
metadata:
  name: svc
  annotations:
    example.com/url: https://fixed.example.com
spec:
  type: service
  lifecycle: production
  owner: team
  system: checkout
`

	postEdit := func(h http.Handler, yamlBody string) *httptest.ResponseRecorder {
		form := url.Values{"yaml": {yamlBody}}
		req := httptest.NewRequest(http.MethodPost, "/ui/entities/component:default/svc/edit", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}

	// 1. Strict=true rejects an edit that introduces a link warning.
	strictSrv := newTestServerWithOpts(t, ServerOptions{Strict: true}, store.NewDiskStore(root))
	rr := postEdit(strictSrv.Handler(), brokenYAML)
	if rr.Header().Get("HX-Redirect") != "" {
		t.Fatalf("Strict=true should reject broken edit, got HX-Redirect=%q", rr.Header().Get("HX-Redirect"))
	}
	if !strings.Contains(rr.Body.String(), "Link generation failed") {
		t.Fatalf("expected error snippet for link generation failure, got: %s", rr.Body.String())
	}

	// 2. Strict=false accepts the edit and surfaces the warning in the footer.
	lenientSrv := newTestServerWithOpts(t, ServerOptions{Strict: false}, store.NewDiskStore(root))
	rr = postEdit(lenientSrv.Handler(), brokenYAML)
	if rr.Code != http.StatusOK || rr.Header().Get("HX-Redirect") == "" {
		t.Fatalf("Strict=false should accept edit; code=%d redirect=%q body=%s",
			rr.Code, rr.Header().Get("HX-Redirect"), rr.Body.String())
	}
	page := httptest.NewRecorder()
	lenientSrv.Handler().ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/ui/components/svc", nil))
	if !strings.Contains(page.Body.String(), `id="ref-warnings-btn"`) {
		t.Fatalf("expected footer warning popover after broken edit under Strict=false")
	}

	// 3. Fixing the broken entity clears its link warning immediately.
	rr = postEdit(lenientSrv.Handler(), fixedYAML)
	if rr.Code != http.StatusOK || rr.Header().Get("HX-Redirect") == "" {
		t.Fatalf("fixing edit failed; code=%d redirect=%q body=%s",
			rr.Code, rr.Header().Get("HX-Redirect"), rr.Body.String())
	}
	page = httptest.NewRecorder()
	lenientSrv.Handler().ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/ui/components/svc", nil))
	if strings.Contains(page.Body.String(), `id="ref-warnings-btn"`) {
		t.Fatalf("expected footer warning popover to disappear after fixing entity")
	}
}

// failingWriteSource wraps a DiskStore and makes WriteFile fail on demand.
type failingWriteSource struct {
	*store.DiskStore
	failWrites bool
}

func (f *failingWriteSource) Store(ref string) (store.Store, error) {
	st, err := f.DiskStore.Store(ref)
	if err != nil {
		return nil, err
	}
	return &failingWriteStore{Store: st, failWrites: f.failWrites}, nil
}

type failingWriteStore struct {
	store.Store
	failWrites bool
}

func (f *failingWriteStore) WriteFile(p string, contents []byte) error {
	if f.failWrites {
		return errors.New("simulated disk write failure")
	}
	return f.Store.WriteFile(p, contents)
}

func TestUIEdits_PersistenceFailureLeavesCacheUnchanged(t *testing.T) {
	root := writeCatalogFixture(t, map[string]string{
		"catalog/catalog.yml": `apiVersion: swcat/v1
kind: Group
metadata:
  name: team
spec:
  type: team
  profile:
    displayName: Team
---
apiVersion: swcat/v1
kind: Domain
metadata:
  name: payments
spec:
  type: business
  owner: team
---
apiVersion: swcat/v1
kind: System
metadata:
  name: checkout
spec:
  type: service
  owner: team
  domain: payments
---
apiVersion: swcat/v1
kind: Component
metadata:
  name: svc
  description: original description
spec:
  type: service
  lifecycle: production
  owner: team
  system: checkout
`,
	})

	src := &failingWriteSource{DiskStore: store.NewDiskStore(root), failWrites: true}
	srv := newTestServerWithOpts(t, ServerOptions{Strict: true}, src)
	h := srv.Handler()

	// 1. Failed updateEntity must leave cached description unchanged.
	updatedYAML := `apiVersion: swcat/v1
kind: Component
metadata:
  name: svc
  description: updated description
spec:
  type: service
  lifecycle: production
  owner: team
  system: checkout
`
	form := url.Values{"yaml": {updatedYAML}}
	req := httptest.NewRequest(http.MethodPost, "/ui/entities/component:default/svc/edit", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("updateEntity on write failure: status = %d, want 500", rr.Code)
	}
	sd, err := srv.loadStoreData("")
	if err != nil {
		t.Fatal(err)
	}
	if got := sd.repo.Component(catalog.MustParseRef("component:default/svc")).Metadata.Description; got != "original description" {
		t.Fatalf("cached description mutated on write failure: got %q, want %q", got, "original description")
	}

	// 2. Failed createEntity must not add entity to cache.
	clonedYAML := `apiVersion: swcat/v1
kind: Component
metadata:
  name: svc-clone
spec:
  type: service
  lifecycle: production
  owner: team
  system: checkout
`
	createForm := url.Values{
		"cloned_from": {"component:default/svc"},
		"yaml":        {clonedYAML},
	}
	req = httptest.NewRequest(http.MethodPost, "/ui/entities", strings.NewReader(createForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("createEntity on write failure: status = %d, want 500", rr.Code)
	}
	sd, _ = srv.loadStoreData("")
	if sd.repo.Component(catalog.MustParseRef("component:default/svc-clone")) != nil {
		t.Fatalf("cached repo contains unpersisted created entity svc-clone")
	}

	// 3. Failed deleteEntity must not remove entity from cache.
	req = httptest.NewRequest(http.MethodPost, "/ui/entities/component:default/svc/delete", nil)
	req.Header.Set("HX-Request", "true")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("deleteEntity on write failure: status = %d, want 500", rr.Code)
	}
	sd, _ = srv.loadStoreData("")
	if sd.repo.Component(catalog.MustParseRef("component:default/svc")) == nil {
		t.Fatalf("cached repo removed entity svc despite write failure")
	}
}
