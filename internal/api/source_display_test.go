package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"lime/internal/store"
)

func TestSourceDisplayNameIncludesPlatformAndGroup(t *testing.T) {
	s := &store.MediaSource{
		FileName: "Netflix.WEB-DL.H.264.8bit.AAC2.0-MWeb.mkv",
		Size:     598_000_000,
	}
	streams := []*store.MediaStream{{
		Type: "Video", Height: 1080, VideoRange: "SDR", FrameRate: 29,
	}}
	got := sourceDisplayName(s, streams, 5_119_000)
	want := "SDR · 1080p · 29fps · 598MB · 5.1 Mbps · Netflix · MWeb"
	if got != want {
		t.Fatalf("name = %q, want %q", got, want)
	}

	s.FileName = "Viu.WEB-DL.H.264.8bit.AAC2.0-CHDWEB.mkv"
	got = sourceDisplayName(s, streams, 1_874_000)
	if !strings.HasSuffix(got, " · Viu · CHDWEB") {
		t.Fatalf("viu name = %q", got)
	}
}

func TestSourceDisplayNameWithoutLabelsKeepsOldFormat(t *testing.T) {
	s := &store.MediaSource{FileName: "Movie.2024.1080p.mkv", Size: 598_000_000}
	streams := []*store.MediaStream{{
		Type: "Video", Height: 1080, VideoRange: "SDR", FrameRate: 29,
	}}
	got := sourceDisplayName(s, streams, 5_119_000)
	want := "SDR · 1080p · 29fps · 598MB · 5.1 Mbps"
	if got != want {
		t.Fatalf("name = %q, want %q", got, want)
	}
}

func TestSourceDisplayNameUltrawideResolution(t *testing.T) {
	cases := []struct {
		width, height int
		want          string
	}{
		{3840, 1600, "SDR · 2160p · 24fps"},
		{3440, 1440, "SDR · 1440p · 24fps"},
		{2560, 1080, "SDR · 1080p · 24fps"},
		{1920, 1080, "SDR · 1080p · 24fps"},
	}
	for _, tc := range cases {
		got := sourceDisplayName(&store.MediaSource{FileName: "movie.mkv"}, []*store.MediaStream{{
			Type: "Video", Width: tc.width, Height: tc.height, VideoRange: "SDR", FrameRate: 24,
		}}, 0)
		if !strings.HasPrefix(got, tc.want) {
			t.Errorf("%dx%d name = %q, want prefix %q", tc.width, tc.height, got, tc.want)
		}
	}
}

func TestSourceDisplayNameUsesYAMLPatterns(t *testing.T) {
	s := &store.MediaSource{
		FileName: "剧名.2024.S01E01.1080p.WEB-DL.B-Global.H.264.AAC2.0-Amor压制组.mkv",
		Size:     598_000_000,
	}
	streams := []*store.MediaStream{{
		Type: "Video", Height: 1080, VideoRange: "SDR",
	}}
	got := sourceDisplayName(s, streams, 5_119_000)
	if !strings.Contains(got, "B-Global") || !strings.HasSuffix(got, " · B-Global · Amor压制组") {
		t.Fatalf("name = %q", got)
	}
}

func TestSourceDisplayNameWithoutProbeKeepsFileName(t *testing.T) {
	s := &store.MediaSource{
		FileName: "Netflix.WEB-DL.H.264.8bit.AAC2.0-MWeb.mkv",
		Size:     598_000_000,
	}
	got := sourceDisplayName(s, nil, 0)
	want := "Netflix.WEB-DL.H.264.8bit.AAC2.0-MWeb.mkv · Netflix · MWeb"
	if got != want {
		t.Fatalf("name = %q, want %q", got, want)
	}
}

