// Command sync-challenge-assets uploads the versioned catalog attachments to
// the private S3-compatible bucket used by the API. It is intentionally a
// separate deploy step: catalog metadata includes the exact object size and
// SHA-256, so a database release must never get ahead of object storage.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"lure.local/server/internal/config"
	"lure.local/server/internal/database"
)

const maxAttachmentBytes = 20 << 20

func main() {
	source := flag.String("source", "../../deploy/challenge-assets", "catalog attachment directory")
	dryRun := flag.Bool("dry-run", false, "validate local assets without uploading")
	verifyOnly := flag.Bool("verify", false, "verify existing object-store assets without uploading")
	flag.Parse()
	if *dryRun && *verifyOnly {
		fatal(fmt.Errorf("--dry-run and --verify cannot be used together"))
	}

	if err := config.LoadDotEnvFile(".env"); err != nil {
		fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		fatal(err)
	}
	assets := cfg.ChallengeAssets
	if assets.Endpoint == "" || assets.AccessKey == "" || assets.SecretKey == "" || assets.Bucket == "" {
		fatal(fmt.Errorf("challenge attachment OSS configuration is incomplete"))
	}
	root, err := filepath.Abs(*source)
	if err != nil {
		fatal(err)
	}
	entries, err := collect(root)
	if err != nil {
		fatal(err)
	}
	if err := validateCatalogEntries(entries, database.BuiltinCatalogAttachmentManifest()); err != nil {
		fatal(err)
	}
	if len(entries) == 0 {
		fatal(fmt.Errorf("no attachment files found in %s", root))
	}
	if *dryRun {
		for _, entry := range entries {
			fmt.Printf("would upload %s (%d bytes, sha256=%s)\n", entry.key, entry.size, entry.sha256)
		}
		return
	}

	client, err := minio.New(assets.Endpoint, &minio.Options{Creds: credentials.NewStaticV4(assets.AccessKey, assets.SecretKey, ""), Secure: assets.Secure})
	if err != nil {
		fatal(fmt.Errorf("configure object storage: %w", err))
	}
	ctx := context.Background()
	if *verifyOnly {
		for _, entry := range entries {
			if err := verify(ctx, client, assets.Bucket, entry); err != nil {
				fatal(err)
			}
			fmt.Printf("verified %s (%d bytes, sha256=%s)\n", entry.key, entry.size, entry.sha256)
		}
		return
	}
	for _, entry := range entries {
		file, err := os.Open(entry.path)
		if err != nil {
			fatal(err)
		}
		_, putErr := client.PutObject(ctx, assets.Bucket, entry.key, file, entry.size, minio.PutObjectOptions{ContentType: entry.contentType})
		closeErr := file.Close()
		if putErr != nil {
			fatal(fmt.Errorf("upload %s: %w", entry.key, putErr))
		}
		if closeErr != nil {
			fatal(fmt.Errorf("close %s: %w", entry.key, closeErr))
		}
		if err := verify(ctx, client, assets.Bucket, entry); err != nil {
			fatal(err)
		}
		fmt.Printf("uploaded %s (%d bytes, sha256=%s)\n", entry.key, entry.size, entry.sha256)
	}
}

type asset struct {
	path, key, contentType, sha256 string
	size                           int64
}

func validateCatalogEntries(entries []asset, expected []database.CatalogAttachmentManifest) error {
	byKey := make(map[string]asset, len(entries))
	for _, entry := range entries {
		if _, exists := byKey[entry.key]; exists {
			return fmt.Errorf("duplicate local attachment key %q", entry.key)
		}
		byKey[entry.key] = entry
	}
	for _, item := range expected {
		entry, exists := byKey[item.StoragePath]
		if !exists {
			return fmt.Errorf("catalog attachment %q is missing from the local source", item.StoragePath)
		}
		if entry.size != item.SizeBytes || !strings.EqualFold(entry.sha256, item.SHA256) {
			return fmt.Errorf("catalog attachment %q does not match the expected size or SHA-256", item.StoragePath)
		}
		delete(byKey, item.StoragePath)
	}
	for key := range byKey {
		return fmt.Errorf("local attachment %q is not declared by the built-in catalog", key)
	}
	return nil
}

func collect(root string) ([]asset, error) {
	var entries []asset
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil || strings.HasPrefix(relative, "..") {
			return fmt.Errorf("resolve attachment path %q", path)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Size() <= 0 || info.Size() > maxAttachmentBytes {
			return fmt.Errorf("attachment %s has invalid size %d", relative, info.Size())
		}
		digest, err := checksum(path)
		if err != nil {
			return err
		}
		contentType := mime.TypeByExtension(filepath.Ext(path))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		entries = append(entries, asset{path: path, key: filepath.ToSlash(relative), contentType: contentType, size: info.Size(), sha256: digest})
		return nil
	})
	return entries, err
}

func verify(ctx context.Context, client *minio.Client, bucket string, entry asset) error {
	object, err := client.GetObject(ctx, bucket, entry.key, minio.GetObjectOptions{})
	if err != nil {
		return fmt.Errorf("open uploaded %s: %w", entry.key, err)
	}
	defer object.Close()
	hash := sha256.New()
	bytes, err := io.Copy(hash, io.LimitReader(object, maxAttachmentBytes+1))
	if err != nil {
		return fmt.Errorf("read uploaded %s: %w", entry.key, err)
	}
	if bytes != entry.size || hex.EncodeToString(hash.Sum(nil)) != entry.sha256 {
		return fmt.Errorf("uploaded %s failed size or SHA-256 verification", entry.key)
	}
	return nil
}

func checksum(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "sync challenge assets:", err)
	os.Exit(1)
}
