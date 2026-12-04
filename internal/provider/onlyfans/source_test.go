package onlyfans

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

func TestParseOnlyFansName(t *testing.T) {
	name := parseOnlyFansName("/media/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4")

	if name.accountID != "Petittits" {
		t.Fatalf("accountID = %q, want Petittits", name.accountID)
	}
	if name.date != "2022-02-10" {
		t.Fatalf("date = %q, want 2022-02-10", name.date)
	}
	if name.postID != "268440502" {
		t.Fatalf("postID = %q, want 268440502", name.postID)
	}
	if name.title != "Dirty Talk and POV" {
		t.Fatalf("title = %q, want Dirty Talk and POV", name.title)
	}
}

func TestSearchScenesSynthesizesHiddenPostWithPublicCreator(t *testing.T) {
	var gotAPIKey, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAPIKey = r.Header.Get(APIKeyHeader)
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/users/Petittits" {
			_, _ = w.Write([]byte(`{
				"statusCode": 200,
				"message": "Success",
				"data": {
					"id": 123,
					"name": "Petittits",
					"username": "Petittits",
					"displayName": "Petittits",
					"avatar": "https://cdn.example/face.jpg",
					"avatarThumbs": {"c50": "https://cdn.example/c50.jpg", "c144": "https://cdn.example/c144.jpg"},
					"isVerified": true,
					"isPerformer": true,
					"isRealPerformer": true
				}
			}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	src, err := NewSource(testLogger(), srv.URL, "secret", "", http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	res, found, err := src.SearchScenes(context.Background(), sceneSearchQuery("/pmvs/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4"))
	if err != nil {
		t.Fatalf("SearchScenes() error = %v", err)
	}
	if !found {
		t.Fatal("SearchScenes() found = false, want true")
	}
	if gotAPIKey != "secret" {
		t.Fatalf("x-api-key = %q, want secret", gotAPIKey)
	}
	if gotPath != "/api/users/Petittits" {
		t.Fatalf("path = %q, want /api/users/Petittits", gotPath)
	}
	if len(res.Scenes) != 1 {
		t.Fatalf("scenes = %d, want 1", len(res.Scenes))
	}

	sc := res.Scenes[0]
	if sc.GUID != "Petittits-268440502-d20220210" {
		t.Fatalf("GUID = %q, want Petittits-268440502-d20220210", sc.GUID)
	}
	if sc.Title != "Dirty Talk and POV" {
		t.Fatalf("Title = %q, want Dirty Talk and POV", sc.Title)
	}
	if sc.Date == nil || !sc.Date.Equal(time.Date(2022, 2, 10, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("Date = %#v, want 2022-02-10", sc.Date)
	}
	if sc.Site == nil || sc.Site.Name != "Petittits" {
		t.Fatalf("Site = %#v, want Petittits", sc.Site)
	}
	if sc.PosterURL != nil {
		t.Fatalf("PosterURL = %#v, want no movie thumb for synthesized scene", sc.PosterURL)
	}
	if sc.ExternalGUID == nil || *sc.ExternalGUID != "onlyfans://Petittits-268440502" {
		t.Fatalf("ExternalGUID = %#v, want onlyfans://Petittits-268440502", sc.ExternalGUID)
	}
	if len(sc.Performers) != 1 || sc.Performers[0].Name != "Petittits" {
		t.Fatalf("Performers = %#v, want Petittits", sc.Performers)
	}
	if sc.Performers[0].FaceURL == nil || sc.Performers[0].FaceURL.String() != "https://cdn.example/c50.jpg" {
		t.Fatalf("FaceURL = %#v, want c50", sc.Performers[0].FaceURL)
	}
}

func TestSearchScenesPrefersFilenameTitleOverPostCaption(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/users/Petittits":
			_, _ = w.Write([]byte(`{"statusCode": 200, "data": {"id": 123, "name": "Petittits", "username": "Petittits"}}`))
		case "/api/acct_1/posts/268440502":
			_, _ = w.Write([]byte(`{
				"statusCode": 200,
				"data": {
					"id": 268440502,
					"postedAt": "2022-02-10T12:00:00+00:00",
					"text": "<p>Watch the full scene now!</p>"
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src, err := NewSource(testLogger(), srv.URL, "secret", "acct_1", http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	res, found, err := src.SearchScenes(context.Background(), sceneSearchQuery("/pmvs/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4"))
	if err != nil {
		t.Fatalf("SearchScenes() error = %v", err)
	}
	if !found {
		t.Fatal("SearchScenes() found = false, want true")
	}
	if got := res.Scenes[0].Title; got != "Dirty Talk and POV" {
		t.Fatalf("Title = %q, want filename title", got)
	}
}

func TestCanMatchRequiresOnlyFansFilenameShape(t *testing.T) {
	src, err := NewSource(testLogger(), DefaultBaseURL, "secret", "", http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	tests := []struct {
		name  string
		query scene.SearchQuery
		want  bool
	}{
		{
			name:  "filename",
			query: scene.SearchQuery{Filename: "/media/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4"},
			want:  true,
		},
		{
			name:  "title",
			query: scene.SearchQuery{Title: "OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV"},
			want:  true,
		},
		{name: "ordinary file", query: scene.SearchQuery{Filename: "/media/Some Movie (2022).mp4"}},
		{name: "malformed", query: scene.SearchQuery{Filename: "OnlyFans - Petittits - 2022-02-10 - abc - Bad.mp4"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := src.CanMatch(tt.query); got != tt.want {
				t.Fatalf("CanMatch(%#v) = %v, want %v", tt.query, got, tt.want)
			}
		})
	}
}

func TestGetSceneByIDUsesCachedMatch(t *testing.T) {
	src, err := NewSource(testLogger(), "", "secret", "", http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}
	sc := sceneScene("Petittits-268440502", "Dirty Talk and POV")
	src.cache.Store(sc.GUID, sc)

	got, found, err := src.GetSceneByID(context.Background(), sc.GUID)
	if err != nil {
		t.Fatalf("GetSceneByID() error = %v", err)
	}
	if !found {
		t.Fatal("GetSceneByID() found = false, want true")
	}
	if got.Title != sc.Title {
		t.Fatalf("Title = %q, want %q", got.Title, sc.Title)
	}
}

func TestGetSceneByIDColdLookupRecoversDateFromRatingKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	src, err := NewSource(testLogger(), srv.URL, "", "", http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	const id = "Petittits-268440502-d20220210"
	got, found, err := src.GetSceneByID(context.Background(), id)
	if err != nil {
		t.Fatalf("GetSceneByID() error = %v", err)
	}
	if !found {
		t.Fatal("GetSceneByID() found = false, want true")
	}
	if got.GUID != id {
		t.Fatalf("GUID = %q, want %q", got.GUID, id)
	}
	if got.Title != "OnlyFans post 268440502" {
		t.Fatalf("Title = %q, want generic post title", got.Title)
	}
	if got.Date == nil || !got.Date.Equal(time.Date(2022, 2, 10, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("Date = %#v, want 2022-02-10", got.Date)
	}
	if len(got.Performers) != 1 || got.Performers[0].Name != "Petittits" {
		t.Fatalf("Performers = %#v, want Petittits", got.Performers)
	}
}

func TestGetSceneByIDColdLookupFetchesExactPost(t *testing.T) {
	var gotPostPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/users/Petittits":
			_, _ = w.Write([]byte(`{
				"statusCode": 200,
				"data": {"id": 123, "name": "Petittits", "username": "Petittits"}
			}`))
		case "/api/acct_1/posts/268440502":
			gotPostPath = r.URL.Path
			_, _ = w.Write([]byte(`{
				"statusCode": 200,
				"data": {
					"id": 268440502,
					"author": {"id": 123, "name": "Petittits", "username": "Petittits"},
					"postedAt": "2022-02-10T12:00:00+00:00",
					"text": "<p>Dirty Talk and POV</p>",
					"media": [{"id": 1, "duration": 120, "files": {
						"full": {"url": "https://cdn.example/video.mp4"},
						"thumb": {"url": "https://cdn.example/thumb.jpg"}
					}}]
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src, err := NewSource(testLogger(), srv.URL, "secret", "acct_1", http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	const id = "Petittits-268440502-d20220210"
	got, found, err := src.GetSceneByID(context.Background(), id)
	if err != nil {
		t.Fatalf("GetSceneByID() error = %v", err)
	}
	if !found {
		t.Fatal("GetSceneByID() found = false, want true")
	}
	if gotPostPath != "/api/acct_1/posts/268440502" {
		t.Fatalf("post path = %q, want exact-post endpoint", gotPostPath)
	}
	if got.GUID != id {
		t.Fatalf("GUID = %q, want %q", got.GUID, id)
	}
	if got.Title != "Dirty Talk and POV" {
		t.Fatalf("Title = %q, want Dirty Talk and POV", got.Title)
	}
	if got.Date == nil || got.Date.Format("2006-01-02") != "2022-02-10" {
		t.Fatalf("Date = %#v, want 2022-02-10", got.Date)
	}
	if got.PosterURL == nil || got.PosterURL.String() != "https://cdn.example/thumb.jpg" {
		t.Fatalf("PosterURL = %#v, want thumb", got.PosterURL)
	}
}

func TestGetSceneByIDKeepsLegacyRatingKeyStable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/users/Petittits":
			_, _ = w.Write([]byte(`{"statusCode": 200, "data": {"id": 123, "name": "Petittits"}}`))
		case "/api/acct_1/posts/268440502":
			_, _ = w.Write([]byte(`{
				"statusCode": 200,
				"data": {"id": 268440502, "postedAt": "2022-02-10T12:00:00+00:00", "text": "Dirty Talk and POV"}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src, err := NewSource(testLogger(), srv.URL, "secret", "acct_1", http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	const legacyID = "Petittits-268440502"
	got, found, err := src.GetSceneByID(context.Background(), legacyID)
	if err != nil {
		t.Fatalf("GetSceneByID() error = %v", err)
	}
	if !found {
		t.Fatal("GetSceneByID() found = false, want true")
	}
	if got.GUID != legacyID {
		t.Fatalf("GUID = %q, want legacy key %q", got.GUID, legacyID)
	}
	if got.Date == nil || got.Date.Format("2006-01-02") != "2022-02-10" {
		t.Fatalf("Date = %#v, want 2022-02-10", got.Date)
	}
}

func TestSearchScenesRejectsNonOnlyFansInputWithoutLookup(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.NotFound(w, r)
	}))
	defer srv.Close()

	src, err := NewSource(testLogger(), srv.URL, "secret", "acct_1", http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	res, found, err := src.SearchScenes(context.Background(), sceneSearchQuery("/media/Some Movie (2022).mp4"))
	if err != nil {
		t.Fatalf("SearchScenes() error = %v", err)
	}
	if found {
		t.Fatal("SearchScenes() found = true, want false")
	}
	if res.Total != 0 || len(res.Scenes) != 0 {
		t.Fatalf("result = %#v, want empty", res)
	}
	if requests != 0 {
		t.Fatalf("upstream requests = %d, want 0", requests)
	}
}

func TestSearchScenesRejectsMalformedOnlyFansInputWithoutLookup(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.NotFound(w, r)
	}))
	defer srv.Close()

	src, err := NewSource(testLogger(), srv.URL, "secret", "acct_1", http.DefaultClient, time.Second)
	if err != nil {
		t.Fatalf("NewSource() error = %v", err)
	}

	filenames := []string{
		"OnlyFans - Petittits - 2022-02-30 - 268440502 - Bad Date.mp4",
		"OnlyFans - Petittits - 2022-02-10 - abc - Not Numeric.mp4",
		"OnlyFans - Petittits - 2022-02-10 - 268440502 - .mp4",
		"OnlyFans -  - 2022-02-10 - 268440502 - No Account.mp4",
		"OnlyFans - Petittits - 2022-02-10 - 268440502.mp4",
		"AnotherSite - Petittits - 2022-02-10 - 268440502 - Wrong Site.mp4",
	}
	for _, filename := range filenames {
		res, found, err := src.SearchScenes(context.Background(), sceneSearchQuery(filename))
		if err != nil {
			t.Fatalf("SearchScenes(%q) error = %v", filename, err)
		}
		if found {
			t.Fatalf("SearchScenes(%q) found = true, want false", filename)
		}
		if res.Total != 0 || len(res.Scenes) != 0 {
			t.Fatalf("SearchScenes(%q) result = %#v, want empty", filename, res)
		}
	}
	if requests != 0 {
		t.Fatalf("upstream requests = %d, want 0", requests)
	}
}

func TestParseOnlyFansSceneID(t *testing.T) {
	tests := []struct {
		id  string
		got onlyFansName
	}{
		{id: "Petittits-268440502", got: onlyFansName{accountID: "Petittits", postID: "268440502"}},
		{id: "Petittits-268440502-d20220210", got: onlyFansName{accountID: "Petittits", date: "2022-02-10", postID: "268440502"}},
		{id: "Some-Account-268440502-d20220210", got: onlyFansName{accountID: "Some-Account", date: "2022-02-10", postID: "268440502"}},
		{id: "Petittits-268440502-d2022021", got: onlyFansName{}},
		{id: "Petittits-268440502-d2022021x", got: onlyFansName{}},
		{id: "Petittits", got: onlyFansName{}},
	}

	for _, tt := range tests {
		if got := parseOnlyFansSceneID(tt.id); got != tt.got {
			t.Errorf("parseOnlyFansSceneID(%q) = %#v, want %#v", tt.id, got, tt.got)
		}
	}
}

func TestExternalGUIDUsesSinglePathComponent(t *testing.T) {
	tests := []struct {
		account string
		postID  string
		want    string
	}{
		{account: "Petittits", postID: "268440502", want: "onlyfans://Petittits-268440502"},
		{account: "", postID: "268440502", want: "onlyfans://unknown-268440502"},
		{account: "Some Account", postID: "", want: "onlyfans://Some-Account-0"},
	}

	for _, tt := range tests {
		if got := externalGUID(tt.account, tt.postID); got != tt.want {
			t.Errorf("externalGUID(%q, %q) = %q, want %q", tt.account, tt.postID, got, tt.want)
		}
	}
}

func sceneSearchQuery(filename string) scene.SearchQuery {
	return scene.SearchQuery{Filename: filename}
}

func sceneScene(guid, title string) scene.Scene {
	return scene.Scene{GUID: guid, Title: title}
}
