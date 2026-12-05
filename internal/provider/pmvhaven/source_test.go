package pmvhaven

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

type recordingPerformerResolver struct {
	calls     int
	received  openapi.PerformerResource
	performer scene.Performer
	ok        bool
}

func (r *recordingPerformerResolver) ResolvePerformer(_ context.Context, p openapi.PerformerResource) (scene.Performer, bool, error) {
	r.calls++
	r.received = p

	return r.performer, r.ok, nil
}

var _ porndb.PerformerResolver = (*recordingPerformerResolver)(nil)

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
				"uploaderAvatarUrl": "https://example.test/avatar.webp",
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
	if len(sc.Directors) != 1 || sc.Directors[0].Name != "Creator" {
		t.Fatalf("Directors = %#v", sc.Directors)
	}
	if sc.Directors[0].FaceURL == nil || sc.Directors[0].FaceURL.String() != "https://example.test/avatar.webp" {
		t.Fatalf("Director FaceURL = %#v", sc.Directors[0].FaceURL)
	}
	if len(sc.Tags) != 3 || sc.Tags[0] != "Binaural" || sc.Tags[1] != "Story" || sc.Tags[2] != "PMV" {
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

func TestPerformersUsePornDBPerformerResolver(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"success": true,
			"videos": [{
				"_id": "668fd90390c393c83960a0ae",
				"title": "A PMV",
				"starsTags": ["Performer Name"]
			}],
			"pagination": {"total": 1}
		}`))
	}))
	defer srv.Close()

	faceURL, err := url.Parse("https://example.test/performer-face.jpg")
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	resolver := &recordingPerformerResolver{
		performer: scene.Performer{Name: "Canonical Performer", FaceURL: faceURL},
		ok:        true,
	}
	src, err := NewSource(testLogger(), srv.URL, http.DefaultClient, time.Second, resolver)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	res, found, err := src.SearchScenes(context.Background(), scene.SearchQuery{
		Title:    "A PMV",
		Filename: "/PMVs/A PMV.mp4",
	})
	if err != nil {
		t.Fatalf("SearchScenes() error = %v", err)
	}
	if !found || len(res.Scenes) != 1 {
		t.Fatalf("SearchScenes() found = %v, scenes = %d", found, len(res.Scenes))
	}
	if len(res.Scenes[0].Performers) != 1 {
		t.Fatalf("Performers = %#v", res.Scenes[0].Performers)
	}
	performer := res.Scenes[0].Performers[0]
	if performer.Name != "Canonical Performer" || performer.FaceURL == nil || performer.FaceURL.String() != faceURL.String() {
		t.Fatalf("Performer = %#v", performer)
	}
	if resolver.calls != 1 {
		t.Fatalf("ResolvePerformer calls = %d, want 1", resolver.calls)
	}
	if name, ok := resolver.received.Name.Get(); !ok || name != "Performer Name" {
		t.Fatalf("received name = %q, set = %v", name, ok)
	}
	if slug, ok := resolver.received.Slug.Get(); !ok || slug != "performer-name" {
		t.Fatalf("received slug = %q, set = %v", slug, ok)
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
