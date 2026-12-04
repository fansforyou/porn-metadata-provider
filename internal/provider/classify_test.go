package provider

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/fansforyou/porn-metadata-provider/internal/scene"
)

var _ = Describe("match classification", func() {
	DescribeTable("IsPMVPath",
		func(path string, want bool) {
			Expect(IsPMVPath(path)).To(Equal(want))
		},
		Entry("PMVs folder", "/PMVs/file.mp4", true),
		Entry("PMV folder", "/pmv/file.mp4", true),
		Entry("case insensitive nested PMVs", "/PmVs/Artist/file.mp4", true),
		Entry("windows path", `C:\PMVs\Artist\file.mp4`, true),
		Entry("nested PMV folder", "/movies/PMV/file.mp4", true),
		Entry("file named PMV", "/movies/PMV.mp4", false),
		Entry("folder merely containing PMV", "/movies/PMV Something/file.mp4", false),
		Entry("ordinary folder", "/movies/file.mp4", false),
		Entry("bare PMV", "PMV", false),
		Entry("bare file", "file.mp4", false),
		Entry("empty", "", false),
	)

	DescribeTable("IsOnlyFansName",
		func(raw string, want bool) {
			Expect(IsOnlyFansName(raw)).To(Equal(want))
		},
		Entry("filename", "/PMVs/OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV.mp4", true),
		Entry("title", "OnlyFans - Petittits - 2022-02-10 - 268440502 - Dirty Talk and POV", true),
		Entry("extra title separators", "OnlyFans - Petittits - 2022-02-10 - 268440502 - A - B.mp4", true),
		Entry("wrong site", "Other - Petittits - 2022-02-10 - 268440502 - Title", false),
		Entry("bad date", "OnlyFans - Petittits - 2022-02-30 - 268440502 - Title", false),
		Entry("non numeric post", "OnlyFans - Petittits - 2022-02-10 - abc - Title", false),
		Entry("missing title", "OnlyFans - Petittits - 2022-02-10 - 268440502", false),
		Entry("empty account", "OnlyFans -  - 2022-02-10 - 268440502 - Title", false),
	)

	DescribeTable("ClassifyMatch",
		func(query scene.SearchQuery, want MatchKind) {
			Expect(ClassifyMatch(query)).To(Equal(want))
		},
		Entry("onlyfans", scene.SearchQuery{Filename: "/media/OnlyFans - Petittits - 2022-02-10 - 268440502 - Title.mp4"}, MatchOnlyFans),
		Entry("onlyfans in pmv folder is onlyfans", scene.SearchQuery{Filename: "/PMVs/OnlyFans - Petittits - 2022-02-10 - 268440502 - Title.mp4"}, MatchOnlyFans),
		Entry("pmv folder", scene.SearchQuery{Filename: "/PMVs/Artist/Scene.mp4"}, MatchPMV),
		Entry("ordinary", scene.SearchQuery{Filename: "/media/Artist/Scene.mp4"}, MatchOther),
	)
})
