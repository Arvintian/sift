package object

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3Options configures the S3-compatible object store (MinIO, AWS S3, etc.).
type S3Options struct {
	// Endpoint is the host:port of the S3-compatible service
	// (e.g. "localhost:9000" for MinIO).
	Endpoint string
	// AccessKey and SecretKey are the credentials.
	AccessKey string
	SecretKey string
	// UseSSL enables HTTPS.
	UseSSL bool
	// Region is the bucket region (optional).
	Region string
	// PathStyle uses path-style addressing (required for most MinIO setups).
	PathStyle bool
	// Bucket is the target bucket; it must already exist.
	Bucket string
	// Timeout bounds single operations (default 5m).
	Timeout time.Duration
}

// S3Store is an ObjectStore backed by any S3-compatible service
// via the minio-go client.
type S3Store struct {
	client *minio.Client
	bucket string
}

// NewS3Store connects to the service and verifies the bucket exists.
// The bucket is never created automatically; create it beforehand
// (e.g. `mc mb sift/sift`).
func NewS3Store(opts S3Options) (*S3Store, error) {
	if opts.Endpoint == "" {
		return nil, fmt.Errorf("s3: endpoint is required")
	}
	if opts.Bucket == "" {
		return nil, fmt.Errorf("s3: bucket is required")
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 5 * time.Minute
	}

	client, err := minio.New(opts.Endpoint, &minio.Options{
		Creds:        credentials.NewStaticV4(opts.AccessKey, opts.SecretKey, ""),
		Secure:       opts.UseSSL,
		Region:       opts.Region,
		BucketLookup: bucketLookup(opts.PathStyle),
	})
	if err != nil {
		return nil, fmt.Errorf("s3: new client: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout)
	defer cancel()
	exists, err := client.BucketExists(ctx, opts.Bucket)
	if err != nil {
		return nil, fmt.Errorf("s3: check bucket: %w", err)
	}
	if !exists {
		return nil, fmt.Errorf("s3: bucket %q does not exist", opts.Bucket)
	}
	return &S3Store{client: client, bucket: opts.Bucket}, nil
}

func bucketLookup(pathStyle bool) minio.BucketLookupType {
	if pathStyle {
		return minio.BucketLookupPath
	}
	return minio.BucketLookupAuto
}

func (s *S3Store) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Minute)
}

// Put uploads the reader to path.
func (s *S3Store) Put(path string, r io.Reader) (int64, error) {
	ctx, cancel := s.ctx()
	defer cancel()
	info, err := s.client.PutObject(ctx, s.bucket, path, r, -1, minio.PutObjectOptions{})
	if err != nil {
		return 0, fmt.Errorf("s3 put %q: %w", path, err)
	}
	return info.Size, nil
}

// Get downloads the object at path.
func (s *S3Store) Get(path string) ([]byte, error) {
	ctx, cancel := s.ctx()
	defer cancel()
	obj, err := s.client.GetObject(ctx, s.bucket, path, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("s3 get %q: %w", path, err)
	}
	defer obj.Close()
	data, err := io.ReadAll(obj)
	if err != nil {
		return nil, fmt.Errorf("s3 read %q: %w", path, err)
	}
	return data, nil
}

// Delete removes the object at path (missing objects are not an error).
func (s *S3Store) Delete(path string) error {
	ctx, cancel := s.ctx()
	defer cancel()
	err := s.client.RemoveObject(ctx, s.bucket, path, minio.RemoveObjectOptions{})
	if err != nil && !isMissingObject(err) {
		return fmt.Errorf("s3 delete %q: %w", path, err)
	}
	return nil
}

// isMissingObject reports whether err means "object does not exist".
func isMissingObject(err error) bool {
	resp := minio.ToErrorResponse(err)
	return resp.Code == "NoSuchKey"
}
