package challengeasset

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// LocalStore reads only packaged catalog objects. Authorization, size and
// digest checks stay in the same instance service as for remote objects.
type LocalStore struct{ root *os.Root }

func NewLocal(dir string) (*LocalStore, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &LocalStore{root: root}, nil
}

func (store *LocalStore) Close() error { return store.root.Close() }

func (store *LocalStore) Open(ctx context.Context, key string) (Object, error) {
	if err := ctx.Err(); err != nil {
		return Object{}, err
	}
	if !strings.HasPrefix(key, "catalog/") || !fs.ValidPath(key) {
		return Object{}, ErrUnavailable
	}
	name, err := filepath.Localize(key)
	if err != nil {
		return Object{}, ErrUnavailable
	}
	file, err := store.root.Open(name)
	if err != nil {
		return Object{}, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return Object{}, ErrUnavailable
	}
	return Object{Body: file, Size: info.Size()}, nil
}
