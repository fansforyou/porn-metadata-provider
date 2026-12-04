package router

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

type fakeSource struct {
	result    scene.SearchResult
	found     bool
	searchErr error

	searches int

	gotID   string
	byID    *scene.Scene
	idFound bool
	idErr   error
}

func (f *fakeSource) SearchScenes(_ context.Context, _ scene.SearchQuery) (scene.SearchResult, bool, error) {
	f.searches++
	if f.searchErr != nil {
		return scene.SearchResult{}, false, f.searchErr
	}

	return f.result, f.found, nil
}

func (f *fakeSource) GetSceneByID(_ context.Context, id string) (scene.Scene, bool, error) {
	f.gotID = id
	if f.idErr != nil {
		return scene.Scene{}, false, f.idErr
	}
	if !f.idFound || f.byID == nil {
		return scene.Scene{}, false, nil
	}

	return *f.byID, true, nil
}

type classifierSource struct {
	*fakeSource
	canMatch func(scene.SearchQuery) bool
}

func (c *classifierSource) CanMatch(q scene.SearchQuery) bool { return c.canMatch(q) }

func mustRouter(t *testing.T, routes ...Route) *Source {
	t.Helper()

	src, err := NewSource(testLogger(), routes...)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	return src
}

func TestSearchScenesRoutesToFirstAcceptingClassifier(t *testing.T) {
	onlyfans := &classifierSource{
		fakeSource: &fakeSource{found: true, result: scene.SearchResult{Scenes: []scene.Scene{{GUID: "of-1"}}, Total: 1}},
		canMatch:   func(q scene.SearchQuery) bool { return q.Filename == "onlyfans.mp4" },
	}
	pmvhaven := &classifierSource{
		fakeSource: &fakeSource{found: true, result: scene.SearchResult{Scenes: []scene.Scene{{GUID: "pmv-1"}}, Total: 1}},
		canMatch:   func(q scene.SearchQuery) bool { return q.Filename == "pmv.mp4" },
	}
	porndb := &fakeSource{found: true, result: scene.SearchResult{Scenes: []scene.Scene{{GUID: "pdb-1"}}, Total: 1}}
	src := mustRouter(t,
		Route{Name: "onlyfans", Source: onlyfans},
		Route{Name: "pmvhaven", Source: pmvhaven},
		Route{Name: "porndb", Source: porndb},
	)

	tests := []struct {
		filename   string
		wantGUID   string
		wantSelect *fakeSource
	}{
		{filename: "onlyfans.mp4", wantGUID: "onlyfans-of-1", wantSelect: onlyfans.fakeSource},
		{filename: "pmv.mp4", wantGUID: "pmvhaven-pmv-1", wantSelect: pmvhaven.fakeSource},
		{filename: "other.mp4", wantGUID: "porndb-pdb-1", wantSelect: porndb},
	}

	for _, tt := range tests {
		onlyfans.searches, pmvhaven.searches, porndb.searches = 0, 0, 0

		result, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Filename: tt.filename})
		if err != nil {
			t.Fatalf("SearchScenes(%q) error = %v", tt.filename, err)
		}
		if !found || len(result.Scenes) != 1 {
			t.Fatalf("SearchScenes(%q) found=%v scenes=%d, want one", tt.filename, found, len(result.Scenes))
		}
		if result.Scenes[0].GUID != tt.wantGUID {
			t.Fatalf("GUID = %q, want %q", result.Scenes[0].GUID, tt.wantGUID)
		}
		if tt.wantSelect.searches != 1 {
			t.Fatalf("selected source searches = %d, want 1", tt.wantSelect.searches)
		}
	}
}

func TestSearchScenesDoesNotFallThroughAfterClassifierClaimsFile(t *testing.T) {
	onlyfans := &classifierSource{fakeSource: &fakeSource{}, canMatch: func(scene.SearchQuery) bool { return true }}
	porndb := &fakeSource{found: true, result: scene.SearchResult{Scenes: []scene.Scene{{GUID: "pdb-1"}}}}
	src := mustRouter(t, Route{Name: "onlyfans", Source: onlyfans}, Route{Name: "porndb", Source: porndb})

	_, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Filename: "x"})
	if err != nil {
		t.Fatalf("SearchScenes() error = %v", err)
	}
	if found {
		t.Fatal("found = true, want false")
	}
	if onlyfans.searches != 1 {
		t.Fatalf("onlyfans searches = %d, want 1", onlyfans.searches)
	}
	if porndb.searches != 0 {
		t.Fatalf("fallback searches = %d, want 0", porndb.searches)
	}
}

func TestGetSceneByIDRoutesPrefixedKey(t *testing.T) {
	onlyfansScene := scene.Scene{GUID: "Petittits-268440502", Title: "OnlyFans scene"}
	onlyfans := &fakeSource{idFound: true, byID: &onlyfansScene}
	porndb := &fakeSource{}
	src := mustRouter(t, Route{Name: "onlyfans", Source: onlyfans}, Route{Name: "porndb", Source: porndb})

	sc, found, err := src.GetSceneByID(context.Background(), "onlyfans-Petittits-268440502")
	if err != nil {
		t.Fatalf("GetSceneByID() error = %v", err)
	}
	if !found {
		t.Fatal("found = false, want true")
	}
	if onlyfans.gotID != "Petittits-268440502" {
		t.Fatalf("source id = %q, want Petittits-268440502", onlyfans.gotID)
	}
	if sc.GUID != "onlyfans-Petittits-268440502" {
		t.Fatalf("GUID = %q, want requested key preserved", sc.GUID)
	}
	if porndb.gotID != "" {
		t.Fatalf("fallback source queried with %q, want no lookup", porndb.gotID)
	}
}

func TestNewSourceValidatesRoutes(t *testing.T) {
	tests := []struct {
		name   string
		routes []Route
	}{
		{name: "no routes"},
		{name: "empty name", routes: []Route{{Name: "", Source: &fakeSource{}}}},
		{name: "unsafe name", routes: []Route{{Name: "only-fans", Source: &fakeSource{}}}},
		{name: "nil source", routes: []Route{{Name: "porndb"}}},
		{name: "duplicate", routes: []Route{{Name: "porndb", Source: &fakeSource{}}, {Name: "PornDB", Source: &fakeSource{}}}},
	}

	for _, tt := range tests {
		if _, err := NewSource(testLogger(), tt.routes...); err == nil {
			t.Fatalf("%s: NewSource() error = nil, want error", tt.name)
		}
	}
}

func TestSearchScenesPropagatesSourceError(t *testing.T) {
	src := mustRouter(t, Route{Name: "porndb", Source: &fakeSource{searchErr: context.DeadlineExceeded}})

	_, _, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "x"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
}
