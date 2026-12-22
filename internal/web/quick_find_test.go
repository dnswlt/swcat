package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/store"
)

func TestQuickFindEntities(t *testing.T) {
	entities := []catalog.Entity{
		&catalog.Domain{
			Metadata: &catalog.Metadata{Name: "payments", Title: "Payments Domain"},
		},
		&catalog.System{
			Metadata: &catalog.Metadata{Name: "credit-card-payments", Title: "Credit Card Payments"},
		},
		&catalog.Component{
			Metadata: &catalog.Metadata{Name: "payments-gateway", Title: "Gateway"},
		},
		&catalog.API{
			Metadata: &catalog.Metadata{Name: "card-auth", Title: "Payment Authorization API"},
		},
		&catalog.Component{
			Metadata: &catalog.Metadata{Name: "billing", Namespace: "eu", Title: "EU Billing"},
		},
	}

	t.Run("empty query returns no results", func(t *testing.T) {
		got, total := quickFindEntities(entities, "   ", 100)
		if len(got) != 0 || total != 0 {
			t.Errorf("got (%d, %d), want (0, 0)", len(got), total)
		}
	})

	t.Run("ranks exact, prefix, substring, then title", func(t *testing.T) {
		got, total := quickFindEntities(entities, "payments", 100)
		if total != 3 {
			t.Fatalf("total = %d, want 3", total)
		}
		wantRefs := []string{
			"domain:payments",
			"component:payments-gateway",
			"system:credit-card-payments",
		}
		for i, want := range wantRefs {
			if got[i].GetRef().String() != want {
				t.Errorf("got[%d] = %s, want %s", i, got[i].GetRef(), want)
			}
		}
	})

	t.Run("ignores title and kind", func(t *testing.T) {
		got, total := quickFindEntities(entities, "authorization", 20)
		if total != 0 || len(got) != 0 {
			t.Errorf("got %v (total %d), want no matches for title-only query", got, total)
		}
		got, total = quickFindEntities(entities, "api", 20)
		if total != 0 || len(got) != 0 {
			t.Errorf("got %v (total %d), want no matches for kind-only query", got, total)
		}
		// Single letter "e" should not match entities via kind ("component", "api", etc.).
		got, total = quickFindEntities(entities, "e", 20)
		for _, e := range got {
			if !strings.Contains(strings.ToLower(e.GetQName()), "e") {
				t.Errorf("unexpected non-name match for 'e': %s", e.GetRef())
			}
		}
	})

	t.Run("matches multiple tokens in name", func(t *testing.T) {
		got, total := quickFindEntities(entities, "credit pay", 20)
		if total != 1 || got[0].GetRef().String() != "system:credit-card-payments" {
			t.Errorf("got %v (total %d), want [system:credit-card-payments]", got, total)
		}
	})

	t.Run("matches namespace and colon-qualified refs without error", func(t *testing.T) {
		got, total := quickFindEntities(entities, "eu/bill", 20)
		if total != 1 || got[0].GetRef().String() != "component:eu/billing" {
			t.Errorf("got %v (total %d), want [component:eu/billing]", got, total)
		}
		got, total = quickFindEntities(entities, "domain:payments", 20)
		if total != 1 || got[0].GetRef().String() != "domain:payments" {
			t.Errorf("got %v (total %d), want [domain:payments]", got, total)
		}
		got, total = quickFindEntities(entities, "domain:pay", 20)
		if total != 1 || got[0].GetRef().String() != "domain:payments" {
			t.Errorf("got %v (total %d), want [domain:payments]", got, total)
		}
	})

	t.Run("respects limit while reporting total", func(t *testing.T) {
		got, total := quickFindEntities(entities, "payment", 2)
		if len(got) != 2 || total != 3 {
			t.Errorf("got len=%d total=%d, want len=2 total=3", len(got), total)
		}
	})
}

func TestServeQuickFind(t *testing.T) {
	s := newTestServer(t, store.NewDiskStore("../../examples/flights"))
	h := s.Handler()

	t.Run("matching query renders ranked results", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/ui/quick-find?q=payments", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, `data-quick-find-query="payments"`) {
			t.Errorf("expected data-quick-find-query attribute, got:\n%s", body)
		}
		if !strings.Contains(body, `href="/ui/domains/payments"`) {
			t.Errorf("expected link to /ui/domains/payments, got:\n%s", body)
		}
		if !strings.Contains(body, `id="quick-find-option-0"`) {
			t.Errorf("expected stable option id, got:\n%s", body)
		}
		if !strings.Contains(body, `data-quick-find-item`) {
			t.Errorf("expected data-quick-find-item attribute, got:\n%s", body)
		}
		if strings.Contains(body, "Credit Card Payments") {
			t.Errorf("expected entity title to be omitted, got:\n%s", body)
		}
	})

	t.Run("empty query renders prompt without items", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/ui/quick-find?q=", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(body, `data-quick-find-item`) {
			t.Errorf("expected no items for empty query, got:\n%s", body)
		}
	})

	t.Run("unmatched query renders fallback search link", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/ui/quick-find?q=nonexistent-xyz", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `No matching entities`) {
			t.Errorf("expected empty state message, got:\n%s", body)
		}
		if !strings.Contains(body, `href='/ui/entities?q=nonexistent-xyz'`) {
			t.Errorf("expected fallback search link, got:\n%s", body)
		}
	})
}
