package librarycloud

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Config enables local-first playback with GCS-backed fallbacks (Palmiterville home server).
type Config struct {
	Enabled      bool
	Bucket       string
	ObjectPrefix string // e.g. media/
	CloudMount   string // optional catalog path prefix; playback uses GCS when NativeStream is true
	LocalRoots   []string
	SyncInterval time.Duration
	ProjectID    string
	NativeStream bool // stream via GCS API instead of requiring a disk mirror
}

func LoadConfigFromEnv() Config {
	enabled := strings.EqualFold(strings.TrimSpace(os.Getenv("SILO_LIBRARY_CLOUD_ENABLED")), "true") ||
		strings.TrimSpace(os.Getenv("SILO_LIBRARY_CLOUD_ENABLED")) == "1"
	prefix := strings.TrimSpace(os.Getenv("SILO_LIBRARY_CLOUD_PREFIX"))
	if prefix == "" {
		prefix = "media/"
	}
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	// SyncInterval 0 = scan-triggered only (no periodic GCS list). Default 5m for legacy stacks.
	interval := 5 * time.Minute
	if raw := strings.TrimSpace(os.Getenv("SILO_LIBRARY_CLOUD_SYNC_SEC")); raw != "" {
		if sec, err := strconv.Atoi(raw); err == nil {
			if sec <= 0 {
				interval = 0
			} else {
				interval = time.Duration(sec) * time.Second
			}
		}
	}
	var localRoots []string
	for _, part := range strings.Split(os.Getenv("SILO_LIBRARY_LOCAL_ROOTS"), ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			localRoots = append(localRoots, part)
		}
	}
	native := true
	if raw := strings.TrimSpace(os.Getenv("SILO_LIBRARY_CLOUD_NATIVE")); raw != "" {
		native = strings.EqualFold(raw, "true") || raw == "1"
	}
	return Config{
		Enabled:      enabled,
		Bucket:       strings.TrimSpace(os.Getenv("SILO_LIBRARY_CLOUD_BUCKET")),
		ObjectPrefix: prefix,
		CloudMount:   strings.TrimSpace(os.Getenv("SILO_LIBRARY_CLOUD_MOUNT")),
		LocalRoots:   localRoots,
		SyncInterval: interval,
		ProjectID:    strings.TrimSpace(os.Getenv("GCP_PROJECT")),
		NativeStream: native,
	}
}

func (c Config) OK() bool {
	return c.Enabled && c.Bucket != ""
}
