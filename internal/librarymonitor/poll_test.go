package librarymonitor

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClassify9pIsPolled(t *testing.T) {
	class := classifyFSType(0x01021997)
	if class.Name != fsName9p || class.Support != fsPolled {
		t.Fatalf("9p class = %+v, want polled 9p", class)
	}
	if got := classifyFSType(0x6969).Support; got != fsUnsupported {
		t.Fatalf("NFS support = %v, want unsupported", got)
	}
}

func TestPollReportsSettledFileAndDelete(t *testing.T) {
	root := t.TempDir()
	movie := filepath.Join(root, "Movie")
	mkdirs(t, root, "Movie")
	video := filepath.Join(movie, "movie.mkv")
	writeFile(t, video, "full")

	b := newPollBackend(quietLogger(), time.Hour)
	t.Cleanup(func() { _ = b.Close() })
	if err := b.AddRoot(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if n := b.Directories(root); n != 2 {
		t.Fatalf("directories = %d, want 2", n)
	}
	b.pollOnce()
	if ev := collectPollEvents(b); len(ev) != 0 {
		t.Fatalf("baseline poll emitted %v", ev)
	}

	extra := filepath.Join(movie, "extra.mkv")
	writeFile(t, extra, "new")
	b.pollOnce()
	if ev := collectPollEvents(b); len(ev) != 0 {
		t.Fatalf("first sight emitted %v", ev)
	}
	b.pollOnce()
	ev := collectPollEvents(b)
	if len(ev) != 1 || ev[0].Kind != EventCloseWrite || ev[0].Name != "extra.mkv" {
		t.Fatalf("settled poll = %+v, want one close_write extra.mkv", ev)
	}
	b.pollOnce()
	if ev := collectPollEvents(b); len(ev) != 0 {
		t.Fatalf("repeat poll emitted %v", ev)
	}

	if err := os.RemoveAll(movie); err != nil {
		t.Fatal(err)
	}
	b.pollOnce()
	ev = collectPollEvents(b)
	if len(ev) != 1 || ev[0].Kind != EventDelete || !ev[0].IsDir || ev[0].Name != "Movie" {
		t.Fatalf("delete poll = %+v, want one directory delete Movie", ev)
	}
}

func TestPollWaitsForAFileToStopGrowing(t *testing.T) {
	root := t.TempDir()
	b := newPollBackend(quietLogger(), time.Hour)
	t.Cleanup(func() { _ = b.Close() })
	if err := b.AddRoot(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	video := filepath.Join(root, "movie.mkv")
	writeFile(t, video, "aa")
	b.pollOnce()
	writeFile(t, video, "aaaa")
	b.pollOnce()
	if ev := collectPollEvents(b); len(ev) != 0 {
		t.Fatalf("growing file emitted %v", ev)
	}
	b.pollOnce()
	ev := collectPollEvents(b)
	if len(ev) != 1 || ev[0].Kind != EventCloseWrite || ev[0].Name != "movie.mkv" {
		t.Fatalf("settled growing file = %+v", ev)
	}
}

func TestPollIgnoresPartialNames(t *testing.T) {
	root := t.TempDir()
	b := newPollBackend(quietLogger(), time.Hour)
	t.Cleanup(func() { _ = b.Close() })
	if err := b.AddRoot(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "movie.mkv.part"), "partial")
	b.pollOnce()
	b.pollOnce()
	if ev := collectPollEvents(b); len(ev) != 0 {
		t.Fatalf("partial file emitted %v", ev)
	}
}

func TestPollKeepsChildrenWhenADirectoryCannotBeListed(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "Season")
	mkdirs(t, root, "Season")
	video := filepath.Join(sub, "episode.mkv")
	writeFile(t, video, "ep")
	b := newPollBackend(quietLogger(), time.Hour)
	t.Cleanup(func() { _ = b.Close() })
	if err := b.AddRoot(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(video); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })
	if _, err := os.ReadDir(sub); err == nil {
		t.Skip("this user can still list a mode 000 directory")
	}
	b.pollOnce()
	if ev := collectPollEvents(b); len(ev) != 0 {
		t.Fatalf("unreadable directory looked like a deletion: %v", ev)
	}
	if err := os.Chmod(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	b.pollOnce()
	ev := collectPollEvents(b)
	if len(ev) != 1 || ev[0].Kind != EventDelete || ev[0].Name != "episode.mkv" {
		t.Fatalf("after the directory was readable again = %+v", ev)
	}
}

func collectPollEvents(b *pollBackend) []Event {
	var out []Event
	for {
		select {
		case ev := <-b.events:
			out = append(out, ev)
		default:
			return out
		}
	}
}
