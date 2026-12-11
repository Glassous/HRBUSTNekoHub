package s3util

import (
	"context"
	"errors"
	"fmt"
	"hrbust-nekohub/internal/model"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"gorm.io/gorm"
)

var (
	ErrNoAvailableBucket = errors.New("所有存储桶已满或未配置可用存储桶")
	ErrBucketNotFound    = errors.New("目标存储桶不存在")
)

// Pool routes upload, download, head, and delete operations across multiple S3/R2 buckets.
type Pool struct {
	db *gorm.DB
}

func NewPool(db *gorm.DB) *Pool {
	return &Pool{db: db}
}

// SelectBucketForUpload picks the enabled bucket with the most remaining free quota that can fit sizeBytes.
func (p *Pool) SelectBucketForUpload(ctx context.Context, sizeBytes int64) (*model.StorageBucket, error) {
	var buckets []model.StorageBucket
	if err := p.db.WithContext(ctx).
		Where("enabled = ? AND (quota_bytes - used_bytes) >= ?", true, sizeBytes).
		Order("(quota_bytes - used_bytes) DESC").
		Limit(1).
		Find(&buckets).Error; err != nil {
		return nil, err
	}
	if len(buckets) == 0 {
		return nil, ErrNoAvailableBucket
	}
	return &buckets[0], nil
}

func (p *Pool) getBucket(ctx context.Context, bucketID string) (*model.StorageBucket, error) {
	var b model.StorageBucket
	if err := p.db.WithContext(ctx).Where("id = ?", bucketID).First(&b).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrBucketNotFound
		}
		return nil, err
	}
	return &b, nil
}

func buildClient(ctx context.Context, b *model.StorageBucket) (*s3.Client, error) {
	region := b.Region
	if region == "" {
		region = "auto"
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion(region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(b.AccessKeyID, b.SecretAccessKey, "")),
	)
	if err != nil {
		return nil, err
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(b.Endpoint)
		o.UsePathStyle = b.ForcePathStyle
	})
	return client, nil
}

// PresignUpload generates a short-lived PUT URL for direct browser-to-R2/S3 upload.
func (p *Pool) PresignUpload(ctx context.Context, bucketID, key, contentType string, ttl time.Duration) (string, error) {
	url, _, err := p.presignUpload(ctx, bucketID, key, contentType, 0, ttl)
	return url, err
}

// PresignAgentUpload binds the PUT URL to a fixed-length, create-only upload.
func (p *Pool) PresignAgentUpload(ctx context.Context, bucketID, key, contentType string, size int64, ttl time.Duration) (string, http.Header, error) {
	return p.presignUpload(ctx, bucketID, key, contentType, size, ttl)
}

func (p *Pool) presignUpload(ctx context.Context, bucketID, key, contentType string, size int64, ttl time.Duration) (string, http.Header, error) {
	b, err := p.getBucket(ctx, bucketID)
	if err != nil {
		return "", nil, err
	}
	client, err := buildClient(ctx, b)
	if err != nil {
		return "", nil, err
	}
	presigner := s3.NewPresignClient(client)
	input := &s3.PutObjectInput{
		Bucket: aws.String(b.Bucket),
		Key:    aws.String(key),
	}
	if contentType != "" {
		input.ContentType = aws.String(contentType)
	}
	if size > 0 {
		input.ContentLength = aws.Int64(size)
		input.IfNoneMatch = aws.String("*")
	}
	res, err := presigner.PresignPutObject(ctx, input, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", nil, err
	}
	res.SignedHeader.Del("Host")
	return res.URL, res.SignedHeader, nil
}

// PresignPreview generates a short-lived GET URL with inline Content-Disposition for browser preview.
func (p *Pool) PresignPreview(ctx context.Context, bucketID, key, filename, contentType string, ttl time.Duration) (string, error) {
	b, err := p.getBucket(ctx, bucketID)
	if err != nil {
		return "", err
	}
	client, err := buildClient(ctx, b)
	if err != nil {
		return "", err
	}
	presigner := s3.NewPresignClient(client)
	disposition := fmt.Sprintf("inline; filename*=UTF-8''%s", url.PathEscape(filename))
	input := &s3.GetObjectInput{
		Bucket:                     aws.String(b.Bucket),
		Key:                        aws.String(key),
		ResponseContentDisposition: aws.String(disposition),
		ResponseCacheControl:       aws.String("private, no-store"),
	}
	if contentType != "" {
		input.ResponseContentType = aws.String(contentType)
	}
	res, err := presigner.PresignGetObject(ctx, input, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return res.URL, nil
}

// PresignDownload generates a short-lived GET URL with attachment Content-Disposition and no-store cache control.
func (p *Pool) PresignDownload(ctx context.Context, bucketID, key, filename string, ttl time.Duration) (string, error) {
	b, err := p.getBucket(ctx, bucketID)
	if err != nil {
		return "", err
	}
	client, err := buildClient(ctx, b)
	if err != nil {
		return "", err
	}
	presigner := s3.NewPresignClient(client)
	disposition := fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(filename))
	res, err := presigner.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket:                     aws.String(b.Bucket),
		Key:                        aws.String(key),
		ResponseContentDisposition: aws.String(disposition),
		ResponseCacheControl:       aws.String("private, no-store"),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return res.URL, nil
}

