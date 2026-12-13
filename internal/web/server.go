package web

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dnswlt/swcat"
	"github.com/dnswlt/swcat/internal/api"
	"github.com/dnswlt/swcat/internal/bitbucket"
	"github.com/dnswlt/swcat/internal/catalog"
	catalog_pb "github.com/dnswlt/swcat/internal/catalog/pb"
	"github.com/dnswlt/swcat/internal/comments"
	"github.com/dnswlt/swcat/internal/config"
	"github.com/dnswlt/swcat/internal/database"
	"github.com/dnswlt/swcat/internal/dot"
	"github.com/dnswlt/swcat/internal/kube"
	"github.com/dnswlt/swcat/internal/lint"
	"github.com/dnswlt/swcat/internal/plugins"
	"github.com/dnswlt/swcat/internal/prometheus"
	"github.com/dnswlt/swcat/internal/query"
	"github.com/dnswlt/swcat/internal/repo"
	"github.com/dnswlt/swcat/internal/store"
	"github.com/dnswlt/swcat/internal/svg"
	lru "github.com/hashicorp/golang-lru/v2"
	"google.golang.org/protobuf/encoding/protojson"
	"gopkg.in/yaml.v3"
)

type ServerOptions struct {
	Addr            string        // E.g., "localhost:8080"
	BaseDir         string        // Directory from which resources (templates etc.) are read.
	DotPath         string        // E.g., "dot" (with dot on the PATH)
	DotTimeout      time.Duration // Time after which dot executions will be cancelled
	UseDotStreaming bool          // If true, keeps the dot process running and streams requests to it (Good for corporate Windows machines).
	ReadOnly        bool          // If true, no Edit/Clone/Delete operations will be supported.
	Version         string        // App version
	SVGCacheSize    int           // Size of the LRU cache for rendered SVGs
	DocumentsDir    string        // Directory from which HTML documents are served (bypasses store)
}

const (
	FindingsCacheSize = 128 // Maximum number of elements to hold in the lint findings cache.
)

// isReadOnly reports whether catalog (YAML) entities are read-only for this
// request. Editing entities means writing them back to a Git branch, so it is
// only allowed inside an edit session. For status observations, which live in
// the database independently of Git, use canEditObservations instead.
func (s *Server) isReadOnly(r *http.Request) bool {
	if s.opts.ReadOnly {
		return true
	}
	if g, ok := s.source.(*store.GitSource); ok {
		ref := s.getRef(r)
		return g.IsReadOnly() || !g.IsSession(ref)
	}
	return false
}

// canEditObservations reports whether status observations may be mutated.
// Unlike catalog entity edits (see isReadOnly), observations are stored in the
// database and are independent of the Git working branch, so they are writable
// on any ref (including the main branch), provided the server is not globally
// read-only and a database is configured.
func (s *Server) canEditObservations() bool {
	return !s.opts.ReadOnly && s.db != nil
}

func (s *Server) canStartSession(r *http.Request) bool {
	if s.opts.ReadOnly {
		return false
	}
	g, ok := s.source.(*store.GitSource)
	if !ok {
		return false
	}
	ref := s.getRef(r)
	return !g.IsReadOnly() && !g.IsSession(ref)
}

func (s *Server) getRef(r *http.Request) string {
	if v := r.Context().Value(ctxRef); v != nil {
		return v.(string)
	}
	return s.source.DefaultRef()
}

// storeData contains all data extracted from a given view of a Store at reference ref.
type storeData struct {
	ref           string
	repo          *repo.Repository
	config        *config.Bundle
	svgCache      *lru.Cache[string, *svg.Result]
	findingsCache *lru.Cache[string, []lint.Finding]
	// finder searches repo. It lives here rather than on Server because its
	// property providers need the repository and the findings cache of this
	// very ref (see newFinder).
	finder *repo.Finder
}

// StatusReader is used by Server to retrieve status information from
// other components that provide status information.
type StatusReader interface {
	// Snapshot retrieves the current snapshot of all available
	// component status information.
	Snapshot() map[string]any
}

type Server struct {
	opts     ServerOptions
	template *template.Template
	// Maps logical asset names (e.g. "main.js", "main.css") to their hashed
	// URLs (e.g. "/static/dist/main-abc123.js"). Populated from the Vite
	// manifest at startup; consumed by the "asset" template function.
	viteManifest map[string]string
	// Mutex to synchronize access to the server's state across concurrent requests.
	mu           sync.RWMutex
	storeDataMap map[string]*storeData
	source       store.Source

	dotRunner dot.Runner

	// The optional status reader (for the /status endpoint).
	statusReader StatusReader

	// The optional scheduler controller to pause/resume the scheduler.
	schedulerControl plugins.SchedulerControl

	// The optional plugins registry.
	// If set, plugins are available to update entity annotations.
	pluginRegistry *plugins.Registry

	// The optional linter.
	// If set, all entities will be linted using this global linter.
	linter *lint.Linter

	// An optional comments store.
	commentsStore comments.Store

	// The optional Kubernetes client.
	// If set, workloads can be queried from a remote cluster.
	kubeClient kube.Client

	// The optional Prometheus client.
	// If set, workloads can be queried from Prometheus.
	promClient prometheus.Querier

	// The optional Bitbucket client.
	// If set, code searches can be run against Bitbucket.
	bbClient bitbucket.Searcher

	// The optional SQLite database.
	// If set, entity status observations can be persisted.
	db *sql.DB

	// Server startup time. Used for cache busting JS/CSS resources.
	started time.Time
}

// ServerOption is a functional option for configuring a Server.
type ServerOption func(*Server)

// WithDatabase configures the server to use the given database.
func WithDatabase(db *sql.DB) ServerOption {
	return func(s *Server) {
		s.db = db
	}
}

// WithLinter configures the server to use the given linter.
func WithLinter(linter *lint.Linter) ServerOption {
	return func(s *Server) {
		s.linter = linter
	}
}

// WithPluginRegistry configures the server to use the given plugin registry.
func WithStatusReader(reader StatusReader) ServerOption {
	return func(s *Server) {
		s.statusReader = reader
	}
}

// WithPluginRegistry configures the server to use the given plugin registry.
func WithPluginRegistry(registry *plugins.Registry) ServerOption {
	return func(s *Server) {
		s.pluginRegistry = registry
	}
}

// WithCommentsStore configures the server to use the given comments store.
func WithCommentsStore(store comments.Store) ServerOption {
	return func(s *Server) {
		s.commentsStore = store
	}
}

// WithKubeClient configures the server to use the given Kubernetes client.
func WithKubeClient(client kube.Client) ServerOption {
	return func(s *Server) {
		s.kubeClient = client
	}
}

// WithPrometheusClient configures the server to use the given Prometheus client.
func WithPrometheusClient(client prometheus.Querier) ServerOption {
	return func(s *Server) {
		s.promClient = client
	}
}

// WithBitbucketClient configures the server to use the given Bitbucket client.
func WithBitbucketClient(client bitbucket.Searcher) ServerOption {
	return func(s *Server) {
		s.bbClient = client
	}
}

func (s *Server) SetSchedulerControl(control plugins.SchedulerControl) {
	s.schedulerControl = control
}

func NewServer(opts ServerOptions, source store.Source, serverOpts ...ServerOption) (*Server, error) {
	if opts.SVGCacheSize <= 0 {
		opts.SVGCacheSize = 128
	}
	var dotRunner dot.Runner
	if opts.UseDotStreaming {
		dotRunner = dot.NewStreamingRunner(opts.DotPath)
	} else {
		dotRunner = dot.NewRunner(opts.DotPath)
	}

	s := &Server{
		opts:         opts,
		storeDataMap: make(map[string]*storeData),
		source:       source,
		dotRunner:    dotRunner,
		started:      time.Now(),
	}

	for _, opt := range serverOpts {
		opt(s)
	}

	if err := s.reloadTemplates(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *storeData) lookupSVG(cacheKey string) (*svg.Result, bool) {
	return s.svgCache.Get(cacheKey)
}

func (s *storeData) storeSVG(cacheKey string, svg *svg.Result) {
	s.svgCache.Add(cacheKey, svg)
}

// hiddenSystemParts resolves the hide= values of a system's internal view to
// the entities they name, sorted by ref and without duplicates. Values that name
// none of the components, APIs and resources the view draws, or one the catalog
// hides already (see catalog.AnnotInternalView), are dropped, so they get no
// chip and cannot make the cache hold the same diagram twice.
func hiddenSystemParts(rp *repo.Repository, system *catalog.System, values []string) []catalog.Entity {
	parts := map[string]bool{}
	for _, refs := range [][]*catalog.Ref{system.GetComponents(), system.GetAPIs(), system.GetResources()} {
		for _, ref := range refs {
			parts[ref.String()] = true
		}
	}
	byRef := map[string]catalog.Entity{}
	for _, v := range values {
		ref, err := catalog.ParseRef(v)
		if err != nil || !parts[ref.String()] {
			continue
		}
		e := rp.Entity(ref)
		if e != nil && e.GetMetadata().Annotations[catalog.AnnotInternalView] != catalog.InternalViewHidden {
			byRef[ref.String()] = e
		}
	}
	var result []catalog.Entity
	for _, k := range slices.Sorted(maps.Keys(byRef)) {
		result = append(result, byRef[k])
	}
	return result
}

// refsKey returns a stable cache-key segment for a slice of refs: sorted ref strings joined by commas.
func refsKey(refs []*catalog.Ref) string {
	ids := make([]string, len(refs))
	for i, r := range refs {
		ids[i] = r.String()
	}
	slices.Sort(ids)
	return strings.Join(ids, ",")
}

func (s *Server) commentsEnabled() bool {
	return s.commentsStore != nil
}

func (s *Server) getFindings(data *storeData, e catalog.Entity) []lint.Finding {
	if s.linter == nil {
		return nil
	}
	ref := e.GetRef().String()
	if findings, ok := data.findingsCache.Get(ref); ok {
		return findings
	}

	findings := s.linter.LintWithResolver(e, data.repo)
	data.findingsCache.Add(ref, findings)
	return findings
}

// loadStoreData retrieves the storeData for ref from the cache, if present,
// or else loads it from the associated store.
func (s *Server) loadStoreData(ref string) (*storeData, error) {
	if ref == "" {
		ref = s.source.DefaultRef()
	}
	// Fast path: already cached
	s.mu.RLock()
	cached, ok := s.storeDataMap[ref]
	s.mu.RUnlock()
	if ok {
		return cached, nil
	}

	// Try to load data from store and add to cache.
	s.mu.Lock()
	defer s.mu.Unlock()

	st, err := s.source.Store(ref)
	if err != nil {
		return nil, fmt.Errorf("failed to obtain store for ref %q: %w", ref, err)
	}

	cfg := &config.Bundle{} // Default (empty) config
	storeCfg, err := config.Load(st, store.ConfigFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if storeCfg != nil {
		cfg = storeCfg
	}

	repoInstance, err := repo.Load(st, s.db, cfg.Catalog)
	if err != nil {
		return nil, err
	}

	data := s.newStoreData(ref, cfg, repoInstance)
	s.storeDataMap[ref] = data
	return data, nil
}

// newStoreData creates the per-ref data derived from repository: the SVG and
// lint findings caches, and the Finder that searches it.
func (s *Server) newStoreData(ref string, cfg *config.Bundle, repository *repo.Repository) *storeData {
	svgCache, err := lru.New[string, *svg.Result](s.opts.SVGCacheSize)
	if err != nil {
		panic(fmt.Sprintf("failed to create SVG cache (size: %d): %v", s.opts.SVGCacheSize, err))
	}

	findingsCache, err := lru.New[string, []lint.Finding](FindingsCacheSize)
	if err != nil {
		panic(fmt.Sprintf("failed to create findings cache: %v", err))
	}

	data := &storeData{
		ref:           ref,
		config:        cfg,
		repo:          repository,
		svgCache:      svgCache,
		findingsCache: findingsCache,
	}
	data.finder = s.newFinder(data)
	return data
}

// newFinder builds the Finder for data, registering the property providers that
// extend the query language beyond an entity's own fields.
//
// The providers are bound to a single storeData on purpose. The "lint" property
// resolves findings through getFindings, i.e. with data.repo as the resolver and
// through data.findingsCache, so that a query like "lint:error" sees exactly the
// findings the lint page shows for the same ref. A Finder shared across refs
// could not do that: it has no way to know which repository a query is running
// against, so it could only fall back to the resolver-less Linter.Lint, which
// silently skips the graph-based checks.
func (s *Server) newFinder(data *storeData) *repo.Finder {
	finder := repo.NewFinder()

	if s.commentsStore != nil {
		finder.RegisterPropertyProvider(query.PropertyProvider{
			Names: []string{"comment", "comments"},
			Values: func(e catalog.Entity, _ string) []string {
				comments, err := s.commentsStore.GetOpenComments(e.GetRef().String())
				if err != nil {
					// Warn but don't fail, treating as no comments found
					log.Printf("Failed to load comments for %s: %v", e.GetRef(), err)
					return nil
				}
				var values []string
				for _, c := range comments {
					values = append(values, c.Text, c.Author)
				}
				return values
			},
		})
	}

	if s.linter != nil {
		finder.RegisterPropertyProvider(query.PropertyProvider{
			Names: []string{"lint"},
			Values: func(e catalog.Entity, _ string) []string {
				var values []string
				for _, f := range s.getFindings(data, e) {
					values = append(values, string(f.Severity), f.RuleName)
				}
				return values
			},
		})
	}

	return finder
}

// updateStoreData updates the data stored for data.ref with a new storeData that holds the given repo.
// The SVG cache and findings cache of the new storeData are empty. Other values are copied from the given data.
//
// Callers of this method MUST ensure that s.mu is already held.
func (s *Server) updateStoreData(data *storeData, repository *repo.Repository) {
	s.storeDataMap[data.ref] = s.newStoreData(data.ref, data.config, repository)
}

// withRequestLogging wraps a handler and logs each request.
// Logs include method, path, remote address, and duration.
func (s *Server) withRequestLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// Capture requestURI in case it gets updated by middleware handlers
		urlPath := r.RequestURI
		// Wrap ResponseWriter to capture status code
		lrw := &loggingResponseWriter{ResponseWriter: w}

		next.ServeHTTP(lrw, r)

		duration := time.Since(start)
		log.Printf("%s %s %d %dms (remote=%s)",
			r.Method,
			urlPath,
			lrw.statusCode,
			duration.Milliseconds(),
			r.RemoteAddr,
		)
	})
}

