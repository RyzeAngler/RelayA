// Package quota observes an explicitly configured, read-only local quota feed.
package quota

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

type FileObserver struct{ path string }

func NewFileObserver(path string) (*FileObserver, error) {
	if path != "" && !filepath.IsAbs(path) {
		return nil, errors.New("local quota feed path must be absolute")
	}
	return &FileObserver{path: path}, nil
}
func (o *FileObserver) ObserveQuotas(ctx context.Context) (_ []usage.QuotaPoolSnapshot, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if o.path == "" {
		return nil, errors.New("no local quota feed is configured")
	}
	file, err := os.Open(o.path)
	if err != nil {
		return nil, fmt.Errorf("read local quota feed: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	var payload struct {
		Pools []usage.QuotaPoolSnapshot `json:"pools"`
	}
	decoder := json.NewDecoder(io.LimitReader(file, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode local quota feed: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, errors.New("quota feed must contain a single object")
	}
	for i := range payload.Pools {
		v := &payload.Pools[i]
		if v.Provider == "" || v.PoolName == "" || v.RemainingPercent == nil || *v.RemainingPercent < 0 || *v.RemainingPercent > 100 {
			return nil, errors.New("invalid observed quota pool")
		}
		sum := sha256.Sum256([]byte(v.Provider + ":" + v.PoolName))
		v.ID = hex.EncodeToString(sum[:])
		v.Stale = false
		if v.ObservedAt.IsZero() {
			v.ObservedAt = time.Now().UTC()
		}
		v.SourceNote = "本机只读配额源"
	}
	return payload.Pools, ctx.Err()
}
