package scanner

import "testing"

func TestCollectStaleRemovedPathFileIDsSkipsGCSIndex(t *testing.T) {
	files := []scanPresence{
		{ID: 1, FilePath: "/cloud/movies/Foo (2000)/Foo.mp4", ProbeSource: "gcs_index"},
		{ID: 2, FilePath: "/mnt/media/movies/Bar (2001)/Bar.mp4", ProbeSource: "local"},
	}
	seen := map[string]bool{"/mnt/media/movies/Bar (2001)/Bar.mp4": true}
	ids := collectStaleRemovedPathFileIDs(files, seen, []string{"/mnt/media/movies"})
	if len(ids) != 0 {
		t.Fatalf("expected no stale deletes, got ids=%v", ids)
	}
}

func TestIsGCSIndexedVirtualFile(t *testing.T) {
	if !isGCSIndexedVirtualFile("gcs_index", "") {
		t.Fatal("gcs_index should be virtual")
	}
	if isGCSIndexedVirtualFile("local", "/mnt/media/movies/Bar.mp4") {
		t.Fatal("local probe should not be virtual")
	}
	if !isGCSIndexedVirtualFile("", "/cloud/tv/Show/S01E01.mkv") {
		t.Fatal("cloud tv path should be virtual")
	}
}