// withCORS adds CORS headers to all responses to allow cross-origin requests.
func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")

		// Echo back the requested headers to avoid being brittle with a hardcoded list.
		if reqHeaders := r.Header.Get("Access-Control-Request-Headers"); reqHeaders != "" {
			w.Header().Set("Access-Control-Allow-Headers", reqHeaders)
		}

		// Expose htmx headers so JavaScript can read them in CORS requests
		w.Header().Set("Access-Control-Expose-Headers", "HX-Trigger-After-Swap, HX-Redirect, HX-Refresh")

		// Cache preflight requests for 24 hours to reduce overhead
		w.Header().Set("Access-Control-Max-Age", "86400")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) reloadTemplates() error {
	if err := s.loadViteManifest(); err != nil {
		return err
	}
	tmpl := template.New("root")
	tmpl = tmpl.Funcs(map[string]any{
		// These functions get replaced during request processing.
		"toURL":           undefinedTemplateFunction,
		"toEntityURL":     undefinedTemplateFunction,
		"uiURL":           undefinedTemplateFunction,
		"matchingPlugins": undefinedTemplateFunction,
		// "Static" functions
		"asset":         s.assetURL,
		"markdown":      markdown,
		"formatTags":    formatTags,
		"formatLabels":  formatLabels,
		"isCloneable":   isCloneable,
		"entitySummary": entitySummary,
		"parentSystem":  parentSystem,
		"dict":          dictFunc,
		"linkIcon":      linkIcon,
		"groupLinks":    groupLinks,
		"strJoin": func(elems []string, sep string) string {
			return strings.Join(elems, sep)
		},
	})
	var err error
	if s.opts.BaseDir == "" {
		s.template, err = tmpl.ParseFS(swcat.Files, "templates/*.html")
	} else {
		s.template, err = tmpl.ParseGlob(path.Join(s.opts.BaseDir, "templates/*.html"))
	}
	return err
}

// svgRenderer returns a new Renderer that uses this server's SVG config
// and dotRunner. The repository has to be passed in; this is typically
// going to be the s.State() obtained at the beginning of request processing.
func (s *Server) svgRenderer(data *storeData) *svg.Renderer {
	return svg.NewRenderer(data.repo, s.dotRunner, data.config.SVG)
}

// getStoreData retrieves the storeData from the request's context.
// It panics if no value is found under the expected context key.
func (s *Server) getStoreData(r *http.Request) *storeData {
	sd := r.Context().Value(ctxRefData)
	if sd == nil {
		panic(fmt.Sprintf("storeData called on request without %q context value (URL: %s)", ctxRefData, r.RequestURI))
	}
	return sd.(*storeData)
}

func (s *Server) serveComponents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := q.Get("q")
	data := s.getStoreData(r)
	components, queryErr := data.finder.FindComponents(data.repo, query)
	params := map[string]any{
		"PageTitle":     "Components",
		"Components":    components,
		"SearchPath":    toListURLWithContext(r.Context(), catalog.KindComponent),
		"EntitiesLabel": "components",
		"Query":         query,
		"QueryError":    queryErr,
	}

	if r.Header.Get("HX-Request") == "true" {
		// htmx request: only render the results
		s.serveHTMLPage(w, r, "components_results.html", params)
		return
	}
	// full page
	s.serveHTMLPage(w, r, "components.html", params)
}

func (s *Server) serveSystems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := q.Get("q")
	data := s.getStoreData(r)

	systems, queryErr := data.finder.FindSystems(data.repo, query)
	params := map[string]any{
		"PageTitle":     "Systems",
		"Systems":       systems,
		"SearchPath":    toListURLWithContext(r.Context(), catalog.KindSystem),
		"EntitiesLabel": "systems",
		"Query":         query,
		"QueryError":    queryErr,
	}

	if r.Header.Get("HX-Request") == "true" {
		// htmx request: only render the results
		s.serveHTMLPage(w, r, "systems_results.html", params)
		return
	}
	// full page
	s.serveHTMLPage(w, r, "systems.html", params)
}

// externalChip is one selectable neighbor in a relationship view: a system on a
// system page, a domain on a domain page.
type externalChip struct {
	Name     string
	Ref      string // entity reference for the data-entity-ref attribute
	Selected bool   // whether it is shown; all of them are when nothing is selected
	Sole     bool   // whether it is the only selected one, so clicking it shows all again
}

// detailOption is one step of the detail control.
type detailOption struct {
	Value  string
	Name   string
	Active bool
}

// linkOption is one choice of a view control whose choices are links, such as
// the APIs a component page expands or whether edges have labels.
// hiddenChip is an entity hidden from an internal view, whose chip brings it
// back. It names only its own entity: the request is built from the URL, which
// holds the rest (see web/relationships.js).
type hiddenChip struct {
	Name string
	Ref  string
}

type linkOption struct {
	Name   string
	Href   string
	Active bool
}

// expandOptions offers the sets of APIs a component page can expand at once:
// none, the provided ones, the consumed ones, or all of them. Each option
// replaces the e= list, so shift-clicking a single API still adjusts it from
// there. "Provided" and "Consumed" are left out for a component that has no API
// on that side, where they would do what "None" does; "All" is always offered.
// An option is active if exactly its APIs are expanded, which can make two of
// them active at once: "Consumed" and "All" for a component that provides no
// API, or that consumes every API it provides.
func expandOptions(baseURL string, provided, consumed, expanded []*catalog.Ref) []linkOption {
	if len(provided) == 0 && len(consumed) == 0 {
		return nil
	}
	set := func(refs ...[]*catalog.Ref) map[string]bool {
		m := map[string]bool{}
		for _, rs := range refs {
			for _, r := range rs {
				m[r.String()] = true
			}
		}
		return m
	}
	all := set(provided, consumed)
	// Expanded refs that are not APIs of this component change nothing.
	current := map[string]bool{}
	for ref := range set(expanded) {
		if all[ref] {
			current[ref] = true
		}
	}
	option := func(name string, apis map[string]bool) linkOption {
		refs := slices.Sorted(maps.Keys(apis))
		vals := url.Values{"e": refs}
		href := baseURL
		if len(refs) > 0 {
			href += "?" + vals.Encode()
		}
		return linkOption{Name: name, Href: href, Active: maps.Equal(apis, current)}
	}

	opts := []linkOption{option("None", nil)}
	if len(provided) > 0 {
		opts = append(opts, option("Provided", set(provided)))
	}
	if len(consumed) > 0 {
		opts = append(opts, option("Consumed", set(consumed)))
	}
	return append(opts, option("All", all))
}

// svgTab is one of the internal/external tabs above a relationship view.
type svgTab struct {
	Active bool
	Name   string
	Href   string
}

type svgRoutes struct {
	// Maps each fully qualified entity reference to its /ui URL.
	Entities map[string]string `json:"entities"`
}

// svgMetadata is the struct that is rendered as JSON for SVG metadata
// in HTML responses (embedded in a <script> tag).
type svgMetadata struct {
	*dot.SVGGraphMetadata
	Routes svgRoutes `json:"routes"`
}

// Builds the JSON SVG metadata object. This includes both the given SVGGraphMetadata
// as well as "routes", i.e. the /ui URLs for all entities contained in the graph
// or listed in its tooltips.
func (s *Server) svgMetadataJSON(r *http.Request, svgMeta *dot.SVGGraphMetadata) (template.JS, error) {
	ctx := r.Context()
	entities := make(map[string]string)
	for ref := range svgMeta.Nodes {
		u, err := toURLWithContext(ctx, ref)
		if err != nil {
			return "", fmt.Errorf("could not create URL for %s: %v", ref, err)
		}
		entities[ref] = u
	}
	// Entities that tooltips list without drawing them are linked too.
	for _, e := range svgMeta.Edges {
		for _, sec := range e.Sections {
			for _, item := range sec.Items {
				if _, ok := entities[item.Ref]; ok {
					continue
				}
				u, err := toURLWithContext(ctx, item.Ref)
				if err != nil {
					return "", fmt.Errorf("could not create URL for %s: %v", item.Ref, err)
				}
				entities[item.Ref] = u
			}
		}
	}
	meta := svgMetadata{
		SVGGraphMetadata: svgMeta,
		Routes: svgRoutes{
			Entities: entities,
		},
	}
	json, err := json.Marshal(meta)
	if err != nil {
		return "", fmt.Errorf("cannot marshal svgMetadata: %v", err)
	}
	return template.JS(json), nil
}

// graphURLFromMetadata builds a graph builder URL from SVG metadata. It filters out
// "Group" and "System" entities, as they tend to clutter the graph.
func (s *Server) graphURLFromMetadata(ctx context.Context, meta *dot.SVGGraphMetadata) (string, error) {
	var entities []string
	for refStr := range meta.Nodes {
		ref, err := catalog.ParseRef(refStr)
		if err != nil {
			return "", fmt.Errorf("failed to parse ref %q from SVG metadata: %w", refStr, err)
		}
		if ref.Kind != catalog.KindGroup && ref.Kind != catalog.KindSystem {
			entities = append(entities, refStr)
		}
	}
	return toGraphURLWithContext(ctx, entities), nil
}

func (s *Server) withDotTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if s.opts.DotTimeout <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, s.opts.DotTimeout)
}

// diagramView is one of the views a page can show of an entity's
// relationships: what it is cached under, how it is rendered, and the controls
// the page shows for it. Each view is built from only the params it uses, and
// keyed by them, so that a param the view ignores cannot cache the same
// diagram twice.
type diagramView struct {
	internal bool // the internal view, rather than the external one
	cacheKey string
	render   func(ctx context.Context, rd *svg.Renderer) (*svg.Result, error)
	params   map[string]any // the view's controls, for relationships_svg.html
}

// addDiagramView renders view, or takes it from the cache, and adds it to
// params, together with its controls and the tabs that switch between the
// views. It reports false if it failed and has written the error response.
func (s *Server) addDiagramView(w http.ResponseWriter, r *http.Request, data *storeData, view diagramView, params map[string]any) bool {
	svgResult, ok := data.lookupSVG(view.cacheKey)
	if !ok {
		ctx, cancel := s.withDotTimeout(r.Context())
		defer cancel()
		var err error
		svgResult, err = view.render(ctx, s.svgRenderer(data))
		if err != nil {
			http.Error(w, "Failed to render SVG", http.StatusInternalServerError)
			log.Printf("Failed to render SVG: %v", err)
			return false
		}
		data.storeSVG(view.cacheKey, svgResult)
	}
	maps.Copy(params, view.params)
	params["SVGTabs"] = []svgTab{
		{Active: !view.internal, Name: "External", Href: setQueryParam(r, "view", "external").RequestURI()},
		{Active: view.internal, Name: "Internal", Href: setQueryParam(r, "view", "internal").RequestURI()},
	}
	params["SVG"] = template.HTML(svgResult.SVG)
	metaJSON, err := s.svgMetadataJSON(r, svgResult.Metadata)
	if err != nil {
		http.Error(w, "Failed to create metadata JSON", http.StatusInternalServerError)
		log.Printf("Failed to create metadata JSON: %v", err)
		return false
	}
	params["SVGMetadataJSON"] = metaJSON
	return true
}

// parseSelection returns the s= values of r that are refs of kind.
func parseSelection(r *http.Request, kind catalog.Kind) []*catalog.Ref {
	var refs []*catalog.Ref
	for _, v := range r.URL.Query()["s"] {
		if ref, err := catalog.ParseRefAs(kind, v); err == nil {
			refs = append(refs, ref)
		}
	}
	return refs
}

// externalChips returns a chip per neighbor of an external view. Selecting
// nothing selects everything.
func externalChips[E catalog.Entity](neighbors []E, selection []*catalog.Ref) []externalChip {
	selectedIDs := map[string]bool{}
	for _, ref := range selection {
		selectedIDs[ref.String()] = true
	}
	narrowed := len(selectedIDs) > 0
	var chips []externalChip
	for _, n := range neighbors {
		selected := selectedIDs[n.GetRef().String()]
		chips = append(chips, externalChip{
			Name:     n.GetQName(),
			Ref:      n.GetRef().String(),
			Selected: !narrowed || selected,
			Sole:     selected && len(selectedIDs) == 1,
		})
	}
	return chips
}

