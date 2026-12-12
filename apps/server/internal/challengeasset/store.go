// Package challengeasset is the small storage boundary for private file-lab
// attachments.  Browsers never receive an object-store URL or credential.
package challengeasset

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

var ErrUnavailable = errors.New("challenge attachment storage is unavailable")

type Object struct {
	Body        io.ReadCloser
	Size        int64
	ContentType string
}

type Store interface {
	Open(context.Context, string) (Object, error)
}

type Options struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	Bucket    string
	Secure    bool
}

type minioStore struct {
	client *minio.Client
	bucket string
}

func New(options Options) (Store, error) {
	if strings.TrimSpace(options.Endpoint) == "" && strings.TrimSpace(options.AccessKey) == "" && strings.TrimSpace(options.SecretKey) == "" && strings.TrimSpace(options.Bucket) == "" {
		return nil, nil
	}
	if strings.TrimSpace(options.Endpoint) == "" || strings.TrimSpace(options.AccessKey) == "" || strings.TrimSpace(options.SecretKey) == "" || strings.TrimSpace(options.Bucket) == "" {
		return nil, ErrUnavailable
	}
	client, err := minio.New(strings.TrimSpace(options.Endpoint), &minio.Options{
		Creds:  credentials.NewStaticV4(options.AccessKey, options.SecretKey, ""),
		Secure: options.Secure,
	})
	if err != nil {
		return nil, err
	}
	return &minioStore{client: client, bucket: strings.TrimSpace(options.Bucket)}, nil
}

func (store *minioStore) Open(ctx context.Context, key string) (Object, error) {
	key = strings.TrimSpace(key)
	if store == nil || store.client == nil || store.bucket == "" || key == "" {
		return Object{}, ErrUnavailable
	}
	info, err := store.client.StatObject(ctx, store.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return Object{}, err
	}
	object, err := store.client.GetObject(ctx, store.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return Object{}, err
	}
	return Object{Body: object, Size: info.Size, ContentType: info.ContentType}, nil
}
