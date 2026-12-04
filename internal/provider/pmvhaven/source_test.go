package pmvhaven

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func TestSearchScenes(t *testing.T) {
	var gotPath, gotQ, gotLimit, gotPage string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQ = r.URL.Query().Get("q")
		gotLimit = r.URL.Query().Get("limit")
		gotPage = r.URL.Query().Get("page")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"success": true,
			"videos": [{
				"_id": "668fd90390c393c83960a0ae",
				"title": "A PMV",
				"description": "desc",
				"uploadDate": "2024-07-11T13:07:15.000Z",
				"durationSeconds": 2346,
				"uploaderUsername": "Creator",
				"tags": ["Binaural", "Story"],
				"starsTags": ["Performer"],
				"thumbnailUrl": "https://example.test/thumb.webp"
			}],
			"pagination": {"page": 1, "limit": 20, "total": 33}
		}`))
	}))
	defer srv.Close()

	src, err := NewSource(testLogger(), srv.URL, http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	res, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "A PMV", Filename: "/PMVs/A PMV.mp4", Limit: 20, Page: 1})
	if err != nil {
		t.Fatalf("SearchScenes() error = %v", err)
	}
	if !found {
		t.Fatal("SearchScenes() found = false, want true")
	}
	if gotPath != APIPath+"/search" {
		t.Fatalf("path = %q, want %q", gotPath, APIPath+"/search")
	}
	if gotQ != "A PMV" || gotLimit != "20" || gotPage != "1" {
		t.Fatalf("query = q=%q limit=%q page=%q", gotQ, gotLimit, gotPage)
	}
	if len(res.Scenes) != 1 {
		t.Fatalf("scenes = %d, want 1", len(res.Scenes))
	}
	if res.Total != 33 {
		t.Fatalf("total = %d, want 33", res.Total)
	}

	sc := res.Scenes[0]
	if sc.GUID != "668fd90390c393c83960a0ae" {
		t.Fatalf("GUID = %q", sc.GUID)
	}
	if sc.Title != "A PMV" {
		t.Fatalf("Title = %q", sc.Title)
	}
	if sc.Description == nil || *sc.Description != "desc" {
		t.Fatalf("Description = %#v", sc.Description)
	}
	if sc.Duration == nil || *sc.Duration != 2346*time.Second {
		t.Fatalf("Duration = %#v", sc.Duration)
	}
	if sc.Date == nil || !sc.Date.Equal(time.Date(2024, 7, 11, 13, 7, 15, 0, time.UTC)) {
		t.Fatalf("Date = %#v", sc.Date)
	}
	if sc.Site == nil || sc.Site.Name != "Creator" {
		t.Fatalf("Site = %#v", sc.Site)
	}
	if len(sc.Tags) != 2 || sc.Tags[0] != "Binaural" || sc.Tags[1] != "Story" {
		t.Fatalf("Tags = %#v", sc.Tags)
	}
	if len(sc.Performers) != 1 || sc.Performers[0].Name != "Performer" {
		t.Fatalf("Performers = %#v", sc.Performers)
	}
	if sc.PosterURL == nil || sc.PosterURL.String() != "https://example.test/thumb.webp" {
		t.Fatalf("PosterURL = %#v", sc.PosterURL)
	}
	if sc.ExternalGUID == nil || *sc.ExternalGUID != "pmvhaven://video/668fd90390c393c83960a0ae" {
		t.Fatalf("ExternalGUID = %#v", sc.ExternalGUID)
	}
}

func TestGetSceneByIDNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	src, err := NewSource(testLogger(), srv.URL, http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	_, found, err := src.GetSceneByID(context.Background(), "668fd90390c393c83960a0ae")
	if err != nil {
		t.Fatalf("GetSceneByID() error = %v", err)
	}
	if found {
		t.Fatal("GetSceneByID() found = true, want false")
	}
}

func TestGetSceneByIDRejectsInvalidID(t *testing.T) {
	src, err := NewSource(testLogger(), DefaultBaseURL, http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	_, found, err := src.GetSceneByID(context.Background(), "not-an-id")
	if err != nil {
		t.Fatalf("GetSceneByID() error = %v", err)
	}
	if found {
		t.Fatal("GetSceneByID() found = true, want false")
	}
}

func TestSearchScenesRequiresPMVFolder(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(`{"success": true, "videos": [], "pagination": {"total": 0}}`))
	}))
	defer srv.Close()

	src, err := NewSource(testLogger(), srv.URL, http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	res, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{Title: "A PMV", Filename: "/media/Artist/A PMV.mp4"})
	if err != nil {
		t.Fatalf("SearchScenes() error = %v", err)
	}
	if found || len(res.Scenes) != 0 {
		t.Fatalf("result = %#v, found=%v, want empty", res, found)
	}
	if requests != 0 {
		t.Fatalf("upstream requests = %d, want 0", requests)
	}
}

func TestCanMatchRequiresPMVFolder(t *testing.T) {
	src, err := NewSource(testLogger(), DefaultBaseURL, http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	tests := []struct {
		name  string
		query scene.SearchQuery
		want  bool
	}{
		{name: "PMVs folder", query: scene.SearchQuery{Filename: "/media/PMVs/Artist/Scene.mp4"}, want: true},
		{name: "PMV folder", query: scene.SearchQuery{Filename: `/media/pmv/Scene.mp4`}, want: true},
		{name: "PMV folder in title", query: scene.SearchQuery{Title: `/media/PMVs/Scene`}, want: true},
		{name: "ordinary folder", query: scene.SearchQuery{Filename: "/media/Artist/Scene.mp4"}, want: false},
		{name: "PMV in title only", query: scene.SearchQuery{Title: "A PMV"}, want: false},
		{name: "file named PMV", query: scene.SearchQuery{Filename: "/media/Artist/PMV.mp4"}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := src.CanMatch(tt.query); got != tt.want {
				t.Fatalf("CanMatch(%#v) = %v, want %v", tt.query, got, tt.want)
			}
		})
	}
}
