// Package catalog defines the model classes that form the software catalog.
// See the api package for the types that are mashalled to / unmarshalled from YAML.
package catalog

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dnswlt/swcat/internal/api"
)

const (
	// The name of the (implicit) default namespace.
	// In swcat, entity references typically omit the default namespace
	// even in fully qualified form (e.g., resource:my-resource).
	DefaultNamespace = api.DefaultNamespace
	// The key used to store the version in labelled entity references (LabelRef)
	// when using the shorthand notation (e.g., 'my-api @v2')
	VersionAttrKey = api.VersionAttrKey
)

// Kind is the canonical entity kind label (e.g. "Component"), as used in the
// YAML "kind:" field and returned by Entity.GetKind. The lowercase form used in
// entity reference strings is obtained via Kind.RefKind.
type Kind string

const (
	KindDomain    Kind = api.KindDomain
	KindSystem    Kind = api.KindSystem
	KindComponent Kind = api.KindComponent
	KindResource  Kind = api.KindResource
	KindAPI       Kind = api.KindAPI
	KindGroup     Kind = api.KindGroup
)

// RefKind returns the lowercase kind used in entity reference strings
// (e.g. "component"). It is the form emitted by Ref.String.
func (k Kind) RefKind() string {
	return api.RefKindOf(string(k))
}

// Values of AnnotInternalView.
const (
	// The entity is left out of the internal view, together with its edges.
	InternalViewHidden = "hidden"
	// The entity is drawn, but none of its edges are.
	InternalViewNoEdges = "no-edges"
)

// Well-known annotation, label and status observation names with defined interpretations.
const (
	AnnotSterotype = "swcat/stereotype"
	AnnotFillColor = "swcat/fillcolor"
	// Annotation saying how the internal view of the entity's system (or, for a
	// system, of its domain) draws the entity: InternalViewHidden or
	// InternalViewNoEdges. Not inherited.
	AnnotInternalView = "swcat/internal-view"
	// Annotation holding the kubernetes workload name of an entity.
	AnnotKubeName = "app.kubernetes.io/name"
	// Annotation in which to find the Docker image name for an entity.
	AnnotDockerImage = "docker.com/image"
	// Annotation in which to find the Maven (GAV) coordinates for an entity.
	AnnotMavenCoords = "maven.apache.org/coords"
	// Annotation in which to find the Maven groupId for an entity.
	// This one is typically defined at the System level and inherited for its child entities.
	AnnotMavenGroupID = "maven.apache.org/groupId"
)

