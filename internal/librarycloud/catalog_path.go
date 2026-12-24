package librarycloud

import (
	"path/filepath"
	"strings"
)

// CatalogPath is the stable media_files.file_path for a GCS object under media/.
func (c Config) CatalogPath(rel string) string {
	rel = filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(rel), "/"))
	root := strings.TrimSpace(c.CloudMount)
	if root == "" {
		root = "/cloud"
	}
	return filepath.Join(root, filepath.FromSlash(rel))
}
