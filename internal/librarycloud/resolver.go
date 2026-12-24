package librarycloud

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5"

	"github.com/Silo-Server/silo-server/internal/models"
)

// Resolver picks a readable filesystem path for playback (local archive first).
type Resolver struct {
	cfg  Config
	repo *Repository
}

func NewResolver(cfg Config, repo *Repository) *Resolver {
	return &Resolver{cfg: cfg, repo: repo}
}

func (r *Resolver) Resolve(ctx context.Context, file *models.MediaFile) (string, error) {
	if file == nil {
		return "", errors.New("nil media file")
	}
	catalogPath := filepath.Clean(file.FilePath)
	if catalogPath == "" {
		return "", errors.New("empty file path")
	}

	var alias *AliasRow
	var err error
	if r.repo != nil {
		alias, err = r.repo.LookupByPath(ctx, catalogPath)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
		if alias == nil {
			key := DedupeKeyFromAbsolutePath(catalogPath)
			if key != "" {
				alias, err = r.repo.LookupByDedupeKey(ctx, key)
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return "", err
				}
			}
		}
	}

	try := func(p string) (string, bool) {
		p = filepath.Clean(p)
		if p == "" {
			return "", false
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
		return "", false
	}

	if alias != nil {
		if p, ok := try(alias.LocalPath); ok {
			return p, nil
		}
		if p, ok := try(alias.CloudPath); ok {
			return p, nil
		}
		if r.cfg.NativeStream && alias.GCSObject != "" && objectExists(ctx, r.cfg, alias.GCSObject) {
			return catalogPath, nil
		}
	}

	if p, ok := try(catalogPath); ok {
		return p, nil
	}
	if alias != nil && r.cfg.NativeStream && alias.GCSObject != "" && objectExists(ctx, r.cfg, alias.GCSObject) {
		return catalogPath, nil
	}
	return "", os.ErrNotExist
}