// systemExternalView is the systems around system and how they relate to it.
// Its params:
// - s= (select): narrow the view to these systems, shown with their parts
// - detail= (systems|apis|all): how far into a system the view goes
func systemExternalView(r *http.Request, rp *repo.Repository, system *catalog.System) diagramView {
	detail := svg.ParseDetailLevel(r.URL.Query().Get("detail"), svg.DetailAPIs)
	opts := svg.NewSystemViewOptions(parseSelection(r, catalog.KindSystem), detail)
	return diagramView{
		cacheKey: fmt.Sprintf("%s?s=%s&d=%s", system.GetRef(), refsKey(opts.SelectedSystems), opts.Detail),
		render: func(ctx context.Context, rd *svg.Renderer) (*svg.Result, error) {
			return rd.SystemExternalGraph(ctx, system, opts)
		},
		params: map[string]any{
			"ExternalChips": externalChips(rp.SurroundingSystems(system), opts.SelectedSystems),
			"DetailOptions": []detailOption{
				{Value: "systems", Name: "Systems", Active: detail == svg.DetailSystems},
				{Value: "apis", Name: "APIs", Active: detail == svg.DetailAPIs},
				{Value: "all", Name: "All", Active: detail == svg.DetailAll},
			},
		},
	}
}

// systemInternalView is the parts of system and how they relate. Its params:
// - labels= (on|off): whether edges are labelled
// - hide= (select): parts of the system to leave out
func systemInternalView(r *http.Request, rp *repo.Repository, system *catalog.System) diagramView {
	q := r.URL.Query()
	hidden := hiddenSystemParts(rp, system, q["hide"])
	opts := &svg.SystemInternalViewOptions{HideEdgeLabels: q.Get("labels") == "off"}
	var chips []hiddenChip
	for _, e := range hidden {
		opts.Hidden = append(opts.Hidden, e.GetRef())
		chips = append(chips, hiddenChip{Name: e.GetQName(), Ref: e.GetRef().String()})
	}
	return diagramView{
		internal: true,
		cacheKey: fmt.Sprintf("%s?i=true&l=%t&h=%s", system.GetRef(), opts.HideEdgeLabels, refsKey(opts.Hidden)),
		render: func(ctx context.Context, rd *svg.Renderer) (*svg.Result, error) {
			return rd.SystemInternalGraph(ctx, system, opts)
		},
		params: map[string]any{
			// Always explicit, as for detail=: a shared link keeps showing what
			// its author saw, whatever the default becomes.
			"LabelOptions": []linkOption{
				{Name: "On", Href: setQueryParam(r, "labels", "on").RequestURI(), Active: !opts.HideEdgeLabels},
				{Name: "Off", Href: setQueryParam(r, "labels", "off").RequestURI(), Active: opts.HideEdgeLabels},
			},
			// Shift-clicking an entity hides it, and its chip brings it back.
			"ShiftClickAction": "hide",
			"HiddenChips":      chips,
		},
	}
}

func (s *Server) serveSystem(w http.ResponseWriter, r *http.Request, systemID string) {
	systemRef, err := catalog.ParseRefAs(catalog.KindSystem, systemID)
	if err != nil {
		http.Error(w, "Invalid systemID", http.StatusBadRequest)
		return
	}
	data := s.getStoreData(r)

	system := data.repo.System(systemRef)
	if system == nil {
		http.NotFound(w, r)
		return
	}
	params := map[string]any{
		"System":    system,
		"PageTitle": system.GetQName(),
	}
	systemURL, err := toURLWithContext(r.Context(), system)
	if err != nil {
		http.Error(w, "Failed to build system URL", http.StatusInternalServerError)
		log.Printf("Failed to build system URL: %v", err)
		return
	}
	params["EntityURL"] = systemURL

	var view diagramView
	if r.URL.Query().Get("view") == "internal" {
		view = systemInternalView(r, data.repo, system)
	} else {
		view = systemExternalView(r, data.repo, system)
	}
	if !s.addDiagramView(w, r, data, view, params) {
		return
	}

	activeComments, err := s.getActiveComments(system.GetRef())
	if err != nil {
		log.Printf("Failed to get comments for %s: %v", system.GetRef(), err)
	}
	params["Comments"] = activeComments
	params["Entity"] = system.GetRef()
	params["Findings"] = s.getFindings(data, system)

	s.setCustomContent(system, &data.config.UI, params)

	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "svg-wrapper" {
		// Only replace the SVG div. Trigger an svgUpdated event so the frontend can re-scan the SVG metadata JSON.
		w.Header().Set("HX-Trigger-After-Swap", "svgUpdated")
		s.serveHTMLPage(w, r, "relationships_svg.html", params)
		return
	}

	s.serveHTMLPage(w, r, "system_detail.html", params)
}

func (s *Server) serveComponent(w http.ResponseWriter, r *http.Request, componentID string) {
	componentRef, err := catalog.ParseRefAs(catalog.KindComponent, componentID)
	if err != nil {
		http.Error(w, "Invalid componentID", http.StatusBadRequest)
		return
	}
	data := s.getStoreData(r)

	component := data.repo.Component(componentRef)
	if component == nil {
		http.NotFound(w, r)
		return
	}
	params := map[string]any{
		"Component": component,
		"PageTitle": component.GetQName(),
	}

	// Parse view options from query params:
	// - e= (expand): APIs to show in full detail (with consumers/providers)
	var expandedAPIs []*catalog.Ref
	for _, v := range r.URL.Query()["e"] {
		if ref, err := catalog.ParseRefAs(catalog.KindAPI, v); err == nil {
			expandedAPIs = append(expandedAPIs, ref)
		}
	}
	viewOpts := &svg.ComponentViewOptions{ExpandedAPIs: expandedAPIs}

	cacheKey := fmt.Sprintf("%s?e=%s", component.GetRef(), refsKey(expandedAPIs))

	svgResult, ok := data.lookupSVG(cacheKey)
	if !ok {
		var err error
		ctx, cancel := s.withDotTimeout(r.Context())
		defer cancel()
		svgResult, err = s.svgRenderer(data).ComponentGraph(ctx, component, viewOpts)
		if err != nil {
			http.Error(w, "Failed to render SVG", http.StatusInternalServerError)
			log.Printf("Failed to render SVG: %v", err)
			return
		}
		data.storeSVG(cacheKey, svgResult)
	}
	componentURL, err := toURLWithContext(r.Context(), component)
	if err != nil {
		http.Error(w, "Failed to build component URL", http.StatusInternalServerError)
		log.Printf("Failed to build component URL: %v", err)
		return
	}
	apiRefs := func(refs []*catalog.LabelRef) []*catalog.Ref {
		out := make([]*catalog.Ref, len(refs))
		for i, r := range refs {
			out[i] = r.Ref
		}
		return out
	}
	params["ExpandOptions"] = expandOptions(componentURL,
		apiRefs(component.Spec.ProvidesAPIs), apiRefs(component.Spec.ConsumesAPIs), expandedAPIs)

	params["SVG"] = template.HTML(svgResult.SVG)
	params["SVGMetadataJSON"], err = s.svgMetadataJSON(r, svgResult.Metadata)
	if err != nil {
		http.Error(w, "Failed to create metadata JSON", http.StatusInternalServerError)
		log.Printf("Failed to create metadata JSON: %v", err)
		return
	}
	// Add link to graph explorer
	graphURL, err := s.graphURLFromMetadata(r.Context(), svgResult.Metadata)
	if err != nil {
		log.Printf("Failed to generate graph URL, skipping link: %v", err)
	} else {
		params["GraphURL"] = graphURL
		params["GraphIcon"] = template.HTML(navbarIconSVGs["Graph"])
	}

	activeComments, err := s.getActiveComments(component.GetRef())
	if err != nil {
		log.Printf("Failed to get comments for %s: %v", component.GetRef(), err)
	}
	params["Comments"] = activeComments
	params["Entity"] = component.GetRef()
	params["Findings"] = s.getFindings(data, component)
	params["ObservedEndpoints"] = observedEndpointsSections(component, data.repo)

	s.setCustomContent(component, &data.config.UI, params)

	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "svg-wrapper" {
		// Only replace the SVG div. Trigger an svgUpdated event so the frontend can re-scan the SVG metadata JSON.
		w.Header().Set("HX-Trigger-After-Swap", "svgUpdated")
		s.serveHTMLPage(w, r, "relationships_svg.html", params)
		return
	}

	s.serveHTMLPage(w, r, "component_detail.html", params)
}

func (s *Server) serveAPIs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := q.Get("q")
	data := s.getStoreData(r)

	apis, queryErr := data.finder.FindAPIs(data.repo, query)
	params := map[string]any{
		"PageTitle":     "APIs",
		"APIs":          apis,
		"SearchPath":    toListURLWithContext(r.Context(), catalog.KindAPI),
		"EntitiesLabel": "apis",
		"Query":         query,
		"QueryError":    queryErr,
	}

	if r.Header.Get("HX-Request") == "true" {
		// htmx request: only render the results
		s.serveHTMLPage(w, r, "apis_results.html", params)
		return
	}
	// full page
	s.serveHTMLPage(w, r, "apis.html", params)
}

func (s *Server) setCustomContent(e catalog.Entity, cfg *config.UIConfig, params map[string]any) {
	customContent := customContentForEntity(e, cfg)
	for _, cc := range customContent {
		if cc.Err != "" {
			log.Printf("Custom content error for %q (%s): %s", e.GetQName(), cc.Heading, cc.Err)
		}
	}
	params["CustomContent"] = customContent
}

func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request, apiID string) {
	apiRef, err := catalog.ParseRefAs(catalog.KindAPI, apiID)
	if err != nil {
		http.Error(w, "Invalid apiID", http.StatusBadRequest)
		return
	}
	data := s.getStoreData(r)

	ap := data.repo.API(apiRef)
	if ap == nil {
		http.NotFound(w, r)
		return
	}
	params := map[string]any{
		"PageTitle": ap.GetQName(),
		"API":       ap,
	}

	cacheKey := ap.GetRef().String()
	svgResult, ok := data.lookupSVG(cacheKey)
	if !ok {
		var err error
		ctx, cancel := s.withDotTimeout(r.Context())
		defer cancel()
		svgResult, err = s.svgRenderer(data).APIGraph(ctx, ap)
		if err != nil {
			http.Error(w, "Failed to render SVG", http.StatusInternalServerError)
			log.Printf("Failed to render SVG: %v", err)
			return
		}
		data.storeSVG(cacheKey, svgResult)
	}
	params["SVG"] = template.HTML(svgResult.SVG)
	params["SVGMetadataJSON"], err = s.svgMetadataJSON(r, svgResult.Metadata)
	if err != nil {
		http.Error(w, "Failed to create metadata JSON", http.StatusInternalServerError)
		log.Printf("Failed to create metadata JSON: %v", err)
		return
	}

	// Add link to graph explorer
	graphURL, err := s.graphURLFromMetadata(r.Context(), svgResult.Metadata)
	if err != nil {
		log.Printf("Failed to generate graph URL, skipping link: %v", err)
	} else {
		params["GraphURL"] = graphURL
		params["GraphIcon"] = template.HTML(navbarIconSVGs["Graph"])
	}

	activeComments, err := s.getActiveComments(ap.GetRef())
	if err != nil {
		log.Printf("Failed to get comments for %s: %v", ap.GetRef(), err)
	}
	params["Comments"] = activeComments
	params["Entity"] = ap.GetRef()
	params["Findings"] = s.getFindings(data, ap)

	s.setCustomContent(ap, &data.config.UI, params)
	s.serveHTMLPage(w, r, "api_detail.html", params)
}

func (s *Server) serveResources(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := q.Get("q")
	data := s.getStoreData(r)

	resources, queryErr := data.finder.FindResources(data.repo, query)
	params := map[string]any{
		"PageTitle":     "Resources",
		"Resources":     resources,
		"SearchPath":    toListURLWithContext(r.Context(), catalog.KindResource),
		"EntitiesLabel": "resources",
		"Query":         query,
		"QueryError":    queryErr,
	}

	if r.Header.Get("HX-Request") == "true" {
		// htmx request: only render the results
		s.serveHTMLPage(w, r, "resources_results.html", params)
		return
	}
	// full page
	s.serveHTMLPage(w, r, "resources.html", params)
}