func TestFormatSourceNameCustomCompact(t *testing.T) {
	s := &store.MediaSource{
		FileName: "Netflix.WEB-DL.H.264.8bit.AAC2.0-MWeb.mkv",
		Size:     598_000_000,
	}
	streams := []*store.MediaStream{{
		Type: "Video", Height: 1080, VideoRange: "SDR", FrameRate: 29,
	}}
	f := normalizeSourceNameFormat(sourceNameFormat{
		Fields:    []string{"resolution", "range", "bitrate", "platform", "group"},
		Separator: " | ",
		Compact:   true,
	})
	got := formatSourceName(f, s, streams, 5_119_000)
	want := "1080p | SDR | 5.1M | Netflix | MWeb"
	if got != want {
		t.Fatalf("name = %q, want %q", got, want)
	}
}

func TestSourceNameFormatAPI(t *testing.T) {
	f := newUserFixture(t)
	lib, err := f.env.db.UpsertLibrary("电影", "/strm", "movies")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.env.db.UpsertItem(&store.Item{
		ID: "m1", LibraryID: lib.ID, ParentID: lib.ID, Type: store.TypeMovie,
		Name: "电影", SortName: "电影",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.env.db.UpsertMediaSource(&store.MediaSource{
		ID: "src1", ItemID: "m1", StrmPath: "/strm/m1.strm", URL: "http://x/m1",
		Container: "mkv", FileName: "Netflix.WEB-DL.H.264.8bit.AAC2.0-MWeb.mkv",
		VersionName: "1080p · H.264", Size: 598_000_000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.env.db.SaveProbeSuccess("src1", "m1", []store.MediaStream{
		{Index: 0, Type: "Video", Codec: "h264", Height: 1080, VideoRange: "SDR", FrameRate: 29},
	}, 0, 0); err != nil {
		t.Fatal(err)
	}

	rr := f.do(http.MethodPut, "/web/api/source-name-format", map[string]any{
		"Format": map[string]any{
			"Fields":    []string{"resolution", "range", "platform", "group"},
			"Separator": " | ",
			"Compact":   true,
		},
	}, f.adminTok)
	if rr.Code != http.StatusOK {
		t.Fatalf("put = %d: %s", rr.Code, rr.Body.String())
	}

	rr = f.do(http.MethodPost, "/Items/m1/PlaybackInfo", map[string]any{}, f.adminTok)
	if rr.Code != http.StatusOK {
		t.Fatalf("playback = %d: %s", rr.Code, rr.Body.String())
	}
	var info struct {
		MediaSources []struct {
			Name string `json:"Name"`
		} `json:"MediaSources"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if len(info.MediaSources) != 1 || info.MediaSources[0].Name != "1080p | SDR | Netflix | MWeb" {
		t.Fatalf("name = %+v", info.MediaSources)
	}

	// 取消全部字段并保存：应保留空 Fields（默认文件名），刷新后不回退默认预设。
	rr = f.do(http.MethodPut, "/web/api/source-name-format", map[string]any{
		"Format": map[string]any{
			"Fields":    []string{},
			"Separator": " · ",
			"Compact":   false,
		},
	}, f.adminTok)
	if rr.Code != http.StatusOK {
		t.Fatalf("put empty = %d: %s", rr.Code, rr.Body.String())
	}
	var saved sourceNameFormatResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Format.Fields) != 0 {
		t.Fatalf("format after save = %+v, want empty Fields", saved.Format)
	}
	f.env.api.loadSourceNameFormat()
	rr = f.do(http.MethodGet, "/web/api/source-name-format", nil, f.adminTok)
	if err := json.Unmarshal(rr.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Format.Fields) != 0 {
		t.Fatalf("format after reload = %+v, want empty Fields", saved.Format)
	}

	rr = f.do(http.MethodPost, "/Items/m1/PlaybackInfo", map[string]any{}, f.adminTok)
	if err := json.Unmarshal(rr.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	wantName := "Netflix.WEB-DL.H.264.8bit.AAC2.0-MWeb.mkv"
	if len(info.MediaSources) != 1 || info.MediaSources[0].Name != wantName {
		t.Fatalf("name with empty Fields = %+v, want %q", info.MediaSources, wantName)
	}
}
