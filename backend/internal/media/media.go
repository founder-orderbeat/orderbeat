// Package media stores uploaded photos. Production uses S3 (durable, shared by
// every API instance); local development uses a directory on disk.
package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// ErrNotFound is returned when an object does not exist.
var ErrNotFound = errors.New("media not found")

// Store saves and serves media objects by key.
type Store interface {
	Put(ctx context.Context, key, contentType string, body []byte) error
	// Open streams a stored object (local storage).
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	// SignedURL returns a short-lived download URL, or "" when the store serves bytes itself.
	SignedURL(ctx context.Context, key string) (string, error)
	Name() string
}

// New returns an S3 store when bucket is set, otherwise a local-disk store.
func New(ctx context.Context, bucket, prefix, localDir string) (Store, error) {
	if strings.TrimSpace(bucket) == "" {
		return &LocalStore{Dir: localDir}, nil
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}
	client := s3.NewFromConfig(cfg)
	return &S3Store{client: client, presign: s3.NewPresignClient(client), bucket: bucket, prefix: strings.Trim(prefix, "/")}, nil
}

// LocalStore keeps objects in a directory. Only for development: files are lost
// when a container is replaced and are not shared between instances.
type LocalStore struct{ Dir string }

func (l *LocalStore) Name() string { return "local" }

func (l *LocalStore) path(key string) (string, error) {
	clean := filepath.Clean("/" + key)
	if strings.Contains(key, "..") {
		return "", errors.New("invalid media key")
	}
	return filepath.Join(l.Dir, clean), nil
}

func (l *LocalStore) Put(_ context.Context, key, _ string, body []byte) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	return os.WriteFile(p, body, 0o640)
}

func (l *LocalStore) Open(_ context.Context, key string) (io.ReadCloser, error) {
	p, err := l.path(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return f, err
}

func (l *LocalStore) SignedURL(context.Context, string) (string, error) { return "", nil }

// S3Store keeps objects in an S3 bucket, encrypted at rest.
type S3Store struct {
	client  *s3.Client
	presign *s3.PresignClient
	bucket  string
	prefix  string
}

func (s *S3Store) Name() string { return "s3://" + s.bucket }

func (s *S3Store) objectKey(key string) string {
	if s.prefix == "" {
		return key
	}
	return s.prefix + "/" + key
}

func (s *S3Store) Put(ctx context.Context, key, contentType string, body []byte) error {
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:               aws.String(s.bucket),
		Key:                  aws.String(s.objectKey(key)),
		Body:                 bytes.NewReader(body),
		ContentType:          aws.String(contentType),
		ServerSideEncryption: types.ServerSideEncryptionAes256,
	})
	return err
}

func (s *S3Store) Open(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("S3 objects are served by signed URL")
}

func (s *S3Store) SignedURL(ctx context.Context, key string) (string, error) {
	req, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(s.objectKey(key)),
	}, s3.WithPresignExpires(10*time.Minute))
	if err != nil {
		return "", err
	}
	return req.URL, nil
}

// AllowedTypes maps the image types we accept to a file extension.
var AllowedTypes = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/webp": "webp",
}

// DetectType sniffs the real content type from the bytes (the client's header is not trusted).
func DetectType(body []byte) (contentType, ext string, ok bool) {
	ct := httpDetect(body)
	ext, ok = AllowedTypes[ct]
	return ct, ext, ok
}
