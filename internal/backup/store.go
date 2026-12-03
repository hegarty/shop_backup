package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// S3API is the one S3 call the backup makes.
type S3API interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

// S3Store writes snapshot files to a bucket. The bucket's own settings
// (versioning, default encryption, Object Lock retention) apply to every
// object; this code sets none of them, so it can't weaken them.
type S3Store struct {
	Client S3API
	Bucket string
}

// Put writes one object with a SHA-256 checksum: S3 verifies it on receipt,
// and Object Lock buckets require an integrity checksum on writes.
func (s S3Store) Put(ctx context.Context, key string, body []byte, contentType string) error {
	_, err := s.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:            aws.String(s.Bucket),
		Key:               aws.String(key),
		Body:              bytes.NewReader(body),
		ContentLength:     aws.Int64(int64(len(body))),
		ContentType:       aws.String(contentType),
		ChecksumAlgorithm: types.ChecksumAlgorithmSha256,
	})
	return err
}

// DirStore writes snapshot files under a local directory, for verification
// runs from a workstation. Files are created owner-read/write only.
type DirStore struct {
	Root string
}

func (d DirStore) Put(_ context.Context, key string, body []byte, _ string) error {
	if key == "" || filepath.IsAbs(key) || strings.Contains(key, "..") {
		return fmt.Errorf("dirstore: unsafe key %q", key)
	}
	if d.Root == "" {
		return errors.New("dirstore: empty root")
	}
	path := filepath.Join(d.Root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o600)
}