func (s *Server) serveResource(w http.ResponseWriter, r *http.Request, resourceID string) {
	resourceRef, err := catalog.ParseRefAs(catalog.KindResource, resourceID)
	if err != nil {
		http.Error(w, "Invalid resourceID", http.StatusBadRequest)
		return
	}
	data := s.getStoreData(r)

	resource := data.repo.Resource(resourceRef)
	if resource == nil {
		http.NotFound(w, r)
		return
	}
	params := map[string]any{
		"PageTitle": resource.GetQName(),
		"Resource":  resource,
	}

	cacheKey := resource.GetRef().String()
	svgResult, ok := data.lookupSVG(cacheKey)
	if !ok {
		var err error
		ctx, cancel := s.withDotTimeout(r.Context())
		defer cancel()
		svgResult, err = s.svgRenderer(data).ResourceGraph(ctx, resource)
		if err != nil {
			http.Error(w, "Failed to render SVG", http.StatusInternalServerError)
			log.Printf("Failed to render SVG: %v", err)
			return
		}
		data.storeSVG(cacheKey, svgResult)
	}
	params["SVG"] = template.HTML(svgResult.SVG)
	params["SVGMetadataJSON"], err = s.svgMetadataJSON(r, svgResult.Metadata)
	if err != nil {
		http.Error(w, "Failed to create metadata JSON", http.StatusInternalServerError)
		log.Printf("Failed to create metadata JSON: %v", err)
		return
	}
	// Add link to graph explorer
	graphURL, err := s.graphURLFromMetadata(r.Context(), svgResult.Metadata)
	if err != nil {
		log.Printf("Failed to generate graph URL, skipping link: %v", err)
	} else {
		params["GraphURL"] = graphURL
		params["GraphIcon"] = template.HTML(navbarIconSVGs["Graph"])
	}

	activeComments, err := s.getActiveComments(resource.GetRef())
	if err != nil {
		log.Printf("Failed to get comments for %s: %v", resource.GetRef(), err)
	}
	params["Comments"] = activeComments
	params["Entity"] = resource.GetRef()
	params["Findings"] = s.getFindings(data, resource)

	s.setCustomContent(resource, &data.config.UI, params)

	s.serveHTMLPage(w, r, "resource_detail.html", params)
}

func (s *Server) serveDomains(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := q.Get("q")
	data := s.getStoreData(r)

	domains, queryErr := data.finder.FindDomains(data.repo, query)
	params := map[string]any{
		"PageTitle":     "Domains",
		"Domains":       domains,
		"SearchPath":    toListURLWithContext(r.Context(), catalog.KindDomain),
		"EntitiesLabel": "domains",
		"Query":         query,
		"QueryError":    queryErr,
	}

	if r.Header.Get("HX-Request") == "true" {
		// htmx request: only render the results
		s.serveHTMLPage(w, r, "domains_results.html", params)
		return
	}
	// full page
	s.serveHTMLPage(w, r, "domains.html", params)
}

// domainExternalView is the domains around domain and how they relate to it:
// the system view's controls, one level up. Its params:
// - s= (select): narrow the view to these domains
// - detail= (domains|systems): whether their systems are drawn
func domainExternalView(r *http.Request, rp *repo.Repository, domain *catalog.Domain) diagramView {
	detail := svg.ParseDetailLevel(r.URL.Query().Get("detail"), svg.DetailSystems)
	opts := svg.NewDomainViewOptions(parseSelection(r, catalog.KindDomain), detail)
	return diagramView{
		cacheKey: fmt.Sprintf("%s?s=%s&d=%s", domain.GetRef(), refsKey(opts.SelectedDomains), opts.Detail),
		render: func(ctx context.Context, rd *svg.Renderer) (*svg.Result, error) {
			return rd.DomainExternalGraph(ctx, domain, opts)
		},
		params: map[string]any{
			"ExternalChips": externalChips(rp.SurroundingDomains(domain), opts.SelectedDomains),
			"DetailOptions": []detailOption{
				{Value: "domains", Name: "Domains", Active: detail == svg.DetailDomains},
				{Value: "systems", Name: "Systems", Active: detail == svg.DetailSystems},
			},
		},
	}
}

// domainInternalView is the systems of domain and how they relate. It has no
// params.
func domainInternalView(domain *catalog.Domain) diagramView {
	return diagramView{
		internal: true,
		cacheKey: domain.GetRef().String() + "?i=true",
		render: func(ctx context.Context, rd *svg.Renderer) (*svg.Result, error) {
			return rd.DomainInternalGraph(ctx, domain)
		},
	}
}

func (s *Server) serveDomain(w http.ResponseWriter, r *http.Request, domainID string) {
	domainRef, err := catalog.ParseRefAs(catalog.KindDomain, domainID)
	if err != nil {
		http.Error(w, "Invalid domainID", http.StatusBadRequest)
		return
	}
	data := s.getStoreData(r)

	domain := data.repo.Domain(domainRef)
	if domain == nil {
		http.NotFound(w, r)
		return
	}
	params := map[string]any{
		"PageTitle": domain.GetQName(),
		"Domain":    domain,
	}

	params["EntityURL"], err = toURLWithContext(r.Context(), domain)
	if err != nil {
		http.Error(w, "Failed to build domain URL", http.StatusInternalServerError)
		log.Printf("Failed to build domain URL: %v", err)
		return
	}
	var view diagramView
	if r.URL.Query().Get("view") == "internal" {
		view = domainInternalView(domain)
	} else {
		view = domainExternalView(r, data.repo, domain)
	}
	if !s.addDiagramView(w, r, data, view, params) {
		return
	}

	activeComments, err := s.getActiveComments(domain.GetRef())
	if err != nil {
		log.Printf("Failed to get comments for %s: %v", domain.GetRef(), err)
	}
	params["Comments"] = activeComments
	params["Entity"] = domain.GetRef()
	params["Findings"] = s.getFindings(data, domain)

	s.setCustomContent(domain, &data.config.UI, params)

	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "svg-wrapper" {
		w.Header().Set("HX-Trigger-After-Swap", "svgUpdated")
		s.serveHTMLPage(w, r, "relationships_svg.html", params)
		return
	}

	s.serveHTMLPage(w, r, "domain_detail.html", params)
}

func (s *Server) serveGroups(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := q.Get("q")
	data := s.getStoreData(r)

	groups, queryErr := data.finder.FindGroups(data.repo, query)
	params := map[string]any{
		"PageTitle":     "Groups",
		"Groups":        groups,
		"SearchPath":    toListURLWithContext(r.Context(), catalog.KindGroup),
		"EntitiesLabel": "groups",
		"Query":         query,
		"QueryError":    queryErr,
	}

	if r.Header.Get("HX-Request") == "true" {
		// htmx request: only render the results
		s.serveHTMLPage(w, r, "groups_results.html", params)
		return
	}
	// full page
	s.serveHTMLPage(w, r, "groups.html", params)
}

func (s *Server) serveGroup(w http.ResponseWriter, r *http.Request, groupID string) {
	groupRef, err := catalog.ParseRefAs(catalog.KindGroup, groupID)
	if err != nil {
		http.Error(w, "Invalid groupID", http.StatusBadRequest)
		return
	}
	data := s.getStoreData(r)

	group := data.repo.Group(groupRef)
	if group == nil {
		http.NotFound(w, r)
		return
	}
	params := map[string]any{
		"PageTitle":         group.GetQName(),
		"Group":             group,
		"OwnedEntityGroups": groupOwnedEntities(data.repo.AllEntities(), group.GetRef()),
	}

	activeComments, err := s.getActiveComments(group.GetRef())
	if err != nil {
		log.Printf("Failed to get comments for %s: %v", group.GetRef(), err)
	}
	params["Comments"] = activeComments
	params["Entity"] = group.GetRef()
	params["Findings"] = s.getFindings(data, group)

	s.setCustomContent(group, &data.config.UI, params)

	s.serveHTMLPage(w, r, "group_detail.html", params)
}

// renderGraphSVG renders the SVG for the given selected entities.
// Returns the SVG HTML and metadata, or empty params if rendering fails.
func (s *Server) renderGraphSVG(r *http.Request, data *storeData, selectedEntities []catalog.Entity) map[string]any {
	params := map[string]any{"SelectedEntities": selectedEntities}

	if len(selectedEntities) == 0 {
		return params
	}

	systemsAsClusters := r.URL.Query().Get("clusters") == "1"

	entityRefs := make([]*catalog.Ref, len(selectedEntities))
	for i, e := range selectedEntities {
		entityRefs[i] = e.GetRef()
	}
	cacheKey := fmt.Sprintf("graph?ids=%s&clusters=%v", refsKey(entityRefs), systemsAsClusters)

	// Get or render SVG
	svgResult, ok := data.lookupSVG(cacheKey)
	if !ok {
		ctx, cancel := s.withDotTimeout(r.Context())
		defer cancel()
		var err error
		svgResult, err = s.svgRenderer(data).Graph(ctx, selectedEntities, svg.GraphOptions{
			SystemsAsClusters: systemsAsClusters,
		})
		if err != nil {
			log.Printf("Failed to render SVG: %v", err)
			return params
		}
		data.storeSVG(cacheKey, svgResult)
	}

	params["SVG"] = template.HTML(svgResult.SVG)
	params["SystemsAsClusters"] = systemsAsClusters
	svgMeta, err := s.svgMetadataJSON(r, svgResult.Metadata)
	if err != nil {
		log.Printf("Failed to create metadata JSON: %v", err)
	} else {
		params["SVGMetadataJSON"] = svgMeta
	}

	return params
}

// Plugin predicates must resolve against the same catalog snapshot as the page.
func (s *Server) pluginTemplateFuncs(r *http.Request) template.FuncMap {
	return template.FuncMap{
		"matchingPlugins": func(e catalog.Entity) []string {
			if s.pluginRegistry == nil {
				return nil
			}
			matching := s.pluginRegistry.MatchingPlugins(e, s.getStoreData(r).repo)
			slices.Sort(matching)
			return matching
		},
	}
}

// renderTemplateFragment renders a template with context-aware URL functions.
func (s *Server) renderTemplateFragment(r *http.Request, templateName string, params map[string]any) ([]byte, error) {
	tmpl, err := s.template.Clone()
	if err != nil {
		return nil, fmt.Errorf("clone template: %w", err)
	}

	tmpl = tmpl.Funcs(s.pluginTemplateFuncs(r)).Funcs(map[string]any{
		"toURL": func(s any) (string, error) {
			return toURLWithContext(r.Context(), s)
		},
		"toEntityURL": func(s any) (string, error) {
			return toEntityURLWithContext(r.Context(), s)
		},
	})

	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, templateName, params); err != nil {
		return nil, fmt.Errorf("execute template %s: %w", templateName, err)
	}

	return buf.Bytes(), nil
}

func (s *Server) serveGraph(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	data := s.getStoreData(r)

	// Process e= query parameters to get selected entities
	var selectedEntities []catalog.Entity
	selectedIDs := make(map[string]bool)
	for _, e := range q["e"] {
		if ref, err := catalog.ParseRef(e); err == nil {
			if entity := data.repo.Entity(ref); entity != nil {
				selectedEntities = append(selectedEntities, entity)
				selectedIDs[entity.GetRef().String()] = true
			}
		}
	}
	slices.SortFunc(selectedEntities, func(a, b catalog.Entity) int {
		return a.GetRef().Compare(b.GetRef())
	})

	// "Fully connect" action: expand selectedEntities to all entities on any
	// path connecting two of them, then redirect to the canonical URL.
	if r.Header.Get("HX-Request") == "true" && q.Get("connect") == "full" {
		maxDepth, _ := strconv.Atoi(q.Get("maxDepth"))
		connected := FullyConnectedGraph(data.repo, selectedEntities, maxDepth)
		slices.SortFunc(connected, func(a, b catalog.Entity) int {
			return a.GetRef().Compare(b.GetRef())
		})
		vals := url.Values{}
		for _, e := range connected {
			vals.Add("e", e.GetRef().String())
		}
		if q.Get("clusters") == "1" {
			vals.Set("clusters", "1")
		}
		if qStr := q.Get("q"); qStr != "" {
			vals.Set("q", qStr)
		}
		redirectURL := uiURLWithContext(r.Context(), "graph")
		if encoded := vals.Encode(); encoded != "" {
			redirectURL += "?" + encoded
		}
		w.Header().Set("HX-Redirect", redirectURL)
		w.WriteHeader(http.StatusOK)
		return
	}

	// Retrieve entities matching query q=, filtering out already selected ones
	var entities []catalog.Entity
	var queryErr error
	query := q.Get("q")
	if query != "" {
		var found []catalog.Entity
		found, queryErr = data.finder.FindEntities(data.repo, query)
		for _, e := range found {
			if !selectedIDs[e.GetRef().String()] {
				entities = append(entities, e)
			}
		}
	}

	// Handle htmx requests
	if r.Header.Get("HX-Request") == "true" {
		refreshFull := q.Get("refresh") == "full"
		graphURL := uiURLWithContext(r.Context(), "graph")

		if refreshFull {
			// Entity add/remove: return the results + SVG with OOB swap
			resultsHTML, err := s.renderTemplateFragment(r, "graph_results.html", map[string]any{
				"Entities":   entities,
				"QueryError": queryErr,
				"GraphURL":   graphURL,
			})
			if err != nil {
				log.Printf("Failed to render graph_results.html: %v", err)
				http.Error(w, "Template rendering error", http.StatusInternalServerError)
				return
			}

			svgParams := s.renderGraphSVG(r, data, selectedEntities)
			svgParams["GraphURL"] = graphURL
			svgHTML, err := s.renderTemplateFragment(r, "graph_svg.html", svgParams)
			if err != nil {
				log.Printf("Failed to render graph_svg.html: %v", err)
				// Continue without SVG rather than failing the whole request
				svgHTML = nil
			}

			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			w.Header().Set("HX-Trigger-After-Swap", "svgUpdated")
			w.Write(resultsHTML)
			if svgHTML != nil {
				w.Write(svgHTML)
			}
			return
		}

		// Search only: render just the results
		s.serveHTMLPage(w, r, "graph_results.html", map[string]any{
			"Entities":   entities,
			"QueryError": queryErr,
			"GraphURL":   graphURL,
		})
		return
	}

	// Full page render
	graphURL := uiURLWithContext(r.Context(), "graph")
	params := map[string]any{
		"PageTitle":        "Graph builder",
		"Entities":         entities,
		"SelectedEntities": selectedEntities,
		"SearchPath":       graphURL,
		"GraphURL":         graphURL,
		"EntitiesLabel":    "entities",
		"Query":            query,
		"QueryError":       queryErr,
	}

	// Add SVG rendering (reuse the helper method)
	maps.Copy(params, s.renderGraphSVG(r, data, selectedEntities))

	// full page
	s.serveHTMLPage(w, r, "graph.html", params)
}

