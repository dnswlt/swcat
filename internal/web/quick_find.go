package web

import (
	"log"
	"net/http"
	"sort"
	"strings"

	"github.com/dnswlt/swcat/internal/catalog"
)

const quickFindLimit = 20

type quickFindMatch struct {
	entity catalog.Entity
	rank   int
	qname  string
	ref    string
}

// quickFindEntities filters and ranks entities for the quick-find dialog.
// It matches plain space-separated terms case-insensitively against entity
// name / qualified name (and full ref when a term contains ":"), never raising
// query syntax errors. Better matches (exact, prefix, substring, multi-token)
// sort first.
func quickFindEntities(entities []catalog.Entity, rawQuery string, limit int) ([]catalog.Entity, int) {
	q := strings.ToLower(strings.TrimSpace(rawQuery))
	if q == "" {
		return nil, 0
	}
	tokens := strings.Fields(q)

	var matches []quickFindMatch
	for _, e := range entities {
		rank, ok := quickFindRank(e, q, tokens)
		if !ok {
			continue
		}
		matches = append(matches, quickFindMatch{
			entity: e,
			rank:   rank,
			qname:  strings.ToLower(e.GetQName()),
			ref:    e.GetRef().String(),
		})
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].rank != matches[j].rank {
			return matches[i].rank < matches[j].rank
		}
		if matches[i].qname != matches[j].qname {
			return matches[i].qname < matches[j].qname
		}
		return matches[i].ref < matches[j].ref
	})

	total := len(matches)
	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}

	result := make([]catalog.Entity, len(matches))
	for i, m := range matches {
		result[i] = m.entity
	}
	return result, total
}

func quickFindRank(e catalog.Entity, q string, tokens []string) (int, bool) {
	name := strings.ToLower(e.GetMetadata().Name)
	qname := strings.ToLower(e.GetQName())

	if strings.ContainsRune(q, ':') {
		ref := strings.ToLower(e.GetRef().String())
		switch {
		case ref == q:
			return 0, true
		case strings.HasPrefix(ref, q):
			return 1, true
		case strings.Contains(ref, q):
			return 2, true
		}
		for _, tok := range tokens {
			if !strings.Contains(ref, tok) {
				return 0, false
			}
		}
		return 3, true
	}

	switch {
	case name == q || qname == q:
		return 0, true
	case strings.HasPrefix(name, q) || strings.HasPrefix(qname, q):
		return 1, true
	case strings.Contains(qname, q):
		return 2, true
	}

	if len(tokens) > 1 {
		for _, tok := range tokens {
			if !strings.Contains(qname, tok) {
				return 0, false
			}
		}
		return 3, true
	}
	return 0, false
}

func (s *Server) serveQuickFind(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	data := s.getStoreData(r)
	entities, total := quickFindEntities(data.repo.AllEntities(), query, quickFindLimit)
	params := map[string]any{
		"Query":      query,
		"Entities":   entities,
		"TotalCount": total,
		"Truncated":  total > len(entities),
	}
	out, err := s.renderTemplateFragment(r, "quick_find_results.html", params)
	if err != nil {
		log.Printf("Failed to render quick-find results: %v", err)
		http.Error(w, "Template rendering error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	w.Write(out)
}
