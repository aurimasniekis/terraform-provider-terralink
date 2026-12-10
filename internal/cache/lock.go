package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Lock takes an exclusive advisory lock that serializes cache updates for
// one cache file across processes (Terraform starts several provider
// processes concurrently). The lock file lives outside the project directory
// so the repository stays clean; it is keyed by the cache's absolute path.
//
// Lock waits until ctx is done. The returned function releases the lock.
func Lock(ctx context.Context, cachePath string) (func(), error) {
	abs, err := filepath.Abs(cachePath)
	if err != nil {
		return nil, err
	}
	dir, err := lockDir()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(abs))
	lockPath := filepath.Join(dir, hex.EncodeToString(sum[:16])+".lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	for {
		ok, err := tryLock(f)
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", lockPath, err)
		}
		if ok {
			return func() { _ = unlock(f); _ = f.Close() }, nil
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, fmt.Errorf("waiting for cache lock %s: %w", lockPath, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// lockDir returns a per-user directory for lock files.
func lockDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = filepath.Join(os.TempDir(), fmt.Sprintf("terralink-%d", os.Getuid()))
	}
	dir := filepath.Join(base, "terralink", "locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create lock directory: %w", err)
	}
	if err := checkLockDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}
