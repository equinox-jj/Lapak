// Package storage keeps files in S3-compatible object storage.
package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
)

const (
	timeout    = 10 * time.Second
	sniffBytes = 512 // what http.DetectContentType looks at
)

var Module = fx.Module("storage", fx.Provide(New))

type Storage struct {
	client    *minio.Client
	signer    *minio.Client // signs for the public address, never connects
	bucket    string
	publicURL string
}

// New does not connect: the rest of the API works while storage is down.
func New(cfg config.Config) (*Storage, error) {
	if cfg.StorageBucket == "" || cfg.StorageAccessKey == "" || cfg.StorageSecretKey == "" {
		return nil, errors.New("STORAGE_BUCKET, STORAGE_ACCESS_KEY and STORAGE_SECRET_KEY are required")
	}

	client, err := newClient("STORAGE_URL", cfg.StorageURL, cfg)
	if err != nil {
		return nil, err
	}

	signer, err := newClient("STORAGE_PUBLIC_URL", cfg.StoragePublicURL, cfg)
	if err != nil {
		return nil, err
	}

	return &Storage{
		client:    client,
		signer:    signer,
		bucket:    cfg.StorageBucket,
		publicURL: strings.TrimSuffix(cfg.StoragePublicURL, "/") + "/" + cfg.StorageBucket + "/",
	}, nil
}

func newClient(name, address string, cfg config.Config) (*minio.Client, error) {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.Trim(u.Path, "/") != "" {
		return nil, fmt.Errorf("%s must look like https://host:port", name)
	}

	client, err := minio.New(u.Host, &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.StorageAccessKey, cfg.StorageSecretKey, ""),
		Secure:       u.Scheme == "https",
		Region:       cfg.StorageRegion, // otherwise signing asks the server for it
		BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}

	return client, nil
}

// PublicURL is where anyone can read the file, if the bucket allows it.
func (s *Storage) PublicURL(key string) string { return s.publicURL + key }

// SignUpload returns a URL that accepts one PUT of a file with exactly this type
// and size, and the headers to send with it. It refuses to replace a file.
func (s *Storage) SignUpload(
	ctx context.Context,
	key, contentType string,
	size int64,
	lifetime time.Duration,
) (string, map[string]string, error) {
	signed := http.Header{}
	signed.Set("Content-Type", contentType)
	signed.Set("If-None-Match", "*")
	headers := map[string]string{"Content-Type": contentType, "If-None-Match": "*"}

	// HTTP clients send this one by themselves, and browsers allow no other way.
	signed.Set("Content-Length", strconv.FormatInt(size, 10))

	u, err := s.signer.PresignHeader(ctx, http.MethodPut, s.bucket, key, lifetime, nil, signed)
	if err != nil {
		return "", nil, fmt.Errorf("sign upload: %w", err)
	}

	return u.String(), headers, nil
}

// Put stores a file, replacing one with the same key.
func (s *Storage) Put(ctx context.Context, key, contentType string, file []byte) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	_, err := s.client.PutObject(ctx, s.bucket, key, bytes.NewReader(file), int64(len(file)),
		minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		return fmt.Errorf("put file in storage: %w", err)
	}

	return nil
}

// DetectType returns the content type that the first bytes of a file show,
// whatever type it was uploaded as. It reports false when there is no such file.
func (s *Storage) DetectType(ctx context.Context, key string) (string, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var opts minio.GetObjectOptions
	if err := opts.SetRange(0, sniffBytes-1); err != nil {
		return "", false, fmt.Errorf("read file from storage: %w", err)
	}

	object, err := s.client.GetObject(ctx, s.bucket, key, opts)
	if err != nil {
		return "", false, fmt.Errorf("read file from storage: %w", err)
	}

	defer func() { _ = object.Close() }()

	head, err := io.ReadAll(object)
	if minio.ToErrorResponse(err).Code == minio.NoSuchKey {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read file from storage: %w", err)
	}

	return http.DetectContentType(head), true, nil
}
