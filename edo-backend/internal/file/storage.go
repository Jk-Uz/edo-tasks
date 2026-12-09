// Package file stores the files attached to tasks, results and comments: upload with a
// size and type check and a virus scan, download within the reader's visibility, and
// cleanup of uploads that were never attached (BR-066).
//
// The bytes live in a Storage — a directory (the default) or any S3-compatible object
// store; the database keeps only the description of each file.
package file

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"edo-backend/internal/config"
)

// ErrNotStored — the storage has no bytes under that key.
var ErrNotStored = errors.New("file: not in storage")

// Storage keeps file contents by key. Keys are made by this package (yyyy/mm/random) and
// never contain a person's file name.
type Storage interface {
	Put(ctx context.Context, key string, r io.ReadSeeker, size int64, contentType string) error
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}

// NewStorage builds the storage the configuration names.
func NewStorage(ctx context.Context, cfg config.Files) (Storage, error) {
	switch cfg.Storage {
	case "", "filesystem":
		dir := cfg.Path
		if dir == "" {
			dir = "data/files"
		}
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("files.path: %w", err)
		}
		return &fsStorage{dir: dir}, nil
	case "s3":
		return newS3(ctx, cfg.S3)
	default:
		return nil, fmt.Errorf("files.storage must be filesystem or s3, not %q", cfg.Storage)
	}
}

// ---------- directory ----------

type fsStorage struct{ dir string }

func (f *fsStorage) path(key string) (string, error) {
	if key == "" || strings.Contains(key, "..") || filepath.IsAbs(key) {
		return "", fmt.Errorf("file: bad key %q", key)
	}
	return filepath.Join(f.dir, filepath.FromSlash(key)), nil
}

// Put writes to a temporary file next to the target and renames it, so a reader never
// sees half a file.
func (f *fsStorage) Put(_ context.Context, key string, r io.ReadSeeker, _ int64, _ string) error {
	p, err := f.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

func (f *fsStorage) Open(_ context.Context, key string) (io.ReadCloser, error) {
	p, err := f.path(key)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotStored
	}
	return file, err
}

func (f *fsStorage) Delete(_ context.Context, key string) error {
	p, err := f.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ---------- S3-compatible ----------

type s3Storage struct {
	client *s3.Client
	bucket string
	prefix string
}

// newS3 connects to any S3-compatible store (RustFS, MinIO, Ceph, AWS) and checks, before
// the server starts, that the bucket is there and the key may list it: a wrong endpoint,
// key or bucket stops the start instead of failing the first upload.
func newS3(ctx context.Context, c config.S3) (Storage, error) {
	if c.Bucket == "" {
		return nil, errors.New("files.s3.bucket is required")
	}
	if c.AccessKey == "" || c.SecretKey == "" {
		return nil, errors.New("files.s3.access-key and files.s3.secret-key are required")
	}
	region := c.Region
	if region == "" {
		region = "us-east-1" // most self-hosted stores ignore the region but the signature needs one
	}
	opts := s3.Options{
		Region:       region,
		UsePathStyle: c.PathStyle,
		Credentials:  credentials.NewStaticCredentialsProvider(c.AccessKey, c.SecretKey, ""),
		// Self-hosted stores (Ceph, SeaweedFS, Garage) do not all accept the newer
		// checksum headers; send them only where the API requires them.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	}
	if c.Endpoint != "" {
		opts.BaseEndpoint = aws.String(c.Endpoint)
	}
	st := &s3Storage{client: s3.New(opts), bucket: c.Bucket, prefix: strings.Trim(c.Prefix, "/")}
	check, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// A listing of one key, not HeadBucket: a HEAD reply has no body, so a refusal would
	// say only "Forbidden"; a GET carries the store's error code.
	list := &s3.ListObjectsV2Input{Bucket: &st.bucket, MaxKeys: aws.Int32(1)}
	if st.prefix != "" {
		list.Prefix = aws.String(st.prefix + "/")
	}
	if _, err := st.client.ListObjectsV2(check, list); err != nil {
		return nil, fmt.Errorf("files.s3: bucket %q at %s is not usable with the configured key: %s: %w",
			c.Bucket, c.Endpoint, s3Hint(err), err)
	}
	return st, nil
}

// s3Hint says in words what an S3 error code at start most likely means.
func s3Hint(err error) string {
	var api smithy.APIError
	if !errors.As(err, &api) {
		return "the store did not answer (check files.s3.endpoint and the network)"
	}
	switch api.ErrorCode() {
	case "InvalidAccessKeyId":
		return "the store has no user with this access key (S3_ACCESS_KEY)"
	case "SignatureDoesNotMatch":
		return "the secret key is wrong (S3_SECRET_KEY)"
	case "AccessDenied", "Forbidden":
		return "the key is valid but its policy does not allow s3:ListBucket on this bucket " +
			"(attach deploy/rustfs/edo-policy.json to the user; check the bucket name in it)"
	case "NoSuchBucket":
		return "the bucket does not exist (create it, or fix S3_BUCKET)"
	default:
		return "the store refused with " + api.ErrorCode()
	}
}

func (s *s3Storage) key(k string) string {
	if s.prefix == "" {
		return k
	}
	return s.prefix + "/" + k
}

func (s *s3Storage) Put(ctx context.Context, key string, r io.ReadSeeker, size int64, contentType string) error {
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &s.bucket, Key: aws.String(s.key(key)), Body: r,
		ContentLength: aws.Int64(size), ContentType: aws.String(contentType),
	})
	return err
}

func (s *s3Storage) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: aws.String(s.key(key))})
	var missing *types.NoSuchKey
	if errors.As(err, &missing) {
		return nil, ErrNotStored
	}
	if err != nil {
		return nil, err
	}
	return out.Body, nil
}

func (s *s3Storage) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: aws.String(s.key(key))})
	return err
}