// Ref references another catalog entity. The json tags keep its encoding/json
// form consistent with the protojson ref encoding used across the API
// (lowerCamel "kind"/"namespace"/"name"): a Ref is serialized with encoding/json
// when it is embedded in a status observation value (e.g. the target of an
// observed dependency), so without these tags it would round-trip as the
// Go-default "Kind"/"Namespace"/"Name", clashing with how refs appear elsewhere.
type Ref struct {
	Kind      Kind   `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}

type LabelRef struct {
	Ref   *Ref
	Label string
	Attrs map[string]string
}

// Version represents <major>.<minor>.<patch> versions with optional suffixes.
type Version struct {
	RawVersion string // The unparsed full version string, e.g. "v1.2.3"
	Major      int
	Minor      int
	Patch      int
	Suffix     string // An arbitrary suffix following the last version number, e.g. "alpha"
}

// Entity is the interface implemented by all entity kinds (Component, System, etc.).
type Entity interface {
	GetKind() Kind
	GetMetadata() *Metadata
	// Returns the fully qualified entity reference.
	GetRef() *Ref
	// Returns the namespace qualified name, e.g. "ns1/foo". The default namespace
	// is omitted, i.e. an entity "default/foo" is returned as "foo".
	GetQName() string
	// Returns the spec.owner of the entity, if one exists and is set.
	GetOwner() *Ref
	// Returns the spec.type of the entity, if one exists and is set.
	GetType() string
	// Returns the parent entity that contains this entity (e.g. System of a Component).
	// Returns nil if the entity has no parent
	GetParent() *Ref

	// GetSourceInfo returns internal bookkeeping data, e.g. for error logging
	// and reconstructing YAML files (retaining the exact structure including comments).
	GetSourceInfo() *api.SourceInfo
	SetSourceInfo(si *api.SourceInfo)

	// GetStatus returns a snapshot of the entity's runtime status, or nil
	// if the entity kind carries no Status or none has been set yet.
	GetStatus() *Status

	// Reset creates a shallow copy of the entity with computed values (inv. relations) removed.
	Reset() Entity
}

// SystemPart is the interface implemented by all entity kinds that appear as parts
// of a System entity (Components, Resources, APIs, Systems).
type SystemPart interface {
	Entity
	// Returns the entity reference of the System that this entity is a part of.
	GetSystem() *Ref
}

type DomainPart interface {
	Entity
	GetDomain() *Ref
}

// Metadata

// LinkGroupInfo is a swcat extension for rendering grouped multi-environment links.
// A nil value means the link is standalone and rendered as a plain link.
type LinkGroupInfo struct {
	Group string // shared display title for the group, e.g. "Monitoring"
	Label string // per-link label within the group, e.g. "dev", "prod"
}

type Link struct {
	// A url in a standard uri format.
	// [required]
	URL string
	// A user friendly display name for the link.
	// [optional]
	Title string
	// A key representing a visual icon to be displayed in the UI.
	// [optional]
	Icon string
	// An optional value to categorize links into specific groups.
	// [optional]
	Type string

	// Whether the link was auto-generated. False for user-provided links.
	IsGenerated bool
	// GroupInfo is set for auto-generated multi-environment links. Non-nil links
	// with the same GroupInfo.Group are rendered together in the UI.
	GroupInfo *LinkGroupInfo
}

type Metadata struct {
	// The name of the entity. Must be unique within the catalog at any given point in time, for any given namespace + kind pair.
	// [required]
	Name string
	// The namespace that the entity belongs to. If empty, the entity is assume to live in the default namespace.
	// [optional]
	Namespace string
	// A display name of the entity, to be presented in user interfaces instead of the name property, when available.
	// [optional]
	Title string
	// A short (typically relatively few words, on one line) description of the entity.
	// [optional]
	Description string
	// Key/value pairs of identifying information attached to the entity.
	// [optional]
	Labels map[string]string
	// Key/value pairs of non-identifying auxiliary information attached to the entity.
	// Mostly used by plugins to store additional information about the entity.
	// [optional]
	Annotations map[string]string
	// A list of single-valued strings, to for example classify catalog entities in various ways.
	// [optional]
	Tags []string
	// A list of external hyperlinks related to the entity.
	// [optional]
	Links []*Link
}

// Domain

type domainInvRel struct {
	systems []*Ref
}

type DomainSpec struct {
	// An entity reference to the owner of the domain.
	// [required]
	Owner *Ref
	// An entity reference to another domain of which the domain is a part.
	// [optional]
	SubdomainOf *Ref
	// The type of domain. There is currently no enforced set of values for this field,
	// so it is left up to the adopting organization to choose a nomenclature that matches
	// their catalog hierarchy.
	// [optional]
	Type string

	// These fields are not part of the Backstage API.
	// They are populated on demand to make "reverse navigation" easier.
	inv domainInvRel
}

type Domain struct {
	Metadata *Metadata
	Spec     *DomainSpec
	// An optional status containing "live" information about the entity.
	// The status is not persisted in the repository, but updated at runtime, e.g. by plugins.
	status atomic.Pointer[Status]

	sourceInfo *api.SourceInfo
}

// System

type systemInvRel struct {
	components []*Ref
	apis       []*Ref
	resources  []*Ref
}

type SystemSpec struct {
	// An entity reference to the owner of the system.
	// [required]
	Owner *Ref
	// An entity reference to the domain that the system belongs to.
	// An optional field in the backstage.io schema, but we require it:
	// a catalog whose systems have no domain fails validation.
	// [required]
	Domain *Ref
	// The type of system. There is currently no enforced set of values for this field,
	// so it is left up to the adopting organization to choose a nomenclature that matches
	// their catalog hierarchy.
	// [optional]
	Type string

	// These fields are not part of the Backstage API.
	// They are populated on demand to make "reverse navigation" easier.
	inv systemInvRel
}

type System struct {
	Metadata *Metadata
	Spec     *SystemSpec
	// An optional status containing "live" information about the entity.
	// The status is not persisted in the repository, but updated at runtime, e.g. by plugins.
	status atomic.Pointer[Status]

	sourceInfo *api.SourceInfo
}

// Component

type componentInvRel struct {
	dependents    []*LabelRef
	subcomponents []*Ref
	domain        *Ref
}

type ComponentSpec struct {
	// The type of component.
	// Should ideally be one of a few well-known values that are used consistently.
	// For example, ["service", "batch"].
	// [required]
	Type string
	// The lifecycle state of the component.
	// Should ideally be one of a few well-known values that are used consistently.
	// For example, ["production", "test", "dev", "experimental"].
	// [required]
	Lifecycle string
	// An entity reference to the owner of the component.
	// [required]
	Owner *Ref
	// An entity reference to the system that the component belongs to.
	// [required]
	System *Ref
	// An entity reference to another component of which the component is a part.
	// [optional]
	SubcomponentOf *Ref
	// An array of entity references to the APIs that are provided by the component.
	// [optional]
	ProvidesAPIs []*LabelRef
	// An array of entity references to the APIs that are consumed by the component.
	// [optional]
	ConsumesAPIs []*LabelRef
	// An array of references to other entities that the component depends on to function.
	// [optional]
	DependsOn []*LabelRef

	// These fields are not part of the Backstage API.
	// They are populated on demand to make "reverse navigation" easier.
	inv componentInvRel
}

type Component struct {
	Metadata *Metadata
	Spec     *ComponentSpec
	// An optional status containing "live" information about the entity.
	// The status is not persisted in the repository, but updated at runtime, e.g. by plugins.
	status atomic.Pointer[Status]

	sourceInfo *api.SourceInfo
}

// Resource

type resourceInvRel struct {
	dependents []*LabelRef
	domain     *Ref
}

type ResourceSpec struct {
	// The type of resource.
	// [required]
	Type string
	// An entity reference to the owner of the resource.
	// [required]
	Owner *Ref
	// An array of references to other entities that the resource depends on to function.
	// [optional]
	DependsOn []*LabelRef
	// An entity reference to the system that the resource belongs to.
	// [required]
	System *Ref

	// These fields are not part of the Backstage API.
	// They are populated on demand to make "(reverse) navigation" easier.
	inv resourceInvRel
}

type Resource struct {
	Metadata *Metadata
	Spec     *ResourceSpec
	// An optional status containing "live" information about the entity.
	// The status is not persisted in the repository, but updated at runtime, e.g. by plugins.
	status atomic.Pointer[Status]

	sourceInfo *api.SourceInfo
}

// API
type apiInvRel struct {
	providers []*LabelRef
	consumers []*LabelRef
	domain    *Ref
}

type APISpecVersion struct {
	// A version of the API, e.g. "v1" or "1.2.3".
	// [required]
	Version Version
	// The lifecycle state of the API in this particular version.
	// [required]
	Lifecycle string
}

type APISpec struct {
	// The type of the API definition.
	// [required]
	Type string
	// The lifecycle state of the API.
	// [required]
	Lifecycle string
	// An entity reference to the owner of the API.
	// [required]
	Owner *Ref
	// An entity reference to the system that the API belongs to.
	// [required]
	System *Ref
	// The definition of the API, based on the format defined by the type.
	// A required field in the backstage.io schema, but we leave it as optional.
	// [optional]
	Definition string
	// A list of versions in which this API currently exists.
	// Consumers and providers can specify the version in entity references.
	// [optional]
	Versions []*APISpecVersion

	// These fields are not part of the Backstage API.
	// They are populated on demand to make "reverse navigation" easier.
	inv apiInvRel
}

type API struct {
	Metadata *Metadata
	Spec     *APISpec
	// An optional status containing "live" information about the entity.
	// The status is not persisted in the repository, but updated at runtime, e.g. by plugins.
	status atomic.Pointer[Status]

	sourceInfo *api.SourceInfo
}

// Group

type GroupSpecProfile struct {
	// A simple display name to present to users. Should always be set.
	DisplayName string
	// An email where the group can be reached.
	Email string
	// Optional URL of an image that represents this entity.
	Picture string
}

type GroupSpec struct {
	// The type of group. There is currently no enforced set of values for this field,
	// so it is left up to the adopting organization to choose a nomenclature that matches their org hierarchy.
	// [required]
	Type string
	// Optional profile information about the group, mainly for display purposes.
	// [optional]
	Profile *GroupSpecProfile
	// The immediate parent group in the hierarchy, if any.
	// [optional]
	Parent *Ref
	// The immediate child groups of this group in the hierarchy (whose parent field points to this group).
	// In the backstage.io schema the list must be present, but may be empty if there are no child groups.
	// [optional]
	Children []*Ref
	// The users that are members of this group. The entries of this array are uninterpreted strings.
	// [optional]
	Members []string
}

type Group struct {
	Metadata *Metadata
	Spec     *GroupSpec

	sourceInfo *api.SourceInfo
}

type Status struct {
	// A map from observation name, which follows the naming conventions
	// for annotations, to status observations.
	Observations map[string]Observation
}

type Observation struct {
	Value     json.RawMessage // immutable
	Producer  string          // which plugin wrote this
	UpdatedAt time.Time
	Version   string            // Optional: the entity version at which this observation was made.
	Meta      map[string]string // Optional: more metadata (to display in custom content)
}

// Clone returns a deep copy of this Status.
// Used for Copy-on-Write status updates in entities.
// Assumes that Observation.Value is immutable, so makes shallow copies of those.
// A nil receiver yields an empty Status.
func (s *Status) Clone() *Status {
	if s == nil {
		return &Status{}
	}
	return &Status{
		Observations: maps.Clone(s.Observations),
	}
}

// updateStatus atomically updates the status behind p using copy-on-write.
// The mutate function receives a fresh clone of the current status and may
// freely write to it. It may be called more than once if a concurrent update
// is detected, so it must be free of side effects.
func updateStatus(p *atomic.Pointer[Status], mutate func(*Status)) {
	for {
		old := p.Load()
		next := old.Clone()
		mutate(next)
		if p.CompareAndSwap(old, next) {
			return
		}
	}
}

// entityStatusPtr returns the atomic.Pointer[Status] of e, or nil if
// the entity kind does not carry a mutable Status.
func entityStatusPtr(e Entity) *atomic.Pointer[Status] {
	switch x := e.(type) {
	case *Domain:
		return &x.status
	case *System:
		return &x.status
	case *Component:
		return &x.status
	case *Resource:
		return &x.status
	case *API:
		return &x.status
	}
	return nil
}

// HasStatus reports whether e's kind can hold status observations.
// Groups cannot.
func HasStatus(e Entity) bool {
	return entityStatusPtr(e) != nil
}

// CopyStatus sets the status of e to a copy of s.
func CopyStatus(e Entity, s *Status) {
	p := entityStatusPtr(e)
	if p == nil {
		return
	}

	var sNew *Status
	if s != nil {
		sNew = s.Clone()
	}
	p.Store(sNew)
}

// MergeObservations atomically merges obs into e's Status.Observations.
// Returns false if e's kind has no Status field.
func MergeObservations(e Entity, obs map[string]Observation) bool {
	p := entityStatusPtr(e)
	if p == nil {
		return false
	}
	if len(obs) == 0 {
		return true
	}
	updateStatus(p, func(s *Status) {
		if s.Observations == nil {
			s.Observations = make(map[string]Observation, len(obs))
		}
		maps.Copy(s.Observations, obs)
	})
	return true
}

// DeleteObservations atomically removes the given keys from e's Status.Observations.
// Returns false if e's kind has no Status field.
func DeleteObservations(e Entity, keys []string) bool {
	p := entityStatusPtr(e)
	if p == nil {
		return false
	}
	if len(keys) == 0 {
		return true
	}
	updateStatus(p, func(s *Status) {
		for _, k := range keys {
			delete(s.Observations, k)
		}
	})
	return true
}

// ReplaceObservations atomically replaces e's Status.Observations with obs.
// A nil or empty obs clears all observations.
// Returns false if e's kind has no Status field.
func ReplaceObservations(e Entity, obs map[string]Observation) bool {
	p := entityStatusPtr(e)
	if p == nil {
		return false
	}
	updateStatus(p, func(s *Status) {
		s.Observations = maps.Clone(obs)
	})
	return true
}

// Interface implementations and helpers.
func (m *Metadata) QName() string {
	if m.Namespace != "" && m.Namespace != DefaultNamespace {
		return m.Namespace + "/" + m.Name
	}
	return m.Name
}

func (e *Ref) QName() string {
	if e.Namespace != "" && e.Namespace != DefaultNamespace {
		return e.Namespace + "/" + e.Name
	}
	return e.Name
}

func (e *Ref) Equal(other *Ref) bool {
	if e == nil {
		return other == nil
	}
	if other == nil {
		return false
	}
	return e.Kind == other.Kind && e.Namespace == other.Namespace && e.Name == other.Name
}

// String returns the fully-qualified entity reference of e.
func (e *Ref) String() string {
	var sb strings.Builder
	if e.Kind != "" {
		sb.WriteString(e.Kind.RefKind() + ":")
	}
	if e.Namespace != "" && e.Namespace != DefaultNamespace {
		sb.WriteString(e.Namespace + "/")
	}
	sb.WriteString(e.Name)
	return sb.String()
}

func (e *LabelRef) QName() string {
	return e.Ref.QName()
}

func (e *LabelRef) Equal(other *LabelRef) bool {
	if e == nil {
		return other == nil
	}
	if other == nil {
		return false
	}
	return e.Ref.Equal(other.Ref) && e.Label == other.Label
}

func (e *LabelRef) String() string {
	refStr := e.Ref.String()
	if e.Label == "" {
		return refStr
	}
	return refStr + ` "` + e.Label + `"`
}

func (e *LabelRef) GetAttr(key string) (string, bool) {
	if e.Attrs == nil {
		return "", false
	}
	val, ok := e.Attrs[key]
	return val, ok
}

func newRef(kind Kind, meta *Metadata) *Ref {
	namespace := meta.Namespace
	if namespace == "" {
		namespace = DefaultNamespace
	}
	return &Ref{
		Kind:      kind,
		Namespace: namespace,
		Name:      meta.Name,
	}
}

// Compare compares two Refs lexicographically by (namespace, name, kind).
// The default namespace comes first.
func (r *Ref) Compare(s *Ref) int {
	// namespace
	rDef := r.Namespace == DefaultNamespace
	sDef := s.Namespace == DefaultNamespace
	if rDef != sDef {
		if rDef {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(r.Namespace, s.Namespace); c != 0 {
		return c
	}
	// name
	if c := cmp.Compare(r.Name, s.Name); c != 0 {
		return c
	}
	// kind
	return cmp.Compare(r.Kind, s.Kind)
}

func (r *LabelRef) Compare(s *LabelRef) int {
	if c := r.Ref.Compare(s.Ref); c != 0 {
		return c
	}
	return cmp.Compare(r.Label, s.Label)
}

// CompareEntityByRef compares two entities lexicographically by (namespace, name, kind).
func CompareEntityByRef(a, b Entity) int {
	return a.GetRef().Compare(b.GetRef())
}

func (v Version) String() string {
	return v.RawVersion
}

func (c *Component) GetKind() Kind          { return KindComponent }
func (c *Component) GetMetadata() *Metadata { return c.Metadata }
func (c *Component) GetRef() *Ref           { return newRef(KindComponent, c.Metadata) }
func (c *Component) GetQName() string       { return c.Metadata.QName() }
func (c *Component) GetType() string        { return c.Spec.Type }
func (c *Component) GetOwner() *Ref         { return c.Spec.Owner }
func (c *Component) GetLifecycle() string   { return c.Spec.Lifecycle }
func (c *Component) GetSystem() *Ref        { return c.Spec.System }
func (c *Component) GetDomain() *Ref        { return c.Spec.inv.domain }
func (c *Component) SetDomain(d *Ref)       { c.Spec.inv.domain = d }
func (c *Component) GetParent() *Ref {
	if c.Spec.SubcomponentOf != nil {
		return c.Spec.SubcomponentOf
	}
	return c.Spec.System
}

func (c *Component) GetDependents() []*LabelRef { return c.Spec.inv.dependents }
func (c *Component) AddDependent(d *LabelRef) {
	c.Spec.inv.dependents = append(c.Spec.inv.dependents, d)
}
func (c *Component) GetSubcomponents() []*Ref { return c.Spec.inv.subcomponents }
func (c *Component) AddSubcomponent(sub *Ref) {
	c.Spec.inv.subcomponents = append(c.Spec.inv.subcomponents, sub)
}
func (c *Component) GetSourceInfo() *api.SourceInfo   { return c.sourceInfo }
func (c *Component) SetSourceInfo(si *api.SourceInfo) { c.sourceInfo = si }
func (c *Component) GetStatus() *Status               { return c.status.Load() }
func (c *Component) Reset() Entity {
	cpy, err := cloneEntityFromAPI[*api.Component](c)
	if err != nil {
		panic(fmt.Sprintf("Reset(): %v", err))
	}
	return cpy
}

func compareRef(a, b *Ref) int {
	return a.Compare(b)
}
func compareLabelRef(a, b *LabelRef) int {
	return a.Compare(b)
}

func (c *Component) SortRefs() {
	slices.SortFunc(c.Spec.ConsumesAPIs, compareLabelRef)
	slices.SortFunc(c.Spec.ProvidesAPIs, compareLabelRef)
	slices.SortFunc(c.Spec.DependsOn, compareLabelRef)
	slices.SortFunc(c.Spec.inv.dependents, compareLabelRef)
	slices.SortFunc(c.Spec.inv.subcomponents, compareRef)
}

func (s *System) GetKind() Kind                    { return KindSystem }
func (s *System) GetMetadata() *Metadata           { return s.Metadata }
func (s *System) GetRef() *Ref                     { return newRef(KindSystem, s.Metadata) }
func (s *System) GetQName() string                 { return s.Metadata.QName() }
func (s *System) GetType() string                  { return s.Spec.Type }
func (s *System) GetOwner() *Ref                   { return s.Spec.Owner }
func (s *System) GetComponents() []*Ref            { return s.Spec.inv.components }
func (s *System) GetAPIs() []*Ref                  { return s.Spec.inv.apis }
func (s *System) GetResources() []*Ref             { return s.Spec.inv.resources }
func (s *System) GetSystem() *Ref                  { return s.GetRef() }
func (s *System) GetDomain() *Ref                  { return s.Spec.Domain }
func (s *System) SetDomain(d *Ref)                 { s.Spec.Domain = d }
func (c *System) GetParent() *Ref                  { return c.Spec.Domain }
func (s *System) AddAPI(a *Ref)                    { s.Spec.inv.apis = append(s.Spec.inv.apis, a) }
func (s *System) AddComponent(c *Ref)              { s.Spec.inv.components = append(s.Spec.inv.components, c) }
func (s *System) AddResource(r *Ref)               { s.Spec.inv.resources = append(s.Spec.inv.resources, r) }
func (s *System) GetSourceInfo() *api.SourceInfo   { return s.sourceInfo }
func (s *System) SetSourceInfo(si *api.SourceInfo) { s.sourceInfo = si }
func (s *System) GetStatus() *Status               { return s.status.Load() }
func (s *System) Reset() Entity {
	cpy, err := cloneEntityFromAPI[*api.System](s)
	if err != nil {
		panic(fmt.Sprintf("Reset(): %v", err))
	}
	return cpy
}
func (s *System) SortRefs() {
	slices.SortFunc(s.Spec.inv.apis, compareRef)
	slices.SortFunc(s.Spec.inv.components, compareRef)
	slices.SortFunc(s.Spec.inv.resources, compareRef)
}

func (d *Domain) GetKind() Kind                    { return KindDomain }
func (d *Domain) GetMetadata() *Metadata           { return d.Metadata }
func (d *Domain) GetRef() *Ref                     { return newRef(KindDomain, d.Metadata) }
func (d *Domain) GetQName() string                 { return d.Metadata.QName() }
func (d *Domain) GetType() string                  { return d.Spec.Type }
func (d *Domain) GetOwner() *Ref                   { return d.Spec.Owner }
func (d *Domain) GetParent() *Ref                  { return d.Spec.SubdomainOf }
func (d *Domain) GetDomain() *Ref                  { return d.GetRef() }
func (d *Domain) GetSystems() []*Ref               { return d.Spec.inv.systems }
func (d *Domain) AddSystem(s *Ref)                 { d.Spec.inv.systems = append(d.Spec.inv.systems, s) }
func (d *Domain) GetSourceInfo() *api.SourceInfo   { return d.sourceInfo }
func (d *Domain) SetSourceInfo(si *api.SourceInfo) { d.sourceInfo = si }
func (d *Domain) GetStatus() *Status               { return d.status.Load() }
func (d *Domain) Reset() Entity {
	cpy, err := cloneEntityFromAPI[*api.Domain](d)
	if err != nil {
		panic(fmt.Sprintf("Reset(): %v", err))
	}
	return cpy
}
func (d *Domain) SortRefs() {
	slices.SortFunc(d.Spec.inv.systems, compareRef)
}

func (a *API) GetKind() Kind                    { return KindAPI }
func (a *API) GetMetadata() *Metadata           { return a.Metadata }
func (a *API) GetRef() *Ref                     { return newRef(KindAPI, a.Metadata) }
func (a *API) GetQName() string                 { return a.Metadata.QName() }
func (a *API) GetType() string                  { return a.Spec.Type }
func (a *API) GetLifecycle() string             { return a.Spec.Lifecycle }
func (a *API) GetOwner() *Ref                   { return a.Spec.Owner }
func (a *API) GetProviders() []*LabelRef        { return a.Spec.inv.providers }
func (a *API) GetConsumers() []*LabelRef        { return a.Spec.inv.consumers }
func (a *API) GetSystem() *Ref                  { return a.Spec.System }
func (a *API) GetDomain() *Ref                  { return a.Spec.inv.domain }
func (a *API) SetDomain(d *Ref)                 { a.Spec.inv.domain = d }
func (a *API) GetParent() *Ref                  { return a.Spec.System }
func (a *API) AddProvider(p *LabelRef)          { a.Spec.inv.providers = append(a.Spec.inv.providers, p) }
func (a *API) AddConsumer(c *LabelRef)          { a.Spec.inv.consumers = append(a.Spec.inv.consumers, c) }
func (a *API) GetSourceInfo() *api.SourceInfo   { return a.sourceInfo }
func (a *API) SetSourceInfo(si *api.SourceInfo) { a.sourceInfo = si }
func (a *API) GetStatus() *Status               { return a.status.Load() }
func (a *API) Reset() Entity {
	cpy, err := cloneEntityFromAPI[*api.API](a)
	if err != nil {
		panic(fmt.Sprintf("Reset(): %v", err))
	}
	return cpy
}
func (a *API) SortRefs() {
	slices.SortFunc(a.Spec.inv.consumers, compareLabelRef)
	slices.SortFunc(a.Spec.inv.providers, compareLabelRef)
}

func (r *Resource) GetKind() Kind              { return KindResource }
func (r *Resource) GetMetadata() *Metadata     { return r.Metadata }
func (r *Resource) GetRef() *Ref               { return newRef(KindResource, r.Metadata) }
func (r *Resource) GetQName() string           { return r.Metadata.QName() }
func (r *Resource) GetType() string            { return r.Spec.Type }
func (r *Resource) GetOwner() *Ref             { return r.Spec.Owner }
func (r *Resource) GetDependents() []*LabelRef { return r.Spec.inv.dependents }
func (r *Resource) GetSystem() *Ref            { return r.Spec.System }
func (r *Resource) GetDomain() *Ref            { return r.Spec.inv.domain }
func (r *Resource) SetDomain(d *Ref)           { r.Spec.inv.domain = d }
func (r *Resource) GetParent() *Ref            { return r.Spec.System }
func (r *Resource) AddDependent(d *LabelRef) {
	r.Spec.inv.dependents = append(r.Spec.inv.dependents, d)
}
func (r *Resource) GetSourceInfo() *api.SourceInfo   { return r.sourceInfo }
func (r *Resource) SetSourceInfo(si *api.SourceInfo) { r.sourceInfo = si }
func (r *Resource) GetStatus() *Status               { return r.status.Load() }
func (r *Resource) Reset() Entity {
	cpy, err := cloneEntityFromAPI[*api.Resource](r)
	if err != nil {
		panic(fmt.Sprintf("Reset(): %v", err))
	}
	return cpy
}
func (r *Resource) SortRefs() {
	slices.SortFunc(r.Spec.DependsOn, compareLabelRef)
	slices.SortFunc(r.Spec.inv.dependents, compareLabelRef)
}

func (g *Group) GetKind() Kind                    { return KindGroup }
func (g *Group) GetMetadata() *Metadata           { return g.Metadata }
func (g *Group) GetRef() *Ref                     { return newRef(KindGroup, g.Metadata) }
func (g *Group) GetQName() string                 { return g.Metadata.QName() }
func (g *Group) GetType() string                  { return g.Spec.Type }
func (g *Group) GetOwner() *Ref                   { return g.Spec.Parent }
func (g *Group) GetParent() *Ref                  { return g.Spec.Parent }
func (g *Group) GetDisplayName() string           { return g.Spec.Profile.DisplayName }
func (g *Group) GetSourceInfo() *api.SourceInfo   { return g.sourceInfo }
func (g *Group) SetSourceInfo(si *api.SourceInfo) { g.sourceInfo = si }
func (g *Group) GetStatus() *Status               { return nil }
func (g *Group) Reset() Entity {
	cpy, err := cloneEntityFromAPI[*api.Group](g)
	if err != nil {
		panic(fmt.Sprintf("Reset(): %v", err))
	}
	return cpy
}

func ParseRef(s string) (*Ref, error) {
	r, err := api.ParseRef(s)
	if err != nil {
		return nil, err
	}
	return NewRefFromAPI(r)
}

func ParseRefAs(kind Kind, s string) (*Ref, error) {
	r, err := api.ParseRef(s)
	if err != nil {
		return nil, err
	}
	return NewRefFromAPIWithKind(kind, r)
}

func MustParseRef(s string) *Ref {
	ref, err := ParseRef(s)
	if err != nil {
		panic(fmt.Sprintf("MustParseRef(%q): %v", s, err))
	}
	return ref
}
