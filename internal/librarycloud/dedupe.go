package librarycloud

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	movieTitleYear = regexp.MustCompile(`^(.+?)\s*\((\d{4})\)\s*$`)
	tvSeasonEp     = regexp.MustCompile(`(?i)S(\d{1,2})E(\d{1,3})`)
	versionSuffix  = regexp.MustCompile(`^ - (\[(.+?)\]|(.+))$`)
	yearInTitle    = regexp.MustCompile(`\((19|20)\d{2}\)`)
)

func normalizeTitle(title string) string {
	cleaned := regexp.MustCompile(`[^\w\s]`).ReplaceAllString(strings.ToLower(title), "")
	cleaned = regexp.MustCompile(`\s+`).ReplaceAllString(cleaned, " ")
	cleaned = regexp.MustCompile(`\band\b`).ReplaceAllString(cleaned, " ")
	return strings.TrimSpace(regexp.MustCompile(`\s+`).ReplaceAllString(cleaned, " "))
}

func stripVersionSuffix(stem string) string {
	stem = strings.TrimSpace(stem)
	sep := strings.LastIndex(stem, " - ")
	if sep > 0 && versionSuffix.MatchString(stem[sep:]) {
		return strings.TrimSpace(stem[:sep])
	}
	return stem
}

// DedupeKeyFromRelativePath derives a stable key from a path under media/movies or media/tv.
// rel is like "movies/Title (2020) - 1080p.mp4" or "tv/Show/Season 01/Show S01E01 - 1080p.mp4".
func DedupeKeyFromRelativePath(rel string) string {
	rel = filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(rel), "/"))
	parts := strings.Split(rel, "/")
	if len(parts) < 2 {
		return ""
	}
	kind := strings.ToLower(parts[0])
	basename := stripVersionSuffix(strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel)))

	switch kind {
	case "movies":
		if m := movieTitleYear.FindStringSubmatch(basename); len(m) == 3 {
			return "movie|" + normalizeTitle(m[1]) + "|" + m[2]
		}
		if len(parts) >= 3 {
			folder := stripVersionSuffix(parts[1])
			if m := movieTitleYear.FindStringSubmatch(folder); len(m) == 3 {
				return "movie|" + normalizeTitle(m[1]) + "|" + m[2]
			}
		}
		return "movie|" + normalizeTitle(basename) + "|"
	case "tv":
		if loc := tvSeasonEp.FindStringSubmatchIndex(basename); loc != nil {
			showPart := strings.TrimSpace(basename[:loc[0]])
			showPart = yearInTitle.ReplaceAllString(showPart, "")
			showPart = strings.TrimSpace(showPart)
			season := basename[loc[2]:loc[3]]
			ep := basename[loc[4]:loc[5]]
			y := ""
			if ym := yearInTitle.FindStringSubmatch(showPart); len(ym) > 0 {
				// year embedded in show segment before SxxExx
			}
			if ym := regexp.MustCompile(`\((19|20)\d{2}\)`).FindStringSubmatch(basename[:loc[0]]); len(ym) > 0 {
				y = ym[0][1 : len(ym[0])-1]
				y = strings.Trim(y, "()")
			}
			key := "tv|" + normalizeTitle(showPart) + "|"
			if y != "" {
				key += y + "|"
			}
			return key + "S" + season + "E" + ep
		}
		return "tv|" + normalizeTitle(basename) + "|"
	default:
		return ""
	}
}

// DedupeKeyFromAbsolutePath maps a scanned file path to the same key space when possible.
func DedupeKeyFromAbsolutePath(abs string) string {
	abs = filepath.Clean(abs)
	base := filepath.Base(abs)
	stem := stripVersionSuffix(strings.TrimSuffix(base, filepath.Ext(base)))

	if tvSeasonEp.MatchString(stem) {
		// Infer tv/movies from episode pattern vs movie title year.
		if movieTitleYear.MatchString(stem) && !tvSeasonEp.MatchString(stem) {
			return DedupeKeyFromRelativePath(filepath.ToSlash(filepath.Join("movies", base)))
		}
		dir := filepath.Dir(abs)
		show := filepath.Base(dir)
		if strings.HasPrefix(strings.ToLower(filepath.Base(filepath.Dir(dir))), "season") ||
			strings.EqualFold(filepath.Base(filepath.Dir(dir)), "tv") {
			show = filepath.Base(filepath.Dir(dir))
			if strings.EqualFold(show, "tv") {
				show = filepath.Base(dir)
			}
		}
		rel := filepath.Join("tv", show, filepath.Base(dir), base)
		if k := DedupeKeyFromRelativePath(filepath.ToSlash(rel)); k != "" {
			return k
		}
	}
	if m := movieTitleYear.FindStringSubmatch(stem); len(m) == 3 {
		return "movie|" + normalizeTitle(m[1]) + "|" + m[2]
	}
	return DedupeKeyFromRelativePath(filepath.ToSlash(filepath.Join("movies", base)))
}

// RelativeUnderMediaPrefix returns the object path relative to media/ (movies/... or tv/...).
func RelativeUnderMediaPrefix(objectName, prefix string) string {
	objectName = filepath.ToSlash(objectName)
	prefix = filepath.ToSlash(prefix)
	if !strings.HasPrefix(objectName, prefix) {
		return ""
	}
	rel := strings.TrimPrefix(objectName, prefix)
	if !strings.HasPrefix(rel, "movies/") && !strings.HasPrefix(rel, "tv/") {
		return ""
	}
	if strings.HasSuffix(rel, "/") {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(rel))
	switch ext {
	case ".mp4", ".mkv", ".mov", ".m4v", ".webm":
		return rel
	default:
		return ""
	}
}

func isMediaFileName(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".mp4", ".mkv", ".mov", ".m4v", ".webm":
		return true
	default:
		return false
	}
}

// WalkLocalMedia collects dedupe_key -> absolute path for files under roots (.../movies, .../tv).
func WalkLocalMedia(roots []string) map[string]string {
	out := make(map[string]string)
	for _, root := range roots {
		root = filepath.Clean(root)
		for _, sub := range []string{"movies", "tv"} {
			dir := filepath.Join(root, sub)
			_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() || !isMediaFileName(path) {
					return nil
				}
				key := DedupeKeyFromAbsolutePath(path)
				if key == "" {
					return nil
				}
				if prev, ok := out[key]; !ok || preferPath(path, prev) {
					out[key] = path
				}
				return nil
			})
		}
	}
	return out
}

func preferPath(a, b string) bool {
	// Prefer shallower / shorter paths (flat GCS-style over deep archive folders).
	return len(filepath.Dir(a)) <= len(filepath.Dir(b))
}
