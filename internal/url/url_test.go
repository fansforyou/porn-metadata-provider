package url

import (
	"strings"
	"testing"
)

func TestURLPtr(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "absolute URL", raw: "https://cdn.example/image.jpg", want: "https://cdn.example/image.jpg"},
		{name: "trims surrounding whitespace", raw: "  https://cdn.example/image.jpg  ", want: "https://cdn.example/image.jpg"},
		{name: "keeps query and fragment", raw: "https://cdn.example/image.jpg?size=large#top", want: "https://cdn.example/image.jpg?size=large#top"},
		{name: "empty", raw: "", want: ""},
		{name: "whitespace only", raw: "   ", want: ""},
		{name: "relative path", raw: "/images/poster.jpg", want: ""},
		{name: "scheme only", raw: "https://", want: ""},
		{name: "unparseable", raw: "https://cdn.example/%zz", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := URLPtr(tt.raw)
			if tt.want == "" {
				if got != nil {
					t.Fatalf("URLPtr(%q) = %q, want nil", tt.raw, got)
				}

				return
			}
			if got == nil || got.String() != tt.want {
				t.Fatalf("URLPtr(%q) = %v, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestURLPtrChecked(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		wantURL    string
		wantReason string
	}{
		{name: "absolute URL", raw: "https://cdn.example/image.jpg", wantURL: "https://cdn.example/image.jpg"},
		{name: "empty", raw: "", wantReason: "empty"},
		{name: "whitespace only", raw: "  ", wantReason: "empty"},
		{name: "relative path", raw: "/images/poster.jpg", wantReason: "not_absolute_url"},
		{name: "scheme only", raw: "https://", wantReason: "not_absolute_url"},
		{name: "unparseable", raw: "https://cdn.example/%zz", wantReason: "parse_error: "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason := URLPtrChecked(tt.raw)
			if tt.wantReason == "parse_error: " {
				if !strings.HasPrefix(reason, tt.wantReason) {
					t.Fatalf("URLPtrChecked(%q) reason = %q, want prefix %q", tt.raw, reason, tt.wantReason)
				}
			} else if reason != tt.wantReason {
				t.Fatalf("URLPtrChecked(%q) reason = %q, want %q", tt.raw, reason, tt.wantReason)
			}
			if tt.wantReason != "" {
				if got != nil {
					t.Fatalf("URLPtrChecked(%q) = %q, want nil", tt.raw, got)
				}

				return
			}
			if got == nil || got.String() != tt.wantURL {
				t.Fatalf("URLPtrChecked(%q) = %v, want %q", tt.raw, got, tt.wantURL)
			}
		})
	}
}
