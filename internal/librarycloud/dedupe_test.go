package librarycloud

import "testing"

func TestDedupeKeyFromRelativePathMovie(t *testing.T) {
	key := DedupeKeyFromRelativePath("movies/The Matrix (1999) - 1080p.mp4")
	if key != "movie|the matrix|1999" {
		t.Fatalf("got %q", key)
	}
}

func TestDedupeKeyFromRelativePathTV(t *testing.T) {
	key := DedupeKeyFromRelativePath("tv/Show Name (2020)/Season 01/Show Name (2020) S01E03 - 1080p.mp4")
	if key != "tv|show name|2020|S01E03" {
		t.Fatalf("got %q", key)
	}
}
