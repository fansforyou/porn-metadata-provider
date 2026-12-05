package provider

import (
	"strings"
	"time"

	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

// MatchKind identifies which kind of scene source a match query targets. It is
// used to route a file to a provider and to let providers opt out of files
// they cannot support.
type MatchKind int

const (
	// MatchOther is a normal scene not claimed by a more specific source.
	MatchOther MatchKind = iota
	// MatchOnlyFans is a strict OnlyFans filename/title.
	MatchOnlyFans
	// MatchPMV is a file inside a PMV or PMVs folder.
	MatchPMV
)

// ClassifyMatch inspects a match query and returns the kind of match it
// appears to be. OnlyFans is checked before PMV: a strict OnlyFans file inside
// a PMV folder is still an OnlyFans match.
func ClassifyMatch(q scene.SearchQuery) MatchKind {
	switch strings.ToLower(strings.TrimSpace(q.SourceHint)) {
	case "onlyfans":
		return MatchOnlyFans
	case "pmvhaven":
		return MatchPMV
	case "porndb":
		return MatchOther
	}

	if IsOnlyFansMatch(q) {
		return MatchOnlyFans
	}
	if IsPMVPath(q.Filename) || IsPMVPath(q.Title) {
		return MatchPMV
	}

	return MatchOther
}

// IsOnlyFansMatch reports whether q has the strict OnlyFans
// `OnlyFans - <account> - <YYYY-MM-DD> - <postID> - <title>` shape. It checks
// the raw filename first and then the title.
func IsOnlyFansMatch(q scene.SearchQuery) bool {
	return IsOnlyFansName(q.Filename) || IsOnlyFansName(q.Title)
}

// IsOnlyFansName reports whether raw names a file with the strict OnlyFans
// `OnlyFans - <account> - <YYYY-MM-DD> - <postID> - <title>` shape. Directory
// and extension are stripped from raw before parsing.
func IsOnlyFansName(raw string) bool {
	name := titleFromFilename(raw)
	parts := strings.Split(name, " - ")
	if len(parts) < 5 || !strings.EqualFold(strings.TrimSpace(parts[0]), "OnlyFans") {
		return false
	}

	accountID := strings.TrimSpace(parts[1])
	date := strings.TrimSpace(parts[2])
	postID := strings.TrimSpace(parts[3])
	title := strings.TrimSpace(strings.Join(parts[4:], " - "))
	if accountID == "" || title == "" || !isNumeric(postID) {
		return false
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return false
	}

	return true
}

// IsPMVPath reports whether raw names a file inside a directory called "PMV"
// or "PMVs" (case-insensitive). PMV files are identified by that folder
// convention; a bare scene title containing "PMV" is not enough.
//
// raw may be a full path or a bare filename. Windows and Unix separators are
// both accepted. The final path component is treated as the file name, so a
// file that merely ends in "PMV" does not match.
func IsPMVPath(raw string) bool {
	normalized := strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/")
	if normalized == "" {
		return false
	}

	parts := strings.Split(normalized, "/")
	// The last component is the file itself when the path has separators.
	// Without separators there is no containing folder to inspect.
	if len(parts) < 2 {
		return false
	}
	for _, folder := range parts[:len(parts)-1] {
		folder = strings.TrimSpace(folder)
		if strings.EqualFold(folder, "pmv") || strings.EqualFold(folder, "pmvs") {
			return true
		}
	}

	return false
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}
