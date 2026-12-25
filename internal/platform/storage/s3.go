package storage

import (
	"context"
	"fmt"
	"net/http"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"

	"coach-backend/internal/platform/apierror"
)

type S3Config struct {
	Endpoint        string
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	ForcePathStyle  bool
}

// S3 is a Store on any S3-compatible service.
type S3 struct {
	client    *s3.Client
	presigner *s3.PresignClient
	bucket    string
}

func NewS3(cfg S3Config) *S3 {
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
	return &S3{client: client, presigner: s3.NewPresignClient(client), bucket: cfg.Bucket}
}

func (s *S3) PresignUpload(ctx context.Context, key Key, contentType string) (string, error) {
	req, err := s.presigner.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(s.bucket),
		Key:         aws.String(string(key)),
		ContentType: aws.String(contentType),
	}, s3.WithPresignExpires(PresignLifetime))
	if err != nil {
		return "", fmt.Errorf("presign upload: %w", err)
	}
	return req.URL, nil
}

// Serve redirects to a presigned download. Only used for a bucket with no
// public address; otherwise refs point straight at the bucket or its CDN.
func (s *S3) Serve(w http.ResponseWriter, r *http.Request, key Key) {
	req, err := s.presigner.PresignGetObject(r.Context(), &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(string(key)),
	}, s3.WithPresignExpires(PresignLifetime))
	if err != nil {
		apierror.Write(w, r, fmt.Errorf("presign download: %w", err))
		return
	}
	http.Redirect(w, r, req.URL, http.StatusFound)
}

// DeleteAll deletes one photo at a time, because not every S3-compatible service
// has the batch call, and nobody has more than a few dozen.
func (s *S3) DeleteAll(ctx context.Context, owner uuid.UUID) error {
	pages := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucket),
		Prefix: aws.String(ownerFolder(owner)),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("list photos: %w", err)
		}
		for _, object := range page.Contents {
			if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.bucket), Key: object.Key}); err != nil {
				return fmt.Errorf("delete photo: %w", err)
			}
		}
	}
	return nil
}
