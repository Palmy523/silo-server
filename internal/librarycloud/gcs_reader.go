package librarycloud

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/storage"
)

// gcsReadSeeker streams a GCS object with Read, Seek, and ReadAt for HTTP range serving.
type gcsReadSeeker struct {
	ctx    context.Context
	client *storage.Client
	handle *storage.ObjectHandle
	name   string
	size   int64
	mod    time.Time
	etag   string

	mu     sync.Mutex
	offset int64
	reader io.ReadCloser
}

func openGCSReadSeeker(ctx context.Context, cfg Config, object string) (*gcsReadSeeker, error) {
	object = strings.TrimSpace(object)
	if cfg.Bucket == "" || object == "" {
		return nil, fmt.Errorf("library cloud: bucket or object not configured")
	}
	client, err := storage.NewClient(ctx)
	if err != nil {
		return nil, err
	}
	handle := client.Bucket(cfg.Bucket).Object(object)
	attrs, err := handle.Attrs(ctx)
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &gcsReadSeeker{
		ctx:    ctx,
		client: client,
		handle: handle,
		name:   object,
		size:   attrs.Size,
		mod:    attrs.Updated,
		etag:   attrs.Etag,
	}, nil
}

func (g *gcsReadSeeker) Name() string {
	if g == nil {
		return ""
	}
	return filepath.Base(g.name)
}

func (g *gcsReadSeeker) Size() int64 {
	if g == nil {
		return 0
	}
	return g.size
}

func (g *gcsReadSeeker) ModTime() time.Time {
	if g == nil {
		return time.Time{}
	}
	return g.mod
}

func (g *gcsReadSeeker) EntityTag() string {
	if g == nil || g.etag == "" {
		return ""
	}
	return `"gcs-` + g.etag + `"`
}

func (g *gcsReadSeeker) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	var err error
	if g.reader != nil {
		err = g.reader.Close()
		g.reader = nil
	}
	if g.client != nil {
		if closeErr := g.client.Close(); err == nil {
			err = closeErr
		}
		g.client = nil
	}
	return err
}

func (g *gcsReadSeeker) Read(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.reader == nil {
		if err := g.openRangeLocked(g.offset); err != nil {
			return 0, err
		}
	}
	n, err := g.reader.Read(p)
	g.offset += int64(n)
	return n, err
}

func (g *gcsReadSeeker) Seek(offset int64, whence int) (int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = g.offset + offset
	case io.SeekEnd:
		abs = g.size + offset
	default:
		return 0, fmt.Errorf("invalid whence %d", whence)
	}
	if abs < 0 {
		return 0, fmt.Errorf("negative seek position")
	}
	if abs > g.size {
		abs = g.size
	}
	if g.reader != nil {
		_ = g.reader.Close()
		g.reader = nil
	}
	g.offset = abs
	return abs, nil
}

func (g *gcsReadSeeker) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= g.size {
		return 0, io.EOF
	}
	length := int64(len(p))
	if off+length > g.size {
		length = g.size - off
	}
	rc, err := g.handle.NewRangeReader(g.ctx, off, length)
	if err != nil {
		return 0, err
	}
	defer rc.Close()
	return io.ReadFull(rc, p[:length])
}

func (g *gcsReadSeeker) openRangeLocked(offset int64) error {
	if offset >= g.size {
		return io.EOF
	}
	length := g.size - offset
	rc, err := g.handle.NewRangeReader(g.ctx, offset, length)
	if err != nil {
		return err
	}
	g.reader = rc
	g.offset = offset
	return nil
}

func objectExists(ctx context.Context, cfg Config, object string) bool {
	object = strings.TrimSpace(object)
	if cfg.Bucket == "" || object == "" {
		return false
	}
	client, err := storage.NewClient(ctx)
	if err != nil {
		return false
	}
	defer client.Close()
	_, err = client.Bucket(cfg.Bucket).Object(object).Attrs(ctx)
	return err == nil
}
