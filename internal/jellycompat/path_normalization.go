package jellycompat

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

type requestContextKey string

const originalPathKey requestContextKey = "jellycompat_original_path"

var compatPathSegments = map[string]string{
	compatThemeAudioLower: compatThemeAudio,
	compatThemeUniversal:  compatThemeUniversal,

	"system":             "System",
	"info":               "Info",
	"public":             "Public",
	"branding":           "Branding",
	"configuration":      "Configuration",
	"quickconnect":       "QuickConnect",
	"enabled":            "Enabled",
	"users":              "Users",
	"authenticatebyname": "AuthenticateByName",
	"me":                 "Me",
	"views":              "Views",
	"items":              "Items",
	"latest":             "Latest",
	"suggestions":        "Suggestions",
	"similar":            "Similar",
	"thememedia":         "ThemeMedia",
	"themesongs":         "ThemeSongs",
	"specialfeatures":    "SpecialFeatures",
	"intros":             "Intros",
	"download":           "Download",
	"images":             "Images",
	"primary":            "Primary",
	"backdrop":           "Backdrop",
	"logo":               "Logo",
	"genres":             "Genres",
	"shows":              "Shows",
	"seasons":            "Seasons",
	"episodes":           "Episodes",
	"nextup":             "NextUp",
	"useritems":          "UserItems",
	"resume":             "Resume",
	"userdata":           "UserData",
	"userviews":          "UserViews",
	"userfavoriteitems":  "UserFavoriteItems",
	"userplayeditems":    "UserPlayedItems",
	"favoriteitems":      "FavoriteItems",
	"playeditems":        "PlayedItems",
	"search":             "Search",
	"hints":              "Hints",
	"sessions":           "Sessions",
	"capabilities":       "Capabilities",
	"full":               "Full",
	"videos":             "Videos",
	"hls":                "hls",
	"subtitles":          "Subtitles",
	"logout":             "Logout",
	"playing":            "Playing",
	"progress":           "Progress",
	"stopped":            "Stopped",
	"ping":               "Ping",
	"filters":            "Filters",
	"filters2":           "Filters2",
	"additionalparts":    "AdditionalParts",
	"collections":        "Collections",
	"mediasegments":      "MediaSegments",
	"episode":            "Episode",
	"timestamps":         "Timestamps",
	"introtimestamps":    "IntroTimestamps",
	"playback":           "Playback",
	"bitratetest":        "BitrateTest",
	"playbackinfo":       "PlaybackInfo",
	"displaypreferences": "DisplayPreferences",
	"persons":            "Persons",
	"studios":            "Studios",
	"movies":             "Movies",
	"recommendations":    "Recommendations",
	"groupingoptions":    "GroupingOptions",
	"library":            "Library",
	"virtualfolders":     "VirtualFolders",
	"socket":             "socket",
	"web":                "web",
	"audio-v2":           "audio-v2",
	"remux-v1":           "remux-v1",
	"remux-ts-v1":        "remux-ts-v1",
	"activeencodings":    "ActiveEncodings",
	"clientlog":          "ClientLog",
	"document":           "Document",
	"media":              "Media",
	"updated":            "Updated",
}

func normalizeCompatPathMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// StripSlashes runs first and, inside a chi router, leaves the stripped
		// path in RoutePath, which chi then matches instead of r.URL.Path.
		// Without this, "/items/" (jellyfin-roku's search) would route as
		// "/items" and 404.
		if rctx := chi.RouteContext(r.Context()); rctx != nil && rctx.RoutePath != "" {
			rctx.RoutePath = canonicalizeCompatPath(rctx.RoutePath)
		}
		normalized := canonicalizeCompatPath(r.URL.Path)
		// StripSlashes records the pre-canonical path on the chi context, and
		// chi matches that RoutePath instead of URL.Path. A Moonfin request to
		// /items/ therefore stayed /items and never reached GET /Items.
		rctx := chi.RouteContext(r.Context())
		routePath := ""
		if rctx != nil {
			routePath = rctx.RoutePath
		}
		if normalized == r.URL.Path && (routePath == "" || routePath == normalized) && (r.URL.RawPath == "" || r.URL.RawPath == normalized) {
			next.ServeHTTP(w, r)
			return
		}

		if rctx != nil {
			rctx.RoutePath = normalized
		}
		ctx := context.WithValue(r.Context(), originalPathKey, r.URL.Path)
		clone := r.Clone(ctx)
		urlCopy := *clone.URL
		urlCopy.Path = normalized
		urlCopy.RawPath = normalized
		clone.URL = &urlCopy
		next.ServeHTTP(w, clone)
	})
}

