package provider

import (
	"testing"

	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

func TestIsPMVPath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{path: "/PMVs/file.mp4", want: true},
		{path: "/pmv/file.mp4", want: true},
		{path: "/PmVs/Artist/file.mp4", want: true},
		{path: `C:\PMVs\Artist\file.mp4`, want: true},
		{path: "/movies/PMV/file.mp4", want: true},
		{path: "/movies/PMV.mp4", want: false},
		{path: "/movies/PMV Something/file.mp4", want: false},
		{path: "/movies/file.mp4", want: false},
		{path: "PMV", want: false},
		{path: "file.mp4", want: false},
		{path: "", want: false},
	}

	for _, tt := range tests {
		if got := IsPMVPath(tt.path); got != tt.want {
			t.Errorf("IsPMVPath(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

func TestIsOnlyFansName(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "filename", raw: "/PMVs/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4", want: true},
		{name: "title", raw: "OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV", want: true},
		{name: "extra title separators", raw: "OnlyFans - Petittits - 2022-02-10 - 268440502 - A - B.mp4", want: true},
		{name: "wrong site", raw: "Other - Petittits - 2022-02-10 - 268440502 - Title", want: false},
		{name: "bad date", raw: "OnlyFans - Petittits - 2022-02-30 - 268440502 - Title", want: false},
		{name: "non numeric post", raw: "OnlyFans - Petittits - 2022-02-10 - abc - Title", want: false},
		{name: "missing title", raw: "OnlyFans - Petittits - 2022-02-10 - 268440502", want: false},
		{name: "empty account", raw: "OnlyFans -  - 2022-02-10 - 268440502 - Title", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsOnlyFansName(tt.raw); got != tt.want {
				t.Fatalf("IsOnlyFansName(%q) = %v, want %v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestClassifyMatch(t *testing.T) {
	tests := []struct {
		name  string
		query scene.SearchQuery
		want  MatchKind
	}{
		{
			name:  "onlyfans",
			query: scene.SearchQuery{Filename: "/media/OnlyFans - Petittits - 2022-02-10 - 268440502 - Title.mp4"},
			want:  MatchOnlyFans,
		},
		{
			name:  "onlyfans in pmv folder is onlyfans",
			query: scene.SearchQuery{Filename: "/PMVs/OnlyFans - Petittits - 2022-02-10 - 268440502 - Title.mp4"},
			want:  MatchOnlyFans,
		},
		{name: "pmv folder", query: scene.SearchQuery{Filename: "/PMVs/Artist/Scene.mp4"}, want: MatchPMV},
		{name: "ordinary", query: scene.SearchQuery{Filename: "/media/Artist/Scene.mp4"}, want: MatchOther},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifyMatch(tt.query); got != tt.want {
				t.Fatalf("ClassifyMatch(%#v) = %v, want %v", tt.query, got, tt.want)
			}
		})
	}
}
