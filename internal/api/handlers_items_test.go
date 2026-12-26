package api

import (
	"testing"
	"time"

	"lime/internal/store"
	"lime/internal/strm"
)

func TestDisplayName(t *testing.T) {
	cases := []struct{ name, original, want string }{
		{"借东西的小人阿莉埃蒂 借りぐらしのアリエッティ", "借りぐらしのアリエッティ", "借东西的小人阿莉埃蒂"},
		{"侧耳倾听 耳をすませば", "耳をすませば", "侧耳倾听"},
		{"沙丘2", "Dune: Part Two", "沙丘2"},
		{"Spider-Man No Way Home", "Spider-Man No Way Home", "Spider-Man No Way Home"},
		{"电影 - 原名", "原名", "电影"},
		{"", "原名", ""},
	}
	for _, c := range cases {
		if got := displayName(c.name, c.original); got != c.want {
			t.Errorf("displayName(%q, %q) = %q, want %q", c.name, c.original, got, c.want)
		}
	}
}

func TestImageTags(t *testing.T) {
	if len(imageTags("")) != 0 || len(backdropTags("")) != 0 {
		t.Fatal("empty path should produce no tags")
	}
	a := imageTags("images/a.jpg")["Primary"]
	if a == "" || a != imageTags("images/a.jpg")["Primary"] {
		t.Fatal("tag should be stable and non-empty")
	}
	if a == imageTags("images/b.jpg")["Primary"] {
		t.Fatal("different images should have different tags")
	}
	if len(backdropTags("images/a.jpg")) != 1 {
		t.Fatal("backdrop should have one tag")
	}
}

func TestBuildUserData(t *testing.T) {
	t.Run("no playstate", func(t *testing.T) {
		ud := buildUserData("i1", 0, nil)
		if ud.Played || ud.PlaybackPositionTicks != 0 || ud.PlayedPercentage != nil {
			t.Fatalf("unexpected user data: %+v", ud)
		}
		if ud.Key != "i1" || ud.ItemId != "i1" {
			t.Fatalf("key/itemid not set: %+v", ud)
		}
	})

	t.Run("partial progress with runtime", func(t *testing.T) {
		ud := buildUserData("i1", 1000, &store.Playstate{PositionTicks: 500})
		if ud.PlayedPercentage == nil || *ud.PlayedPercentage != 50 {
			t.Fatalf("percentage = %v, want 50", ud.PlayedPercentage)
		}
	})

	t.Run("partial progress without runtime", func(t *testing.T) {
		ud := buildUserData("i1", 0, &store.Playstate{PositionTicks: 500})
		if ud.PlayedPercentage != nil {
			t.Fatalf("percentage should be nil when runtime unknown, got %v", *ud.PlayedPercentage)
		}
	})

	t.Run("played", func(t *testing.T) {
		ps := &store.Playstate{Played: true, UpdatedAt: time.Unix(1700000000, 0)}
		ud := buildUserData("i1", 1000, ps)
		if !ud.Played || ud.PlayCount != 1 || ud.LastPlayedDate == "" {
			t.Fatalf("unexpected played user data: %+v", ud)
		}
		if ud.PlayedPercentage != nil {
			t.Fatal("played item should not have a percentage")
		}
	})
}

