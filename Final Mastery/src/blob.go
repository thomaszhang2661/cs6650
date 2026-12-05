package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// ErrNoBlob is returned by Open when the object does not exist.
var ErrNoBlob = errors.New("blob not found")

// Blob stores photo files. S3Blob is used in production, DiskBlob locally.
type Blob interface {
	// Put uploads the local file at path under key.
	Put(ctx context.Context, key, path, contentType string) error
	// Delete removes key; deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error
	// URL is the public URL a client can GET the file from.
	URL(key string) string
	// Open streams the object, for the /files proxy route.
	Open(ctx context.Context, key string) (io.ReadCloser, string, error)
}

func photoKey(albumID, photoID string) string {
	return "photos/" + albumID + "/" + photoID
}

// ---------------------------------------------------------------- S3

// S3Blob stores files in S3. With direct=true the URL points at the bucket
// itself (the photos/ prefix is public-read by bucket policy); otherwise it
// points at this service's /files route, which streams from S3.
type S3Blob struct {
	s3       *s3.Client
	up       *manager.Uploader
	bucket   string
	region   string
	direct   bool
	proxyURL string
}

func NewS3Blob(c *s3.Client, bucket, region string, direct bool, proxyBase string) *S3Blob {
	up := manager.NewUploader(c, func(u *manager.Uploader) {
		u.PartSize = 16 << 20 // 16 MiB parts: a 200 MB photo is 13 parallel parts
		u.Concurrency = 8
	})
	return &S3Blob{s3: c, up: up, bucket: bucket, region: region, direct: direct, proxyURL: strings.TrimRight(proxyBase, "/")}
}

func (b *S3Blob) Put(ctx context.Context, key, path, contentType string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = b.up.Upload(ctx, &s3.PutObjectInput{
		Bucket:      &b.bucket,
		Key:         &key,
		Body:        f,
		ContentType: aws.String(contentType),
	})
	return err
}

func (b *S3Blob) Delete(ctx context.Context, key string) error {
	_, err := b.s3.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &b.bucket, Key: &key})
	return err
}

func (b *S3Blob) URL(key string) string {
	if b.direct {
		return "https://" + b.bucket + ".s3." + b.region + ".amazonaws.com/" + key
	}
	return b.proxyURL + "/files/" + key
}

func (b *S3Blob) Open(ctx context.Context, key string) (io.ReadCloser, string, error) {
	out, err := b.s3.GetObject(ctx, &s3.GetObjectInput{Bucket: &b.bucket, Key: &key})
	if err != nil {
		var nsk *types.NoSuchKey
		if errors.As(err, &nsk) {
			return nil, "", ErrNoBlob
		}
		return nil, "", err
	}
	return out.Body, aws.ToString(out.ContentType), nil
}

// ---------------------------------------------------------------- disk

// DiskBlob stores files under a local directory and serves them through the
// /files route. Used for local runs without AWS.
type DiskBlob struct {
	dir      string
	proxyURL string
}

func NewDiskBlob(dir, proxyBase string) *DiskBlob {
	return &DiskBlob{dir: dir, proxyURL: strings.TrimRight(proxyBase, "/")}
}

func (d *DiskBlob) path(key string) string { return filepath.Join(d.dir, filepath.FromSlash(key)) }

func (d *DiskBlob) Put(_ context.Context, key, path, _ string) error {
	dst := d.path(key)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func (d *DiskBlob) Delete(_ context.Context, key string) error {
	err := os.Remove(d.path(key))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (d *DiskBlob) URL(key string) string { return d.proxyURL + "/files/" + key }

func (d *DiskBlob) Open(_ context.Context, key string) (io.ReadCloser, string, error) {
	f, err := os.Open(d.path(key))
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", ErrNoBlob
	}
	return f, "", err
}
