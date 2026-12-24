package librarycloud

import (
	"path/filepath"
	"strings"
)

// movieBasicsFromRelativePath extracts display title and year from a GCS-relative
// path (movies/Folder/Folder.mp4). Uses the parent folder when the filename omits a year.
func movieBasicsFromRelativePath(rel string) (title string, year int) {
	rel = filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(rel), "/"))
	parts := strings.Split(rel, "/")
	if len(parts) < 2 || strings.ToLower(parts[0]) != "movies" {
		return "", 0
	}
	base := stripVersionSuffix(strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel)))
	if m := movieTitleYear.FindStringSubmatch(base); len(m) == 3 {
		y, _ := parseYear(m[2])
		return strings.TrimSpace(m[1]), y
	}
	if len(parts) >= 3 {
		folder := stripVersionSuffix(parts[1])
		if m := movieTitleYear.FindStringSubmatch(folder); len(m) == 3 {
			y, _ := parseYear(m[2])
			return strings.TrimSpace(m[1]), y
		}
		if folder != "" {
			return folder, 0
		}
	}
	if base != "" {
		return base, 0
	}
	return "", 0
}
