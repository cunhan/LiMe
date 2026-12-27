package mediaimage

import (
	"path/filepath"
	"testing"
)

func TestPathKinds(t *testing.T) {
	if !IsLocal("local:/my-strm/a/poster.jpg") || IsScraped("local:/my-strm/a/poster.jpg") {
		t.Fatal("local path should not be scraped")
	}
	if !IsMedia("media:/my-strm/a/fanart.jpg") || !IsScraped("media:/my-strm/a/fanart.jpg") {
		t.Fatal("media path should be scraped")
	}
	if !IsTMDBLink("tmdb:w780/abc123.jpg") || !IsScraped("tmdb:w780/abc123.jpg") {
		t.Fatal("tmdb link should be scraped")
	}
	if !IsLegacyCache("images/0123456789abcdef01234567.jpg") || !IsScraped("images/0123456789abcdef01234567.jpg") {
		t.Fatal("legacy cache should be scraped")
	}
	if IsLegacyCache("images/abc-primary-123.jpg") || IsScraped("images/abc-primary-123.jpg") {
		t.Fatal("uploaded cover should not be scraped")
	}
}

func TestTMDBLinkRoundTrip(t *testing.T) {
	link := TMDBLink("w780", "/abcd1234.png")
	if link != "tmdb:w780/abcd1234.png" {
		t.Fatalf("link = %q", link)
	}
	size, p, ok := ParseTMDBLink(link)
	if !ok || size != "w780" || p != "/abcd1234.png" {
		t.Fatalf("parse = %q %q %v", size, p, ok)
	}
	for _, bad := range []string{"", "images/abc.jpg", "tmdb:/abc.jpg", "tmdb:w780/", "tmdb:w780/../x.jpg", "tmdb:w780/abc?x=1"} {
		if _, _, ok := ParseTMDBLink(bad); ok {
			t.Fatalf("bad link %q accepted", bad)
		}
	}
}

func TestEncodeFullPathAndFileName(t *testing.T) {
	full := `/my-strm/电影/测试/poster.jpg`
	rel := Encode(full)
	if rel != "media:/my-strm/电影/测试/poster.jpg" || FullPath(rel) != filepath.FromSlash(full) {
		t.Fatalf("encode/full = %q %q", rel, FullPath(rel))
	}
	if FullPath("local:/a/b.jpg") != filepath.FromSlash("/a/b.jpg") || FullPath("images/abc.jpg") != "" {
		t.Fatal("unexpected FullPath")
	}
	cases := []struct{ kind, ext, season, want string }{
		{"poster", ".jpg", "", "poster.jpg"},
		{"backdrop", ".png", "", "fanart.png"},
		{"logo", ".png", "", "clearlogo.png"},
		{"season", ".jpg", "1", "season01-poster.jpg"},
		{"season", ".jpg", "12", "season12-poster.jpg"},
		{"season", ".png", "0", "season-specials-poster.png"},
	}
	for _, c := range cases {
		if got := FileName(c.kind, c.ext, c.season); got != c.want {
			t.Errorf("FileName(%q,%q,%q) = %q, want %q", c.kind, c.ext, c.season, got, c.want)
		}
	}
}
