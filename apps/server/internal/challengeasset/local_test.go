package challengeasset_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"path/filepath"
	"testing"

	"lure.local/server/internal/challengeasset"
	"lure.local/server/internal/database"
)

func TestLocalCatalog(t *testing.T) {
	store, err := challengeasset.NewLocal(filepath.Join("..", "..", "..", "..", "deploy", "challenge-assets"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, item := range database.BuiltinCatalogAttachmentManifest() {
		obj, err := store.Open(context.Background(), item.StoragePath)
		if err != nil {
			t.Error(err)
			continue
		}
		hash := sha256.New()
		n, err := io.Copy(hash, obj.Body)
		obj.Body.Close()
		if err != nil || n != item.SizeBytes || obj.Size != n || fmt.Sprintf("%x", hash.Sum(nil)) != item.SHA256 {
			t.Errorf("catalog mismatch: %s (%v)", item.StoragePath, err)
		}
	}
	for _, key := range []string{"catalog/../README.md", "catalog/v1", "../outside", "unrelated.txt"} {
		if _, err := store.Open(context.Background(), key); err == nil {
			t.Errorf("unexpected local object: %q", key)
		}
	}
}