// HeadObject verifies an uploaded object exists in the bucket and returns its size.
func (p *Pool) HeadObject(ctx context.Context, bucketID, key string) (int64, error) {
	b, err := p.getBucket(ctx, bucketID)
	if err != nil {
		return 0, err
	}
	client, err := buildClient(ctx, b)
	if err != nil {
		return 0, err
	}
	out, err := client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(b.Bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return 0, err
	}
	if out.ContentLength == nil {
		return 0, nil
	}
	return *out.ContentLength, nil
}

// DeleteObject removes an object from its bucket.
func (p *Pool) DeleteObject(ctx context.Context, bucketID, key string) error {
	b, err := p.getBucket(ctx, bucketID)
	if err != nil {
		return err
	}
	client, err := buildClient(ctx, b)
	if err != nil {
		return err
	}
	_, err = client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(b.Bucket),
		Key:    aws.String(key),
	})
	return err
}

// AddUsedBytes increments used_bytes on a bucket atomically.
func (p *Pool) AddUsedBytes(ctx context.Context, bucketID string, delta int64) error {
	return p.db.WithContext(ctx).Model(&model.StorageBucket{}).
		Where("id = ?", bucketID).
		Update("used_bytes", gorm.Expr("GREATEST(0, used_bytes + ?)", delta)).Error
}

// BucketCheckResult describes the outcome of an availability probe on a storage bucket.
type BucketCheckResult struct {
	BucketID  string    `json:"bucket_id"`
	Name      string    `json:"name"`
	Available bool      `json:"available"`
	LatencyMs int64     `json:"latency_ms"`
	Error     string    `json:"error,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

const bucketCheckTimeout = 10 * time.Second

func truncateCheckErr(msg string, maxRunes int) string {
	msg = strings.TrimSpace(msg)
	runes := []rune(msg)
	if len(runes) <= maxRunes {
		return msg
	}
	return string(runes[:maxRunes-3]) + "..."
}

// CheckBucketConfig probes a bucket's endpoint and credentials using S3 HeadBucket.
func CheckBucketConfig(ctx context.Context, b *model.StorageBucket) BucketCheckResult {
	start := time.Now()
	checkCtx, cancel := context.WithTimeout(ctx, bucketCheckTimeout)
	defer cancel()

	res := BucketCheckResult{
		BucketID:  b.ID,
		Name:      b.Name,
		CheckedAt: time.Now().UTC(),
	}

	client, err := buildClient(checkCtx, b)
	if err != nil {
		res.LatencyMs = time.Since(start).Milliseconds()
		res.Error = truncateCheckErr(err.Error(), 500)
		return res
	}

	_, err = client.HeadBucket(checkCtx, &s3.HeadBucketInput{
		Bucket: aws.String(b.Bucket),
	})
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = truncateCheckErr(err.Error(), 500)
		return res
	}

	res.Available = true
	return res
}

func (p *Pool) saveCheckResult(ctx context.Context, res BucketCheckResult) error {
	return p.db.WithContext(ctx).Model(&model.StorageBucket{}).
		Where("id = ?", res.BucketID).
		Updates(map[string]any{
			"last_check_at":         res.CheckedAt,
			"last_check_ok":         res.Available,
			"last_check_latency_ms": res.LatencyMs,
			"last_check_error":      res.Error,
		}).Error
}

// CheckBucket probes a single bucket by ID and persists the check result.
func (p *Pool) CheckBucket(ctx context.Context, bucketID string) (*BucketCheckResult, error) {
	b, err := p.getBucket(ctx, bucketID)
	if err != nil {
		return nil, err
	}
	res := CheckBucketConfig(ctx, b)
	if err := p.saveCheckResult(ctx, res); err != nil {
		return nil, err
	}
	return &res, nil
}

// CheckAllBuckets probes every configured bucket concurrently and persists all results.
func (p *Pool) CheckAllBuckets(ctx context.Context) ([]BucketCheckResult, error) {
	var buckets []model.StorageBucket
	if err := p.db.WithContext(ctx).Order("created_at ASC").Find(&buckets).Error; err != nil {
		return nil, err
	}
	if len(buckets) == 0 {
		return []BucketCheckResult{}, nil
	}

	results := make([]BucketCheckResult, len(buckets))
	sem := make(chan struct{}, 5)
	var wg sync.WaitGroup

	for i := range buckets {
		wg.Add(1)
		go func(idx int, b model.StorageBucket) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[idx] = CheckBucketConfig(ctx, &b)
		}(i, buckets[i])
	}
	wg.Wait()

	for _, res := range results {
		if err := p.saveCheckResult(ctx, res); err != nil {
			return nil, err
		}
	}
	return results, nil
}