func (s *Server) serveEntities(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := q.Get("q")
	data := s.getStoreData(r)

	entities, queryErr := data.finder.FindEntities(data.repo, query)
	params := map[string]any{
		"PageTitle":     "Search",
		"Entities":      entities,
		"SearchPath":    uiURLWithContext(r.Context(), "entities"),
		"EntitiesLabel": "entities",
		"Query":         query,
		"QueryError":    queryErr,
	}

	if r.Header.Get("HX-Request") == "true" {
		// htmx request: only render the results
		s.serveHTMLPage(w, r, "entities_results.html", params)
		return
	}
	// full page
	s.serveHTMLPage(w, r, "entities.html", params)
}

func (s *Server) serveEntityYAML(w http.ResponseWriter, r *http.Request, entityRef string, templateFile string) {
	ref, err := catalog.ParseRef(entityRef)
	if err != nil {
		http.Error(w, "Invalid entity ref", http.StatusBadRequest)
		return
	}
	data := s.getStoreData(r)
	entity := data.repo.Entity(ref)
	if entity == nil {
		http.NotFound(w, r)
		return
	}

	var prefix string
	switch templateFile {
	case "entity_edit.html":
		prefix = "Edit"
	case "entity_clone.html":
		prefix = "Clone"
	case "entity_source.html":
		prefix = "Source"
	case "entity_delete.html":
		prefix = "Delete"
	}

	params := map[string]any{
		"PageTitle": fmt.Sprintf("%s %s", prefix, entity.GetQName()),
		"Entity":    entity,
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(store.YAMLIndent)
	if err := enc.Encode(entity.GetSourceInfo().Node); err != nil {
		http.Error(w, "Failed to get YAML", http.StatusInternalServerError)
		log.Printf("Failed to encode YAML for %q: %v", entityRef, err)
		return
	}
	params["YAML"] = buf.String()

	// Add status observations, rendered as structured fields with the
	// Value field pretty-printed as JSON.
	if status := entity.GetStatus(); status != nil && len(status.Observations) > 0 {
		params["Observations"] = observationViews(entity.GetRef(), status.Observations)
		params["CanEditObservations"] = s.canEditObservations()
	}

	s.serveHTMLPage(w, r, templateFile, params)
}

// observationView is a single status observation prepared for HTML rendering.
type observationView struct {
	Name      string
	Producer  string
	UpdatedAt time.Time
	Version   string
	Meta      map[string]string
	ValueJSON string // Observation.Value, pretty-printed as JSON.
	DeleteURL string // Endpoint for the DELETE request that removes this observation.
}

// observationViews turns the observation map into a slice sorted by name,
// pretty-printing each Value as indented JSON for display.
func observationViews(ref *catalog.Ref, obs map[string]catalog.Observation) []observationView {
	views := make([]observationView, 0, len(obs))
	for name, o := range obs {
		var vb bytes.Buffer
		if err := json.Indent(&vb, o.Value, "", "  "); err != nil {
			// Not valid JSON: fall back to the raw value.
			vb.Reset()
			vb.Write(o.Value)
		}
		views = append(views, observationView{
			Name:      name,
			Producer:  o.Producer,
			UpdatedAt: o.UpdatedAt,
			Version:   o.Version,
			Meta:      o.Meta,
			ValueJSON: vb.String(),
			// The key may contain a '/', so escape it as a single path segment.
			DeleteURL: fmt.Sprintf("/catalog/entities/%s/observations/%s",
				url.PathEscape(ref.String()), url.PathEscape(name)),
		})
	}
	slices.SortFunc(views, func(a, b observationView) int {
		return strings.Compare(a.Name, b.Name)
	})
	return views
}

func (s *Server) serveEntityClone(w http.ResponseWriter, r *http.Request, entityRef string) {
	s.serveEntityYAML(w, r, entityRef, "entity_clone.html")
}

func (s *Server) serveEntitySource(w http.ResponseWriter, r *http.Request, entityRef string) {
	s.serveEntityYAML(w, r, entityRef, "entity_source.html")
}

func (s *Server) serveEntityEdit(w http.ResponseWriter, r *http.Request, entityRef string) {
	s.serveEntityYAML(w, r, entityRef, "entity_edit.html")
}

func (s *Server) serveEntityDelete(w http.ResponseWriter, r *http.Request, entityRef string) {
	s.serveEntityYAML(w, r, entityRef, "entity_delete.html")
}

func (s *Server) isHX(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true"
}

func (s *Server) renderErrorSnippet(w http.ResponseWriter, errorMsg string) {
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	// Clone the template before executing it here as well (even though we don't
	// add any request-scoped Funcs), b/c otherwise we cannot clone it anymore:
	// We'd get the error
	//
	// Failed to clone template: html/template: cannot Clone "root" after it has executed
	tmpl, err := s.template.Clone()
	if err != nil {
		log.Printf("Failed to clone template: %v", err)
		http.Error(w, "Template clone error", http.StatusInternalServerError)
		return
	}

	err = tmpl.ExecuteTemplate(w, "error_message.html", map[string]any{
		"Error": errorMsg,
	})
	if err != nil {
		log.Printf("Failed to render error message: %v", err)
	}
}

func (s *Server) renderErrorList(w http.ResponseWriter, summary string, errs []string) {
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	tmpl, err := s.template.Clone()
	if err != nil {
		log.Printf("Failed to clone template: %v", err)
		http.Error(w, "Template clone error", http.StatusInternalServerError)
		return
	}

	err = tmpl.ExecuteTemplate(w, "error_list.html", map[string]any{
		"Summary": summary,
		"Errors":  errs,
	})
	if err != nil {
		log.Printf("Failed to render error list: %v", err)
	}
}

func (s *Server) renderSuccessSnippet(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	tmpl, err := s.template.Clone()
	if err != nil {
		log.Printf("Failed to clone template: %v", err)
		http.Error(w, "Template clone error", http.StatusInternalServerError)
		return
	}

	err = tmpl.ExecuteTemplate(w, "success_message.html", map[string]any{
		"Message": msg,
	})
	if err != nil {
		log.Printf("Failed to render success message: %v", err)
	}
}

func (s *Server) createEntity(w http.ResponseWriter, r *http.Request) {
	if !s.isHX(r) {
		http.Error(w, "Entity updates must be done via HTMX", http.StatusBadRequest)
		return
	}
	if s.isReadOnly(r) {
		http.Error(w, "Cannot update entities in read-only mode", http.StatusPreconditionFailed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Failed to parse form", http.StatusBadRequest)
		return
	}

	clonedFrom := r.FormValue("cloned_from")
	clonedRef, err := catalog.ParseRef(clonedFrom)
	if err != nil {
		http.Error(w, "Invalid entity reference", http.StatusBadRequest)
		return
	}
	data := s.getStoreData(r)
	clonedEntity := data.repo.Entity(clonedRef)
	if clonedEntity == nil {
		http.NotFound(w, r)
		return
	}

	newYAML := r.FormValue("yaml")
	newAPIEntity, err := api.NewEntityFromString(newYAML)
	if err != nil {
		s.renderErrorSnippet(w, fmt.Sprintf("Failed to parse new YAML: %v", err))
		return
	}
	// Copy over path: the cloned entity will be stored in the same file.
	path := clonedEntity.GetSourceInfo().Path
	newAPIEntity.GetSourceInfo().Path = path

	newEntity, err := catalog.NewEntityFromAPI(newAPIEntity)
	if err != nil {
		s.renderErrorSnippet(w, fmt.Sprintf("Invalid entity: %v", err))
		return
	}

	if data.repo.Exists(newEntity) {
		s.renderErrorSnippet(w, fmt.Sprintf("Entity %s already exists", newEntity.GetRef()))
		return
	}

	newRepo, err := data.repo.InsertOrUpdateEntity(newEntity)
	if err != nil {
		s.renderErrorSnippet(w, fmt.Sprintf("Failed to insert entity into repo: %v", err))
		return
	}

	// Acquire write lock
	s.mu.Lock()
	defer s.mu.Unlock()

	// Update repository in server's cache
	s.updateStoreData(data, newRepo)

	// Update the YAML file.
	st, err := s.source.Store(data.ref)
	if err != nil {
		http.Error(w, "Failed to obtain store", http.StatusInternalServerError)
		log.Printf("Failed to obtain store for ref %q: %v", data.ref, err)
		return
	}
	err = store.InsertOrReplaceEntity(st, path, newAPIEntity)
	if err != nil {
		http.Error(w, "Failed to update store", http.StatusInternalServerError)
		log.Printf("Error updating store: %v", err)
		return
	}

	redirectURL, err := toURLWithContext(r.Context(), newEntity.GetRef())
	if err != nil {
		// This must not happen: we must always be able to get a URL for our own entities.
		panic(fmt.Sprintf("Failed to create entityURL for valid entity reference: %v", err))
	}

	w.Header().Set("HX-Redirect", redirectURL)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) deleteEntity(w http.ResponseWriter, r *http.Request, entityRef string) {
	if !s.isHX(r) {
		http.Error(w, "Entity updates must be done via HTMX", http.StatusBadRequest)
		return
	}
	if s.isReadOnly(r) {
		http.Error(w, "Cannot update entities in read-only mode", http.StatusPreconditionFailed)
		return
	}

	ref, err := catalog.ParseRef(entityRef)
	if err != nil {
		http.Error(w, "Invalid entity reference", http.StatusBadRequest)
		return
	}

	data := s.getStoreData(r)
	entity := data.repo.Entity(ref)
	if entity == nil {
		http.NotFound(w, r)
		return
	}

	// Update the repo
	newRepo, err := data.repo.DeleteEntity(entity.GetRef())
	if err != nil {
		s.renderErrorSnippet(w, fmt.Sprintf("Failed to delete entity from repo: %v", err))
		return
	}

	// Acquire write lock
	s.mu.Lock()
	defer s.mu.Unlock()

	// Update repository in server's cache
	s.updateStoreData(data, newRepo)

	// Update the YAML file.
	st, err := s.source.Store(data.ref)
	if err != nil {
		http.Error(w, "Failed to obtain store", http.StatusInternalServerError)
		log.Printf("Failed to obtain store for ref %q: %v", data.ref, err)
		return
	}
	err = store.DeleteEntity(st, entity.GetSourceInfo().Path, catalog.APIRef(ref))
	if err != nil {
		http.Error(w, "Failed to update store", http.StatusInternalServerError)
		log.Printf("Error updating store: %v", err)
		return
	}

	// Redirect to parent system, if it exists. Else redirect to list view.
	var redirectURL string
	if sp, ok := entity.(catalog.SystemPart); ok {
		redirectURL, err = toURLWithContext(r.Context(), sp.GetSystem())
	} else {
		redirectURL = toListURLWithContext(r.Context(), entity.GetKind())
	}
	if err != nil {
		// This must not happen: we must always be able to get a URL for our own entities.
		http.Error(w, "Failed to create entity URL", http.StatusInternalServerError)
		panic(fmt.Sprintf("Failed to create entity URL for valid entity reference: %v", err))
	}
	w.Header().Set("HX-Redirect", redirectURL)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) updateEntity(w http.ResponseWriter, r *http.Request, entityRef string) {
	if !s.isHX(r) {
		http.Error(w, "Entity updates must be done via HTMX", http.StatusBadRequest)
		return
	}
	if s.isReadOnly(r) {
		http.Error(w, "Cannot update entities in read-only mode", http.StatusPreconditionFailed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Failed to parse form", http.StatusBadRequest)
		return
	}

	ref, err := catalog.ParseRef(entityRef)
	if err != nil {
		http.Error(w, "Invalid entity reference", http.StatusBadRequest)
		return
	}

	data := s.getStoreData(r)
	originalEntity := data.repo.Entity(ref)
	if originalEntity == nil {
		http.NotFound(w, r)
		return
	}

	newYAML := r.FormValue("yaml")
	newAPIEntity, err := api.NewEntityFromString(newYAML)
	if err != nil {
		s.renderErrorSnippet(w, fmt.Sprintf("Failed to parse new YAML: %v", err))
		return
	}
	newEntity, err := catalog.NewEntityFromAPI(newAPIEntity)
	if err != nil {
		s.renderErrorSnippet(w, fmt.Sprintf("Invalid entity: %v", err))
		return
	}

	// Only update if the entity reference remains the same, i.e.:
	// - no changes of the kind, namespace, or name
	if !newEntity.GetRef().Equal(originalEntity.GetRef()) {
		errMsg := fmt.Sprintf("Updated entity ID does not match original (old: %q, new: %q)",
			newEntity.GetRef(), originalEntity.GetRef())
		s.renderErrorSnippet(w, errMsg)
		return
	}

	// Acquire write lock
	s.mu.Lock()
	defer s.mu.Unlock()

	// Update the repo
	newRepo, err := data.repo.InsertOrUpdateEntity(newEntity)
	if err != nil {
		s.renderErrorSnippet(w, fmt.Sprintf("Failed to update entity in repo: %v", err))
		return
	}
	// Copy over path information for re-editing later.
	path := originalEntity.GetSourceInfo().Path
	newEntity.GetSourceInfo().Path = path

	// Update repository in server's cache
	s.updateStoreData(data, newRepo)

	// Update the YAML file.
	st, err := s.source.Store(data.ref)
	if err != nil {
		http.Error(w, "Failed to obtain store", http.StatusInternalServerError)
		log.Printf("Failed to obtain store for ref %q: %v", data.ref, err)
		return
	}
	err = store.InsertOrReplaceEntity(st, path, newAPIEntity)
	if err != nil {
		http.Error(w, "Failed to update store", http.StatusInternalServerError)
		log.Printf("Error updating store: %v", err)
		return
	}

	redirectURL, err := toURLWithContext(r.Context(), ref)
	if err != nil {
		// This must not happen: we must always be able to get a URL for our own entities.
		panic(fmt.Sprintf("Failed to create entityURL for valid entity reference: %v", err))
	}

	w.Header().Set("HX-Redirect", redirectURL)
	w.WriteHeader(http.StatusOK)
}

// mergeAndStoreObservation merges observation under key into entity and
// persists it to the database. It acquires the server write lock, writes an
// HTTP error response on failure, and reports whether the update succeeded.
//
// There is no need to clear storeDataMap afterwards: MergeObservations updates
// the in-memory entity in the cached repo, so the change is immediately visible.
func (s *Server) mergeAndStoreObservation(w http.ResponseWriter, r *http.Request, data *storeData, entity catalog.Entity, key string, observation catalog.Observation) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !catalog.MergeObservations(entity, map[string]catalog.Observation{key: observation}) {
		http.Error(w, "Entity kind does not support status observations", http.StatusBadRequest)
		return false
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	set := map[string]catalog.Observation{key: observation}
	if err := database.UpdateObservations(ctx, s.db, entity.GetRef().String(), set, nil); err != nil {
		http.Error(w, "Failed to store observation", http.StatusInternalServerError)
		log.Printf("Failed to store observation %q for %s: %v", key, entity.GetRef(), err)
		return false
	}

	// Observations can affect lint findings, so drop this entity's cached
	// findings; they will be recomputed on the next getFindings call.
	data.findingsCache.Remove(entity.GetRef().String())
	return true
}

// updateObservation creates or updates a single status observation for an entity.
//
// Status observations are machine-generated status updates stored in the
// database, separate from the human-edited YAML files. This handler lets
// external systems push an observation via a REST call, mirroring what the
// plugin runner does for entities it processes.
func (s *Server) updateObservation(w http.ResponseWriter, r *http.Request, entityRefStr string, key string) {
	if !s.canEditObservations() {
		http.Error(w, "Cannot edit observations", http.StatusPreconditionFailed)
		return
	}
	if !catalog.IsValidObservationKey(key) {
		http.Error(w, "Invalid observation key", http.StatusBadRequest)
		return
	}

	// Parse the request body as a protobuf Observation (see the Observation
	// message in proto/swcat/catalog/v1/catalog.proto). Using the generated
	// proto type means clients have a documented, versioned wire schema instead
	// of an ad-hoc JSON shape defined here. The observation key is taken from
	// the URL path, not the body.
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read request body", http.StatusBadRequest)
		return
	}
	var obsPB catalog_pb.Observation
	if err := protojson.Unmarshal(body, &obsPB); err != nil {
		http.Error(w, "Failed to parse request body as an Observation", http.StatusBadRequest)
		return
	}
	observation := catalog.ObservationFromPB(&obsPB)
	if len(observation.Value) == 0 {
		http.Error(w, "Observation 'value' is required", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(observation.Producer) == "" {
		http.Error(w, "Observation 'producer' is required", http.StatusBadRequest)
		return
	}
	// updatedAt is server-assigned when the client does not supply one.
	if observation.UpdatedAt.IsZero() {
		observation.UpdatedAt = time.Now()
	}

	// Parse the entity reference string.
	ref, err := catalog.ParseRef(entityRefStr)
	if err != nil {
		http.Error(w, "Invalid entity reference", http.StatusBadRequest)
		return
	}

	// Look up the entity in the repository.
	data := s.getStoreData(r)
	entity := data.repo.Entity(ref)
	if entity == nil {
		http.NotFound(w, r)
		return
	}

	if !s.mergeAndStoreObservation(w, r, data, entity, key, observation) {
		return
	}

	w.WriteHeader(http.StatusOK)
	fmt.Fprintln(w, "OK")
}

// deleteObservation removes a single status observation (identified by key)
// from an entity. It is the inverse of updateObservation. Deleting a key that
// does not exist is a no-op and still returns 200, so the operation is
// idempotent.
func (s *Server) deleteObservation(w http.ResponseWriter, r *http.Request, entityRefStr string, key string) {
	if !s.canEditObservations() {
		http.Error(w, "Cannot edit observations", http.StatusPreconditionFailed)
		return
	}
	if strings.TrimSpace(key) == "" {
		http.Error(w, "Empty observation key", http.StatusBadRequest)
		return
	}

	// Parse the entity reference string.
	ref, err := catalog.ParseRef(entityRefStr)
	if err != nil {
		http.Error(w, "Invalid entity reference", http.StatusBadRequest)
		return
	}

	// Look up the entity in the repository.
	data := s.getStoreData(r)
	entity := data.repo.Entity(ref)
	if entity == nil {
		http.NotFound(w, r)
		return
	}

	// Acquire write lock for the database update.
	s.mu.Lock()
	defer s.mu.Unlock()

	// Remove from the in-memory entity and from the database.
	if !catalog.DeleteObservations(entity, []string{key}) {
		http.Error(w, "Entity kind does not support status observations", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := database.UpdateObservations(ctx, s.db, entity.GetRef().String(), nil, []string{key}); err != nil {
		http.Error(w, "Failed to delete observation", http.StatusInternalServerError)
		log.Printf("Failed to delete observation %q for %s: %v", key, ref, err)
		return
	}

	// No need to clear storeDataMap: DeleteObservations already updated the
	// in-memory entity in the cached repo, so the change is immediately visible.
	// Observations can affect lint findings, so drop this entity's cached ones.
	data.findingsCache.Remove(ref.String())

	w.WriteHeader(http.StatusOK)
	fmt.Fprintln(w, "OK")
}

// updateObservedEndpoints lets external tools push the endpoints they observed
// for a source entity (see the ObservedEndpoints message in
// proto/swcat/catalog/v1/catalog.proto). The reported endpoints are stored as a
// single status observation under the key "swcat-endpoints/<detected_by>", so
// each detecting tool owns one observation and re-reporting replaces it.
func (s *Server) updateObservedEndpoints(w http.ResponseWriter, r *http.Request) {
	if !s.canEditObservations() {
		http.Error(w, "Cannot edit observations", http.StatusPreconditionFailed)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read request body", http.StatusBadRequest)
		return
	}
	var epsPB catalog_pb.ObservedEndpoints
	if err := protojson.Unmarshal(body, &epsPB); err != nil {
		http.Error(w, "Failed to parse request body as ObservedEndpoints", http.StatusBadRequest)
		return
	}

	// detected_by is required and, because it forms the status observation key
	// "swcat-endpoints/<detected_by>", must be a hyphen-separated source identifier.
	detectedBy := strings.TrimSpace(epsPB.DetectedBy)
	if detectedBy == "" {
		http.Error(w, "'detected_by' is required", http.StatusBadRequest)
		return
	}
	key, ok := catalog.ObservedEndpointsKey(detectedBy)
	if !ok {
		http.Error(w, "'detected_by' must be a hyphen-separated identifier, e.g. \"kafka-scanner\"", http.StatusBadRequest)
		return
	}

	// Resolve the source entity reference and verify it exists.
	if epsPB.Source == nil {
		http.Error(w, "'source' is required", http.StatusBadRequest)
		return
	}
	srcRef, err := catalog.RefFromPB(epsPB.Source)
	if err != nil {
		http.Error(w, fmt.Sprintf("Invalid 'source' reference: %v", err), http.StatusBadRequest)
		return
	}

	// Convert and validate the payload (parses and validates every counterpart ref).
	observed, err := catalog.ObservedEndpointsFromPB(&epsPB)
	if err != nil {
		http.Error(w, fmt.Sprintf("Invalid observed endpoints: %v", err), http.StatusBadRequest)
		return
	}
	// observed_at maps to Observation.UpdatedAt; default to the receive time
	// when the client omits it.
	observedAt := time.Now()
	if epsPB.ObservedAt != nil {
		observedAt = epsPB.ObservedAt.AsTime()
	}

	data := s.getStoreData(r)
	srcEntity := data.repo.Entity(srcRef)
	if srcEntity == nil {
		http.Error(w, fmt.Sprintf("Source entity %s not found", srcRef), http.StatusNotFound)
		return
	}

	// Reference integrity: every counterpart entity must exist in the catalog.
	// Counterparts outside the catalog are reported as 'external' instead.
	for i, ep := range observed.Endpoints {
		for j, cp := range ep.Counterparts {
			if cp.Entity != nil && data.repo.Entity(cp.Entity) == nil {
				http.Error(w, fmt.Sprintf("endpoints[%d].counterparts[%d]: entity %s not found", i, j, cp.Entity), http.StatusNotFound)
				return
			}
		}
	}

	value, err := json.Marshal(observed)
	if err != nil {
		http.Error(w, "Failed to encode observed endpoints", http.StatusInternalServerError)
		return
	}
	observation := catalog.Observation{
		Value:     value,
		Producer:  detectedBy,
		UpdatedAt: observedAt,
		Version:   strings.TrimSpace(epsPB.Version),
		Meta:      epsPB.Meta,
	}

	if !s.mergeAndStoreObservation(w, r, data, srcEntity, key, observation) {
		return
	}

	w.WriteHeader(http.StatusOK)
	fmt.Fprintln(w, "OK")
}

// deleteObservedEndpoints removes the observed-endpoints observation reported
// by a single tool ("swcat-endpoints/<detected_by>") from every entity that
// carries it. This is an administrative escape hatch for cleaning up after a
// misbehaving external scanner that left stale endpoints behind.
func (s *Server) deleteObservedEndpoints(w http.ResponseWriter, r *http.Request, detectedBy string) {
	if !s.canEditObservations() {
		http.Error(w, "Cannot edit observations", http.StatusPreconditionFailed)
		return
	}

	key, ok := catalog.ObservedEndpointsKey(strings.TrimSpace(detectedBy))
	if !ok {
		http.Error(w, "'detectedBy' must be a hyphen-separated identifier, e.g. \"kafka-scanner\"", http.StatusBadRequest)
		return
	}

	deleted, err := s.deleteObservationsByKey(r.Context(), database.KeySelector{Key: key}, false)
	if err != nil {
		http.Error(w, "Failed to delete observed endpoints", http.StatusInternalServerError)
		log.Printf("Failed to delete observation %q: %v", key, err)
		return
	}
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "OK, deleted %q from %d entities\n", key, len(deleted))
}

// deletedObservations lists the observation keys deleted from one entity.
type deletedObservations struct {
	Entity string   `json:"entity"`
	Keys   []string `json:"keys"`
}

// deleteObservationsBulk deletes the observations selected by the query from
// every entity that carries them: either the exact key=, or all keys starting
// with prefix=. Exactly one of them must be given, and neither may be blank, so
// a request can never select all observations. With dryRun=true, it only
// reports what would be deleted. The response lists the affected entities.
func (s *Server) deleteObservationsBulk(w http.ResponseWriter, r *http.Request) {
	if !s.canEditObservations() {
		http.Error(w, "Cannot edit observations", http.StatusPreconditionFailed)
		return
	}
	q := r.URL.Query()
	key, prefix := q.Get("key"), q.Get("prefix")
	if (key == "") == (prefix == "") {
		http.Error(w, "Exactly one of the query parameters key= and prefix= is required", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(key+prefix) == "" {
		http.Error(w, "key= and prefix= must not be blank", http.StatusBadRequest)
		return
	}
	dryRun := false
	if v := q.Get("dryRun"); v != "" {
		var err error
		if dryRun, err = strconv.ParseBool(v); err != nil {
			http.Error(w, "dryRun= must be true or false", http.StatusBadRequest)
			return
		}
	}

	deleted, err := s.deleteObservationsByKey(r.Context(), database.KeySelector{Key: key, Prefix: prefix}, dryRun)
	if err != nil {
		http.Error(w, "Failed to delete observations", http.StatusInternalServerError)
		log.Printf("Failed to delete observations (key=%q, prefix=%q): %v", key, prefix, err)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{"dryRun": dryRun, "deleted": deleted}); err != nil {
		log.Printf("Failed to encode deleted observations as JSON: %v", err)
	}
}

// deleteObservationsByKey deletes the observations sel selects from the
// database, for all entities: also those absent from every loaded catalog
// revision (e.g. deleted ones), whose rows would otherwise survive and
// reappear if the entity returns. If anything was deleted, it clears the
// cached catalogs, so they reload with the remaining observations on their next
// request. It returns the deleted keys per entity,
// sorted by entity. With dryRun, nothing is deleted.
func (s *Server) deleteObservationsByKey(ctx context.Context, sel database.KeySelector, dryRun bool) ([]deletedObservations, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rows, err := database.DeleteObservationsByKey(ctx, s.db, sel, dryRun)
	if err != nil {
		return nil, err
	}

	deleted := make([]deletedObservations, 0, len(rows))
	for _, row := range rows {
		deleted = append(deleted, deletedObservations{Entity: row.EntityRef, Keys: row.Keys})
	}
	if !dryRun && len(rows) > 0 {
		// The default revision's entities (the only ones that load
		// observations) still hold the deleted ones. Dropping the cache, as
		// plugin runs do, is simpler than patching it.
		s.storeDataMap = make(map[string]*storeData)
	}
	return deleted, nil
}

func (s *Server) serveAutocomplete(w http.ResponseWriter, r *http.Request) {
	field := r.URL.Query().Get("field")
	if strings.TrimSpace(field) == "" {
		http.Error(w, "Missing or empty field= query parameter", http.StatusBadRequest)
		return
	}
	// Determine entity ref from Referer header.
	referer := r.Header.Get("Referer")
	ref, err := entityRefFromReferer(referer)
	if err != nil {
		http.Error(w, fmt.Sprintf("Could not retrieve entity ref from Referer: %s: %v", referer, err), http.StatusBadRequest)
		return
	}
	data := s.getStoreData(r)
	// Get completions for requested field.
	fieldType := "plain"
	var completions []string
	switch field {
	case "metadata.annotations":
		fieldType = "key"
		completions = data.repo.AnnotationKeys(ref.Kind)
	case "metadata.labels":
		fieldType = "key"
		completions = data.repo.LabelKeys(ref.Kind)
	case "spec.consumesApis", "spec.providesApis":
		fieldType = "item"
		// Constant queries cannot fail.
		apis, _ := data.finder.FindAPIs(data.repo, "")
		completions = make([]string, len(apis))
		for i, a := range apis {
			completions[i] = a.GetRef().QName()
		}
	case "spec.dependsOn":
		fieldType = "item"
		entities, _ := data.finder.FindEntities(data.repo, "kind:component OR kind:resource")
		completions = make([]string, len(entities))
		for i, a := range entities {
			// Use fully qualified refs including the kind for dependsOn.
			completions[i] = a.GetRef().String()
		}
	case "spec.owner":
		fieldType = "value"
		groups, _ := data.finder.FindGroups(data.repo, "")
		completions = make([]string, len(groups))
		for i, g := range groups {
			completions[i] = g.GetRef().QName()
		}
	case "spec.system":
		fieldType = "value"
		systems, _ := data.finder.FindSystems(data.repo, "")
		completions = make([]string, len(systems))
		for i, s := range systems {
			completions[i] = s.GetRef().QName()
		}
	case "spec.lifecycle", "spec.type":
		fieldType = "value"
		_, fieldName, _ := strings.Cut(field, ".")
		var err error
		completions, err = data.repo.SpecFieldValues(ref.Kind, fieldName)
		if err != nil {
			http.Error(w,
				fmt.Sprintf("Cannot get values for kind %v and field %s: %v", ref.Kind, field, err),
				http.StatusBadRequest)
			return
		}
	}
	slices.Sort(completions)

	// Send completion list back in response.
	res, err := json.Marshal(map[string]any{
		"fieldType":   fieldType,
		"completions": completions,
	})
	if err != nil {
		log.Printf("Failed to encode completions as JSON: %v", err)
		http.Error(w, "JSON marshalling error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	w.Write(res)
}

func (s *Server) serveHTMLPage(w http.ResponseWriter, r *http.Request, templateFile string, params map[string]any) {
	var output bytes.Buffer

	navItems := []*NavBarItem{
		NavItem(toListURLWithContext(r.Context(), catalog.KindDomain), "Domains"),
		NavItem(toListURLWithContext(r.Context(), catalog.KindSystem), "Systems"),
		NavItem(toListURLWithContext(r.Context(), catalog.KindComponent), "Components"),
		NavItem(toListURLWithContext(r.Context(), catalog.KindResource), "Resources"),
		NavItem(toListURLWithContext(r.Context(), catalog.KindAPI), "APIs"),
		NavItem(toListURLWithContext(r.Context(), catalog.KindGroup), "Groups"),
		NavIcon(uiURLWithContext(r.Context(), "entities"), "Search", "Search entities"),
		NavIcon(uiURLWithContext(r.Context(), "graph"), "Graph", "Graph builder"),
	}

	if s.hasDocuments() {
		navItems = append(navItems, NavIcon(uiURLWithContext(r.Context(), "documents"), "Document", "Embedded documents"))
	}

	if s.linter != nil {
		navItems = append(navItems, NavIcon(uiURLWithContext(r.Context(), "lint"), "Bug", "Lint findings"))
	}

	nav := NewNavBar(navItems...).SetActive(r.RequestURI)

	templateParams := map[string]any{
		"Now":             time.Now().Format("2006-01-02 15:04:05"),
		"NavBar":          nav,
		"ReadOnly":        s.isReadOnly(r),
		"CommentsEnabled": s.commentsEnabled(),
		"Version":         s.opts.Version,
	}
	// Add Refs if we're running on a Git source.
	if g, ok := s.source.(*store.GitSource); ok {
		refs, err := g.ListReferences()
		if err != nil {
			log.Printf("Failed to list references: %v", err)
		} else {
			currentRef := s.getRef(r)
			templateParams["RefOptions"] = refOptions(refs, currentRef, r)
			templateParams["CanStartSession"] = s.canStartSession(r)
			templateParams["IsSession"] = g.IsSession(currentRef)
		}
	}
	// Copy over provided params
	for k, v := range params {
		templateParams[k] = v
	}

	// Add HelpLink from config if available
	if v := r.Context().Value(ctxRefData); v != nil {
		if sd, ok := v.(*storeData); ok && sd.config != nil {
			var helplinks []config.HelpLink
			if hl := sd.config.UI.HelpLink; hl != nil {
				helplinks = append(helplinks, *hl)
			}
			helplinks = append(helplinks, sd.config.UI.HelpLinks...)
			templateParams["HelpLinks"] = helplinks
		}
	}

	// Clone template so we can safely update Funcs on a per-request basis.
	tmpl, err := s.template.Clone()
	if err != nil {
		log.Printf("Failed to clone template: %v", err)
		http.Error(w, "Template clone error", http.StatusInternalServerError)
		return
	}
	// Overwrite URL-functions with context-aware analogs.
	tmpl = tmpl.Funcs(s.pluginTemplateFuncs(r)).Funcs(map[string]any{
		"toURL": func(s any) (string, error) {
			return toURLWithContext(r.Context(), s)
		},
		"toEntityURL": func(s any) (string, error) {
			return toEntityURLWithContext(r.Context(), s)
		},
		"uiURL": func(suffix string) string {
			return uiURLWithContext(r.Context(), suffix)
		},
		"markdown": func(input string) (template.HTML, error) {
			return markdownWithMagicLinks(r.Context(), input)
		},
	})

	err = tmpl.ExecuteTemplate(&output, templateFile, templateParams)
	if err != nil {
		log.Printf("Failed to render template %q: %v", templateFile, err)
		http.Error(w, "Template rendering error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=UTF-8")
	w.Write(output.Bytes())
}

func (s *Server) serveEntitiesJSON(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := q.Get("q")
	data := s.getStoreData(r)
	entities, err := data.finder.FindEntities(data.repo, query)
	if err != nil {
		http.Error(w, fmt.Sprintf("Invalid query: %v", err), http.StatusBadRequest)
		return
	}

	resp := &catalog_pb.ListEntitiesResponse{
		Entities: make([]*catalog_pb.Entity, 0, len(entities)),
	}
	for _, e := range entities {
		pb := catalog.ToPB(e)
		if pb == nil {
			continue
		}
		resp.Entities = append(resp.Entities, pb)
	}

	output, err := protojson.Marshal(resp)
	if err != nil {
		log.Printf("Failed to marshal ListEntitiesResponse to protojson: %v", err)
		http.Error(w, "JSON marshalling error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	w.Write(output)
}

func (s *Server) reloadCatalog(w http.ResponseWriter, r *http.Request) {
	// Acquire write lock
	s.mu.Lock()
	defer s.mu.Unlock()

	started := time.Now()
	err := s.source.Refresh()
	if err != nil {
		log.Printf("Failed to refresh store: %v", err)
		s.renderErrorSnippet(w, fmt.Sprintf("Failed to refresh: %v", err))
		return
	}
	log.Printf("Store refreshed in %d ms.", time.Since(started).Milliseconds())

	// Clear repo cache
	s.storeDataMap = make(map[string]*storeData)

	// Force HTMX to refresh the page
	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(http.StatusOK)
}

func (s *Server) ValidateCatalog(ref string) (size int, err error) {
	rd, err := s.loadStoreData(ref)
	if err != nil {
		return 0, fmt.Errorf("validation failed for %q: %v", ref, err)
	}
	return rd.repo.Size(), nil
}

// GetRepository returns the repository for the default ref. It makes Server
// implement plugins.RepositoryProvider so the plugin scheduler can observe
// the live catalog across edit-session swaps.
func (s *Server) GetRepository() *repo.Repository {
	ref := s.source.DefaultRef()
	rd, err := s.loadStoreData(ref)
	if err != nil {
		log.Printf("GetRepository: failed to load default store data for ref %q: %v", ref, err)
		return nil
	}
	return rd.repo
}

// contextKey is the type used to store data in the request context.
type contextKey string

const (
	// ctxRef is the context key for the git reference (e.g., branch)
	// accessed by the current request.
	ctxRef contextKey = "ref"
	// ctxRefData is the context key for the reference data (repo, config, etc.)
	// accessed by the current request.
	ctxRefData contextKey = "refData"
)

func (s *Server) uiMux() *http.ServeMux {
	mux := http.NewServeMux()

	// Domains / Systems / Components / Resources / APIs pages
	mux.HandleFunc("GET /domains", func(w http.ResponseWriter, r *http.Request) {
		s.serveDomains(w, r)
	})
	mux.HandleFunc("GET /domains/{domainID...}", func(w http.ResponseWriter, r *http.Request) {
		domainID := r.PathValue("domainID")
		s.serveDomain(w, r, domainID)
	})
	mux.HandleFunc("GET /systems", func(w http.ResponseWriter, r *http.Request) {
		s.serveSystems(w, r)
	})
	mux.HandleFunc("GET /systems/{systemID...}", func(w http.ResponseWriter, r *http.Request) {
		systemID := r.PathValue("systemID")
		s.serveSystem(w, r, systemID)
	})
	mux.HandleFunc("GET /components", func(w http.ResponseWriter, r *http.Request) {
		s.serveComponents(w, r)
	})
	mux.HandleFunc("GET /components/{componentID...}", func(w http.ResponseWriter, r *http.Request) {
		componentID := r.PathValue("componentID")
		s.serveComponent(w, r, componentID)
	})
	mux.HandleFunc("GET /resources", func(w http.ResponseWriter, r *http.Request) {
		s.serveResources(w, r)
	})
	mux.HandleFunc("GET /resources/{resourceID...}", func(w http.ResponseWriter, r *http.Request) {
		resourceID := r.PathValue("resourceID")
		s.serveResource(w, r, resourceID)
	})
	mux.HandleFunc("GET /apis", func(w http.ResponseWriter, r *http.Request) {
		s.serveAPIs(w, r)
	})
	mux.HandleFunc("GET /apis/{apiID...}", func(w http.ResponseWriter, r *http.Request) {
		apiID := r.PathValue("apiID")
		s.serveAPI(w, r, apiID)
	})
	mux.HandleFunc("GET /groups", func(w http.ResponseWriter, r *http.Request) {
		s.serveGroups(w, r)
	})
	mux.HandleFunc("GET /groups/{groupID...}", func(w http.ResponseWriter, r *http.Request) {
		groupID := r.PathValue("groupID")
		s.serveGroup(w, r, groupID)
	})

	mux.HandleFunc("GET /documents", func(w http.ResponseWriter, r *http.Request) {
		s.serveDocuments(w, r, "")
	})
	mux.HandleFunc("GET /documents/{docID}", func(w http.ResponseWriter, r *http.Request) {
		docID := r.PathValue("docID")
		s.serveDocuments(w, r, docID)
	})
	mux.HandleFunc("GET /graph", func(w http.ResponseWriter, r *http.Request) {
		s.serveGraph(w, r)
	})

	mux.HandleFunc("GET /lint", func(w http.ResponseWriter, r *http.Request) {
		s.serveLintFindings(w, r)
	})
	mux.HandleFunc("GET /lint/kube-workloads", func(w http.ResponseWriter, r *http.Request) {
		s.serveKubeWorkloads(w, r)
	})
	mux.HandleFunc("GET /lint/bitbucket-results", func(w http.ResponseWriter, r *http.Request) {
		s.serveBitbucketResults(w, r)
	})
	mux.HandleFunc("GET /lint/prometheus-workloads", func(w http.ResponseWriter, r *http.Request) {
		s.servePrometheusWorkloads(w, r)
	})
	mux.HandleFunc("GET /lint/link-check", func(w http.ResponseWriter, r *http.Request) {
		s.serveLinkCheckResults(w, r)
	})

	mux.HandleFunc("POST /sessions", func(w http.ResponseWriter, r *http.Request) {
		s.createEditSession(w, r)
	})
	mux.HandleFunc("POST /sessions/push", func(w http.ResponseWriter, r *http.Request) {
		s.uploadEditSession(w, r)
	})
	mux.HandleFunc("DELETE /sessions", func(w http.ResponseWriter, r *http.Request) {
		s.discardEditSession(w, r)
	})

	// Generic entities URLs
	mux.HandleFunc("GET /entities", func(w http.ResponseWriter, r *http.Request) {
		s.serveEntities(w, r)
	})
	mux.HandleFunc("POST /entities", func(w http.ResponseWriter, r *http.Request) {
		s.createEntity(w, r)
	})
	mux.Handle("/entities/", http.StripPrefix("/entities/", http.HandlerFunc(s.dispatchEntityRequest)))

	return mux
}

// dispatchEntityRequest dispatches /entities/<ref>/<method> requests.
// The reason we don't do this directly via handler patterns is that <ref>
// may include a slash (e.g., "external/entity"), and path escaping "/" is
// brittle in the presence of middleware handlers and reverse proxies.
func (s *Server) dispatchEntityRequest(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path

	if strings.HasSuffix(path, "/edit") {
		entityRef := strings.TrimSuffix(path, "/edit")
		if r.Method == http.MethodPost {
			s.updateEntity(w, r, entityRef)
		} else {
			s.serveEntityEdit(w, r, entityRef)
		}
		return
	}

	if strings.HasSuffix(path, "/clone") {
		entityRef := strings.TrimSuffix(path, "/clone")
		s.serveEntityClone(w, r, entityRef)
		return
	}

	if strings.HasSuffix(path, "/delete") {
		entityRef := strings.TrimSuffix(path, "/delete")
		if r.Method == http.MethodPost {
			s.deleteEntity(w, r, entityRef)
		} else {
			s.serveEntityDelete(w, r, entityRef)
		}
		return
	}

	if strings.HasSuffix(path, "/source") {
		entityRef := strings.TrimSuffix(path, "/source")
		s.serveEntitySource(w, r, entityRef)
		return
	}

	if strings.HasSuffix(path, "/run-plugins") {
		entityRef := strings.TrimSuffix(path, "/run-plugins")
		if r.Method == http.MethodPost {
			s.runPlugins(w, r, entityRef)
		} else {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
		return
	}

	if strings.HasSuffix(path, "/comments") {
		entityRef := strings.TrimSuffix(path, "/comments")
		s.serveComments(w, r, entityRef)
		return
	}

	http.NotFound(w, r)
}

func (s *Server) getActiveComments(ref *catalog.Ref) ([]comments.Comment, error) {
	if !s.commentsEnabled() {
		return nil, nil
	}
	return s.commentsStore.GetOpenComments(ref.String())
}

func (s *Server) serveComments(w http.ResponseWriter, r *http.Request, entityRefStr string) {
	if !s.commentsEnabled() {
		http.Error(w, "Comments are disabled", http.StatusForbidden)
		return
	}
	ref, err := catalog.ParseRef(entityRefStr)
	if err != nil {
		http.Error(w, "Invalid entity reference", http.StatusBadRequest)
		return
	}

	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Failed to parse form", http.StatusBadRequest)
			return
		}

		// Check if this is a resolve request
		if id := r.FormValue("resolve"); id != "" {
			if err := s.commentsStore.ResolveComment(ref.String(), id); err != nil {
				http.Error(w, fmt.Sprintf("Failed to resolve comment: %v", err), http.StatusInternalServerError)
				return
			}
			log.Printf("Comment %s resolved for %s", id, ref.String())
			// Fall through to render updated snippet
		} else {
			text := r.FormValue("text")
			author := r.FormValue("author")
			if text == "" {
				http.Error(w, "Comment text cannot be empty", http.StatusBadRequest)
				return
			}
			if len(text) > comments.MaxTextLength {
				http.Error(w, fmt.Sprintf("Comment text too long (max %d characters)", comments.MaxTextLength), http.StatusBadRequest)
				return
			}
			if len(author) > comments.MaxAuthorLength {
				http.Error(w, fmt.Sprintf("Author name too long (max %d characters)", comments.MaxAuthorLength), http.StatusBadRequest)
				return
			}
			if author == "" {
				author = "Anonymous"
			}

			// Generate a simple unique ID
			id := fmt.Sprintf("%d-%d", time.Now().UnixNano(), r.Context().Value(ctxRefData).(*storeData).repo.Size())

			comment := comments.Comment{
				ID:        id,
				Author:    author,
				Text:      text,
				CreatedAt: time.Now(),
			}

			if err := s.commentsStore.AddComment(ref.String(), comment); err != nil {
				http.Error(w, fmt.Sprintf("Failed to add comment: %v", err), http.StatusInternalServerError)
				return
			}
			log.Printf("Comment added to %s by %s", ref.String(), author)
			// Fall through to render updated snippet
		}
	}

	activeComments, err := s.getActiveComments(ref)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to get comments: %v", err), http.StatusInternalServerError)
		return
	}

	s.serveHTMLPage(w, r, "comments.html", map[string]any{
		"Comments": activeComments,
		"Entity":   ref,
	})
}

// handleRefDispatch expects to handle a /ui/ref/<git-ref>/-/<rest> URL path,
// injects <git-ref> into the request context under the ctxRef key, and
// delegates to next with the request path updated to /<rest>.
func (s *Server) handleRefDispatch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Expect incoming: /ui/ref/feature/my-branch/-/domains/123
		if !strings.HasPrefix(r.URL.Path, "/ui/ref/") {
			log.Fatalf("Called handleRefDispatch with wrong prefix: %s", r.URL.Path)
		}

		rest := strings.TrimPrefix(r.URL.Path, "/ui/ref/")

		// Split at /-/ delimiter that terminates the git branch/tag path segment.
		ref, targetPath, found := strings.Cut(rest, "/-/")

		if !found {
			http.NotFound(w, r)
			return
		}

		// Update URL.Path so the child handler considers the targetPath as the root.
		// Ensure it starts with "/".
		r.URL.Path = "/" + strings.TrimPrefix(targetPath, "/")

		// Inject ref into Context and dispatch to child handler.
		ctx := context.WithValue(r.Context(), ctxRef, ref)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// handleRefDataDispatch injects the relevant information for ref into the request context
// and delegates to the given next handler.
func (s *Server) handleRefDataDispatch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ref := s.getRef(r)
		// Retrieve data for ref.
		rd, err := s.loadStoreData(ref)
		if errors.Is(err, store.ErrNoSuchRef) {
			if r.Header.Get("HX-Request") == "" {
				// Not an HTMX request => redirect to home page
				// This can happen when users click on old links to no longer existing branches
				// or if their branch just got deleted, e.g. b/c they clicked on Refresh.
				http.Redirect(w, r, "/", http.StatusTemporaryRedirect)
				return
			}

			http.NotFound(w, r)
			return
		} else if err != nil {
			// Show detailed error in response to user as well: most likely, they selected
			// a branch whose catalog cannot be parsed.
			msg := fmt.Sprintf("Failed to get store for ref %q: %v", ref, err)
			log.Println(msg)
			http.Error(w, msg, http.StatusInternalServerError)
			return
		}

		// Inject refData into Context and dispatch to child handler.
		ctx := context.WithValue(r.Context(), ctxRefData, rd)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// A handler that adds the Cache-Control header.
func cacheControlHandler(cacheControl string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", cacheControl)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) setSchedulerPaused(w http.ResponseWriter, paused bool) {
	if s.schedulerControl == nil {
		http.Error(w, "scheduler not configured", http.StatusServiceUnavailable)
		return
	}
	if paused {
		s.schedulerControl.Pause()
	} else {
		s.schedulerControl.Resume()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	refs := make([]string, 0, len(s.storeDataMap))
	for k := range s.storeDataMap {
		refs = append(refs, k)
	}
	slices.Sort(refs)

	var registeredPlugins []string
	if s.pluginRegistry != nil {
		registeredPlugins = s.pluginRegistry.Plugins()
		slices.Sort(registeredPlugins)
	}

	status := map[string]any{
		"options":           s.opts,
		"cachedRefs":        refs,
		"storeSourceType":   fmt.Sprintf("%T", s.source),
		"started":           s.started,
		"registeredPlugins": registeredPlugins,
	}

	if s.statusReader != nil {
		snapshot := s.statusReader.Snapshot()
		if len(snapshot) > 0 {
			status["components"] = snapshot
		}
	}

	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(status); err != nil {
		log.Printf("Failed to encode status as JSON: %v", err)
		http.Error(w, "JSON marshalling error", http.StatusInternalServerError)
	}
}

func (s *Server) routes() *http.ServeMux {
	root := http.NewServeMux()

	// UI part: everything under /ui
	uiMux := s.uiMux()
	root.Handle("/ui/", http.StripPrefix("/ui", s.handleRefDataDispatch(uiMux)))
	root.Handle("/ui/ref/", s.handleRefDispatch(s.handleRefDataDispatch(uiMux)))

	// JSON API to query/modify entities.
	// For now, only works on "plain" URLs, not /ref/<git-branch ones.
	root.Handle("GET /catalog/entities", s.handleRefDataDispatch(http.HandlerFunc(s.serveEntitiesJSON)))

	root.Handle("POST /catalog/entities/{entityRef}/observations/{key}", s.handleRefDataDispatch(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			entityRef := r.PathValue("entityRef")
			key := r.PathValue("key")
			s.updateObservation(w, r, entityRef, key)
		})))
	root.Handle("DELETE /catalog/entities/{entityRef}/observations/{key}", s.handleRefDataDispatch(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			entityRef := r.PathValue("entityRef")
			key := r.PathValue("key")
			s.deleteObservation(w, r, entityRef, key)
		})))
	// Administratively remove observations by key or key prefix from every
	// entity that carries them.
	root.Handle("DELETE /catalog/observations", s.handleRefDataDispatch(
		http.HandlerFunc(s.deleteObservationsBulk)))
	// Lets external tools push observed (machine-detected) endpoints for a
	// source entity. The source entity is named in the request body.
	root.Handle("POST /catalog/observed-endpoints", s.handleRefDataDispatch(
		http.HandlerFunc(s.updateObservedEndpoints)))
	// Administratively remove all endpoints reported by a single tool
	// ("swcat-endpoints/<detectedBy>") across every entity that carries them.
	root.Handle("DELETE /catalog/observed-endpoints/{detectedBy}", s.handleRefDataDispatch(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.deleteObservedEndpoints(w, r, r.PathValue("detectedBy"))
		})))

	// Lint findings, plus the catalog-wide scans a request asks for. A POST
	// because the scans it can trigger reach out to external systems, and the
	// Bitbucket one may refresh a server-side cache.
	root.Handle("POST /catalog/findings", s.handleRefDataDispatch(http.HandlerFunc(s.serveFindings)))

	root.Handle("GET /catalog/autocomplete", s.handleRefDataDispatch(http.HandlerFunc(s.serveAutocomplete)))

	root.HandleFunc("POST /catalog/reload", s.reloadCatalog)

	root.HandleFunc("POST /plugins/scheduler/pause", func(w http.ResponseWriter, r *http.Request) {
		s.setSchedulerPaused(w, true)
	})
	root.HandleFunc("POST /plugins/scheduler/resume", func(w http.ResponseWriter, r *http.Request) {
		s.setSchedulerPaused(w, false)
	})

	// Health check. Useful for cloud deployments.
	root.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, "OK")
	})

	// Status page. Useful for inspecting hosted server instances.
	root.Handle("/status", http.HandlerFunc(s.handleStatus))

	// Static resources (JavaScript, CSS, etc.)
	if s.opts.BaseDir == "" {
		root.Handle("GET /static/",
			cacheControlHandler("public, max-age=31536000, immutable", http.FileServer(http.FS(swcat.Files))))
	} else {
		staticFS := http.Dir(path.Join(s.opts.BaseDir, "static"))
		root.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(staticFS)))
	}

	// Raw document assets server.
	if s.opts.DocumentsDir != "" {
		fs := http.FileServer(http.Dir(s.opts.DocumentsDir))
		root.Handle("GET /documents/raw/",
			cacheControlHandler("no-cache", http.StripPrefix("/documents/raw/", fs)))
	}

	// Default route (all other paths): redirect to the UI home page
	root.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "", http.StatusBadRequest)
			return
		}
		if r.Header.Get("Hx-Request") != "" {
			// Do not redirect htmx requests, those should only request valid paths.
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/" || r.URL.Path == "/ui" {
			// Redirect GET to the UI home page.
			http.Redirect(w, r, "/ui/components", http.StatusTemporaryRedirect)
			return
		}
		http.NotFound(w, r)
	})

	return root
}

// Serve starts the HTTP server on s.opts.Addr using the wrapped handler.
func (s *Server) Serve() error {
	handler := s.Handler()
	log.Printf("Go server listening on http://%s", s.opts.Addr)
	return http.ListenAndServe(s.opts.Addr, handler)
}

func (s *Server) Handler() http.Handler {
	return s.withRequestLogging(s.withCORS(s.routes()))
}
