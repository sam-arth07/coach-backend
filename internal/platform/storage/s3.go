// Package storage wraps an S3-compatible object store (LocalStack locally,
// Cloudflare R2 or AWS S3 when hosted) behind a small presigned-upload API.
// See docs/backend-implementation-guide.md §6.
package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type Config struct {
	Endpoint        string
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	ForcePathStyle  bool
	PublicBaseURL   string // if set, refs resolve to <PublicBaseURL>/<key> instead of a presigned GET
}

type Client struct {
	s3        *s3.Client
	presigner *s3.PresignClient
	cfg       Config
}

func New(cfg Config) *Client {
	awsCfg := aws.Config{
		Region:      cfg.Region,
		Credentials: credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
	}

	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		if cfg.Endpoint != "" {
			o.BaseEndpoint = aws.String(cfg.Endpoint)
		}
		o.UsePathStyle = cfg.ForcePathStyle
	})

	return &Client{s3: client, presigner: s3.NewPresignClient(client), cfg: cfg}
}

// PresignUpload returns a short-lived PUT URL the client uploads directly to,
// plus the opaque ref the API should store (and later hand back as the
// media ref other repositories point at, e.g. Coach.photoUrl).
func (c *Client) PresignUpload(ctx context.Context, key, contentType string) (uploadURL string, ref string, err error) {
	req, err := c.presigner.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(c.cfg.Bucket),
		Key:         aws.String(key),
		ContentType: aws.String(contentType),
	}, s3.WithPresignExpires(10*time.Minute))
	if err != nil {
		return "", "", fmt.Errorf("presign upload: %w", err)
	}
	return req.URL, c.RefFor(key), nil
}

// RefFor returns the opaque ref for an already-uploaded key without
// presigning anything.
func (c *Client) RefFor(key string) string {
	if c.cfg.PublicBaseURL != "" {
		return fmt.Sprintf("%s/%s", c.cfg.PublicBaseURL, key)
	}
	return "s3://" + c.cfg.Bucket + "/" + key
}

// PresignDownload returns a short-lived GET URL for refs that aren't served
// from a public CDN base URL.
func (c *Client) PresignDownload(ctx context.Context, key string) (string, error) {
	req, err := c.presigner.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(c.cfg.Bucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(10*time.Minute))
	if err != nil {
		return "", fmt.Errorf("presign download: %w", err)
	}
	return req.URL, nil
}
