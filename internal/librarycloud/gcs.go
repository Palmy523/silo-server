package librarycloud

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"cloud.google.com/go/storage"
	"google.golang.org/api/iterator"
)

type ObjectRef struct {
	Name    string // full object name in bucket
	Rel     string // under media/: movies/... or tv/...
	Size    int64
	Updated time.Time
}

func ListMediaObjects(ctx context.Context, cfg Config) ([]ObjectRef, error) {
	return listMediaObjects(ctx, cfg, "")
}

// ListMediaObjectsUnder lists objects under media/{relPrefix} (e.g. "movies/" or "tv/").
func ListMediaObjectsUnder(ctx context.Context, cfg Config, relPrefix string) ([]ObjectRef, error) {
	return listMediaObjects(ctx, cfg, relPrefix)
}

func listMediaObjects(ctx context.Context, cfg Config, relPrefix string) ([]ObjectRef, error) {
	if cfg.Bucket == "" {
		return nil, fmt.Errorf("library cloud: bucket not configured")
	}
	client, err := storage.NewClient(ctx)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	prefix := cfg.ObjectPrefix + strings.TrimPrefix(filepath.ToSlash(relPrefix), "/")
	var out []ObjectRef
	it := client.Bucket(cfg.Bucket).Objects(ctx, &storage.Query{Prefix: prefix})
	for {
		attrs, err := it.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, err
		}
		if attrs == nil || strings.HasSuffix(attrs.Name, "/") {
			continue
		}
		rel := RelativeUnderMediaPrefix(attrs.Name, cfg.ObjectPrefix)
		if rel == "" {
			continue
		}
		out = append(out, ObjectRef{
			Name:    attrs.Name,
			Rel:     rel,
			Size:    attrs.Size,
			Updated: attrs.Updated,
		})
	}
	return out, nil
}