func TestVideoRangeType(t *testing.T) {
	// 值必须和 jellyfin-sdk-kotlin 的 VideoRangeType 枚举一致：
	// HDR10+ 在枚举里叫 HDR10Plus，未知值要丢掉而不是原样透传。
	cases := map[string]string{
		"DoVi": "DOVI", "HDR10": "HDR10", "HDR10+": "HDR10Plus",
		"HLG": "HLG", "SDR": "SDR", "HDR": "HDR10", "weird": "",
	}
	for in, want := range cases {
		if got := videoRangeType(in); got != want {
			t.Errorf("videoRangeType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStreamDisplayTitle(t *testing.T) {
	v := streamDisplayTitle(&store.MediaStream{Type: "Video", Height: 2160, Codec: "hevc", VideoRange: "HDR10"})
	if v != "4K HDR10 HEVC" {
		t.Fatalf("video title = %q", v)
	}
	if w := streamDisplayTitle(&store.MediaStream{Type: "Video", Width: 3840, Height: 1600, Codec: "hevc", VideoRange: "SDR"}); w != "4K SDR HEVC" {
		t.Fatalf("ultrawide video title = %q", w)
	}
	a := streamDisplayTitle(&store.MediaStream{Type: "Audio", Title: "English", Codec: "eac3", ChannelLayout: "5.1"})
	if a != "English EAC3 5.1" {
		t.Fatalf("audio title = %q", a)
	}
	s := streamDisplayTitle(&store.MediaStream{Type: "Subtitle", Title: "chs&eng", Codec: "ass"})
	if s != "chs&eng (ASS)" {
		t.Fatalf("subtitle title = %q", s)
	}
}

func TestSubtitleDisplayTitleLanguageAndFormat(t *testing.T) {
	cases := []struct {
		st   store.MediaStream
		want string
	}{
		{store.MediaStream{Type: "Subtitle", Language: "por", Title: "CR_Portuguese(Brazil)", Codec: "ass"}, "Portuguese (ASS)"},
		{store.MediaStream{Type: "Subtitle", Language: "chi", Title: "Simplified", Codec: "subrip"}, "Simplified Chinese (SRT)"},
		{store.MediaStream{Type: "Subtitle", Language: "chi", Title: "Traditional", Codec: "ass"}, "Traditional Chinese (ASS)"},
		{store.MediaStream{Type: "Subtitle", Language: "eng", Title: "CR_English", Codec: "ass"}, "English (ASS)"},
		{store.MediaStream{Type: "Subtitle", Language: "jpn", Codec: "ass"}, "Japanese (ASS)"},
		{store.MediaStream{Type: "Subtitle", Language: "fre", Title: "European", Codec: "subrip"}, "French (SRT)"},
		{store.MediaStream{Type: "Subtitle", Language: "ind", Codec: "ass"}, "Indonesian (ASS)"},
		{store.MediaStream{Type: "Subtitle", Language: "may", Codec: "subrip"}, "Malay (SRT)"},
		{store.MediaStream{Type: "Subtitle", Language: "ger", Codec: "hdmv_pgs_subtitle"}, "German (PGS)"},
		{store.MediaStream{Type: "Subtitle", Codec: "webvtt"}, "VTT"},
	}
	for _, c := range cases {
		if got := streamDisplayTitle(&c.st); got != c.want {
			t.Errorf("streamDisplayTitle(%+v) = %q, want %q", c.st, got, c.want)
		}
	}
}

func TestExternalSubtitleDisplayTitle(t *testing.T) {
	cases := []struct {
		sub  strm.Subtitle
		want string
	}{
		{strm.Subtitle{Language: "chi", Title: "简体中文", Format: "srt"}, "Simplified Chinese (SRT)"},
		{strm.Subtitle{Language: "chi", Title: "繁体中文", Format: "ass"}, "Traditional Chinese (ASS)"},
		{strm.Subtitle{Language: "chi", Title: "中文字幕", Format: "ass"}, "Chinese (ASS)"},
		{strm.Subtitle{Language: "jpn", Title: "日语", Format: "ass"}, "Japanese (ASS)"},
		{strm.Subtitle{Language: "eng", Title: "英语", Format: "vtt"}, "English (VTT)"},
		{strm.Subtitle{Language: "por", Title: "葡萄牙语（巴西）", Format: "vtt"}, "Portuguese (VTT)"},
		{strm.Subtitle{Language: "", Title: "SDH", Format: "srt"}, "SDH (SRT)"},
		{strm.Subtitle{Language: "", Title: "字幕", Format: "ass"}, "字幕 (ASS)"},
	}
	for _, c := range cases {
		if got := externalSubtitleDisplayTitle(c.sub); got != c.want {
			t.Errorf("externalSubtitleDisplayTitle(%+v) = %q, want %q", c.sub, got, c.want)
		}
	}
}

func TestParsePeopleWithAvatar(t *testing.T) {
	raw := `[{"Name":"Tom Hanks","Role":"Forrest","Type":"Actor","ImageTag":"abc123"},` +
		`{"Name":"无头像","Role":"","Type":"Actor","ImageTag":""}]`
	people := parsePeople(raw)
	if len(people) != 2 {
		t.Fatalf("people = %d", len(people))
	}
	if people[0].Id != store.PersonID("Tom Hanks") || people[0].PrimaryImageTag != "abc123" {
		t.Fatalf("person 0 = %+v", people[0])
	}
	if len(people[0].ImageTags) != 1 || people[0].ImageTags["Primary"] != "abc123" {
		t.Fatalf("image tags = %+v", people[0].ImageTags)
	}
	if people[1].PrimaryImageTag != "" || len(people[1].ImageTags) != 0 {
		t.Fatalf("person without avatar = %+v", people[1])
	}
}