func canonicalizeCompatPath(path string) string {
	if strings.HasPrefix(path, "/api/v2/artwork/") {
		return path
	}
	if path == "" || path == "/" {
		return path
	}

	parts := strings.Split(path, "/")
	if len(parts) > 1 {
		switch strings.ToLower(parts[1]) {
		case "emby", "jellyfin":
			parts = append([]string{""}, parts[2:]...)
		}
	}
	// Match these routes as whole paths: their words can also be opaque IDs
	// or names (for example /DisplayPreferences/list or a genre called
	// "connect"), whose case must not change.
	switch strings.ToLower(strings.Join(parts, "/")) {
	case "/localization/cultures":
		return "/Localization/Cultures"
	case "/syncplay/list":
		return "/SyncPlay/List"
	case "/plugins":
		return "/Plugins"
	case "/packages":
		return "/Packages"
	case "/branding/css":
		return "/Branding/Css"
	case "/branding/css.css":
		return "/Branding/Css.css"
	case "/quickconnect/initiate":
		return "/QuickConnect/Initiate"
	case "/quickconnect/connect":
		return "/QuickConnect/Connect"
	case "/quickconnect/authorize":
		return "/QuickConnect/Authorize"
	case "/users/authenticatewithquickconnect":
		return "/Users/AuthenticateWithQuickConnect"
	case "/library/mediafolders":
		return compatMediaFoldersPath
	}
	for i := 1; i < len(parts); i++ {
		part := parts[i]
		if part == "" {
			continue
		}
		// The {displayPreferencesId} in /DisplayPreferences/{id} is a
		// case-sensitive storage key, so it keeps its case even when it reads
		// like a route word.
		if i == 2 && strings.EqualFold(parts[1], "displaypreferences") {
			continue
		}
		// LocalTrailers is matched only in its route position,
		// /Items/{id}/LocalTrailers, so a DisplayPreferences id or other
		// opaque value that happens to read "localtrailers" keeps its case.
		if i >= 3 && strings.EqualFold(part, "localtrailers") && strings.EqualFold(parts[i-2], "items") {
			parts[i] = "LocalTrailers"
			continue
		}
		// AdditionalParts likewise, only as /Videos/{id}/AdditionalParts.
		if i >= 3 && strings.EqualFold(part, "additionalparts") && strings.EqualFold(parts[i-2], "videos") {
			parts[i] = "AdditionalParts"
			continue
		}
		parts[i] = canonicalizeCompatSegment(part)
	}
	normalized := strings.Join(parts, "/")
	// Moonfin requests "/Items/" (trailing slash). Chi will not match that to
	// GET /Items, so the library query 404s. Leave the web root alone; /web is
	// a directory redirect.
	if len(normalized) > 1 && strings.HasSuffix(normalized, "/") && !strings.HasPrefix(normalized, "/web/") {
		normalized = strings.TrimRight(normalized, "/")
	}
	return normalized
}

func canonicalizeCompatSegment(segment string) string {
	lower := strings.ToLower(segment)
	if mapped, ok := compatPathSegments[lower]; ok {
		return mapped
	}
	if lower == "master.m3u8" {
		return lower
	}
	if strings.HasPrefix(lower, "stream.") {
		return lower
	}
	return segment
}

func originalPathFromContext(ctx context.Context) string {
	path, _ := ctx.Value(originalPathKey).(string)
	return path
}
