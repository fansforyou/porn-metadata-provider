package cache

import "github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"

// cachedPerformer is the cached outcome of a PerformerLookup.
type CachedPerformer struct {
	performer openapi.PerformerResource
	found     bool
}

// NewCachedPerformer creates a new record of a cached performer.
func NewCachedPerformer(performer openapi.PerformerResource) CachedPerformer {
	return CachedPerformer{
		performer: performer,
		found:     true,
	}
}

// CachedPerformerMiss builds a cached performer record indicating that there was no performer found.
func CachedPerformerMiss() CachedPerformer {
	return CachedPerformer{}
}

// Performer returns the cached performer, if one exists.
func (c CachedPerformer) Performer() (openapi.PerformerResource, bool) {
	return c.performer, c.found
}
