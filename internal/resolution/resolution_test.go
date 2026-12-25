package resolution

import "testing"

func TestEffectiveHeightAndLabel(t *testing.T) {
	cases := []struct {
		name          string
		width, height int
		wantEff       int
		wantLabel     string
	}{
		{"8K 16:9", 7680, 4320, 4320, "4320p"},
		{"4K 16:9", 3840, 2160, 2160, "2160p"},
		{"4K ultrawide 2.40:1", 3840, 1600, 2160, "2160p"},
		{"DCI 4K scope 2.39:1", 4096, 1716, 2160, "2160p"},
		{"4K ultrawide 2.37:1", 3840, 1620, 2160, "2160p"},
		{"QHD 16:9", 2560, 1440, 1440, "1440p"},
		{"21:9 QHD", 3440, 1440, 1440, "1440p"},
		{"32:9 4K wide", 3840, 1080, 1440, "1440p"},
		{"FHD 16:9", 1920, 1080, 1080, "1080p"},
		{"2.37:1 1080p ultrawide", 2560, 1080, 1080, "1080p"},
		{"32:9 720p wide", 2560, 720, 1080, "1080p"},
		{"HD 16:9", 1280, 720, 720, "720p"},
		{"SD 4:3 PAL", 720, 576, 576, "576p"},
		{"SD 16:9", 854, 480, 480, "480p"},
		{"narrow 4:3 1080", 1440, 1080, 1080, "1080p"},
		{"width only 3840", 3840, 0, 2160, "2160p"},
		{"height only 1080", 0, 1080, 1080, "1080p"},
		{"unknown", 0, 0, 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EffectiveHeight(tc.width, tc.height); got != tc.wantEff {
				t.Errorf("EffectiveHeight(%d,%d) = %d, want %d", tc.width, tc.height, got, tc.wantEff)
			}
			if got := Label(tc.width, tc.height); got != tc.wantLabel {
				t.Errorf("Label(%d,%d) = %q, want %q", tc.width, tc.height, got, tc.wantLabel)
			}
		})
	}
}

func TestScoreOrdersUltrawideCorrectly(t *testing.T) {
	if Score(3840, 1600) <= Score(1920, 1080) {
		t.Fatal("4K ultrawide should outrank 1080p")
	}
	if Score(3440, 1440) <= Score(1920, 1080) {
		t.Fatal("21:9 QHD should outrank 1080p")
	}
	if Score(2560, 1080) != Score(1920, 1080) {
		t.Fatal("2.37:1 1080p ultrawide should match 1080p")
	}
	if Score(0, 0) != 0 {
		t.Fatal("unknown resolution should score 0")
	}
}
