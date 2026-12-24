package librarycloud

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"cloud.google.com/go/storage"
	"github.com/Silo-Server/silo-server/internal/models"
	"golang.org/x/oauth2/google"
)

// ProbeTargetResolver maps catalog paths to something ffprobe can read (local path or signed GCS URL).
type ProbeTargetResolver struct {
	cfg  Config
	repo *Repository
}

func NewProbeTargetResolver(cfg Config, repo *Repository) *ProbeTargetResolver {
	return &ProbeTargetResolver{cfg: cfg, repo: repo}
}

func (r *ProbeTargetResolver) ResolveProbeTarget(ctx context.Context, file *models.MediaFile) (target string, cleanup func(), err error) {
	cleanup = func() {}
	if file == nil {
		return "", cleanup, fmt.Errorf("nil media file")
	}
	if r == nil {
		return file.FilePath, cleanup, nil
	}

	catalogPath := filepath.Clean(file.FilePath)
	alias := r.lookupAlias(ctx, catalogPath)

	tryLocal := func(p string) (string, bool) {
		p = filepath.Clean(p)
		if p == "" {
			return "", false
		}
		st, statErr := os.Stat(p)
		if statErr != nil || st.IsDir() {
			return "", false
		}
		return p, true
	}

	if alias != nil {
		if p, ok := tryLocal(alias.LocalPath); ok {
			return p, cleanup, nil
		}
		if p, ok := tryLocal(alias.CloudPath); ok {
			return p, cleanup, nil
		}
	}
	if p, ok := tryLocal(catalogPath); ok {
		return p, cleanup, nil
	}

	object := ""
	if alias != nil {
		object = alias.GCSObject
	}
	if object == "" && r.cfg.NativeStream {
		return "", cleanup, fmt.Errorf("no local or GCS object for %s", catalogPath)
	}
	if object == "" {
		return file.FilePath, cleanup, nil
	}
	url, signErr := signedGCSGETURL(ctx, r.cfg, object)
	if signErr != nil {
		return "", cleanup, signErr
	}
	return url, cleanup, nil
}

func (r *ProbeTargetResolver) lookupAlias(ctx context.Context, catalogPath string) *AliasRow {
	if r.repo == nil {
		return nil
	}
	alias, err := r.repo.LookupByPath(ctx, catalogPath)
	if err == nil && alias != nil {
		return alias
	}
	key := DedupeKeyFromAbsolutePath(catalogPath)
	if key == "" {
		return nil
	}
	alias, err = r.repo.LookupByDedupeKey(ctx, key)
	if err != nil {
		return nil
	}
	return alias
}

func signedGCSGETURL(ctx context.Context, cfg Config, object string) (string, error) {
	object = filepath.ToSlash(object)
	if cfg.Bucket == "" || object == "" {
		return "", fmt.Errorf("library cloud: bucket or object missing")
	}
	credPath := os.Getenv("GOOGLE_APPLICATION_CREDENTIALS")
	if credPath == "" {
		return "", fmt.Errorf("GOOGLE_APPLICATION_CREDENTIALS not set")
	}
	raw, err := os.ReadFile(credPath)
	if err != nil {
		return "", err
	}
	cfgJWT, err := google.JWTConfigFromJSON(raw, storage.ScopeReadOnly)
	if err != nil {
		return "", err
	}
	if cfgJWT.Email == "" || len(cfgJWT.PrivateKey) == 0 {
		return "", fmt.Errorf("service account credentials missing email or private key")
	}
	return storage.SignedURL(cfg.Bucket, object, &storage.SignedURLOptions{
		GoogleAccessID: cfgJWT.Email,
		PrivateKey:     cfgJWT.PrivateKey,
		Method:         "GET",
		Expires:        time.Now().Add(45 * time.Minute),
		Scheme:         storage.SigningSchemeV4,
	})
}
