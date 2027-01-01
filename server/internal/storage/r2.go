package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// MaxRemoteObject is the largest archive one request can store in R2.
const MaxRemoteObject = 5_000_000_000

var (
	bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)
	remoteKey  = regexp.MustCompile(`^mods/[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// R2 is a private Cloudflare R2 bucket, spoken to over its S3 API. Every request is a presigned URL, so visitors can be
// given one for a single archive without the bucket being public.
type R2 struct {
	base        string // https://<account>.r2.cloudflarestorage.com/<bucket>
	accessKey   string
	secret      string
	client      *http.Client
	now         func() time.Time
	RedirectFor time.Duration // how long a visitor's link works
}

// Buckets are the R2 buckets in use. The database numbers them from 1 (remote_archives.bucket), in this order.
type Buckets []*R2

// Bucket gives one by its number.
func (b Buckets) Bucket(number int) (*R2, error) {
	if number < 1 || number > len(b) {
		return nil, fmt.Errorf("R2 bucket %d is not set up", number)
	}
	return b[number-1], nil
}

// NewR2 takes the endpoint with or without the bucket's name at its end, as Cloudflare shows it. Without any setting it
// returns nil: archives are then only kept on the server's disk.
func NewR2(endpoint, bucket, accessKey, secret string) (*R2, error) {
	if endpoint == "" && bucket == "" && accessKey == "" && secret == "" {
		return nil, nil
	}
	if endpoint == "" || bucket == "" || accessKey == "" || secret == "" {
		return nil, errors.New("R2_ENDPOINT, R2_BUCKET, R2_ACCESS_KEY_ID and R2_SECRET_ACCESS_KEY belong together")
	}
	if !bucketName.MatchString(bucket) {
		return nil, errors.New("invalid R2_BUCKET")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid R2_ENDPOINT")
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme != "https" && !(u.Scheme == "http" && ip != nil && ip.IsLoopback()) {
		return nil, errors.New("R2_ENDPOINT must start with https://")
	}
	if path := strings.Trim(u.Path, "/"); path != "" && path != bucket {
		return nil, errors.New("R2_ENDPOINT names another bucket than R2_BUCKET")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	transport.ResponseHeaderTimeout = 2 * time.Minute // (an upload is answered once all of it is stored)
	transport.MaxIdleConnsPerHost = 16
	return &R2{base: u.Scheme + "://" + u.Host + "/" + bucket, accessKey: accessKey, secret: secret,
		client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		now:    time.Now, RedirectFor: 6 * time.Hour}, nil
}

// presign signs a request in the URL itself (AWS Signature Version 4). The URL's path must need no escaping.
func presign(method, rawURL, region, accessKey, secret string, query url.Values, at time.Time, expires time.Duration) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	stamp := at.UTC().Format("20060102T150405Z")
	scope := stamp[:8] + "/" + region + "/s3/aws4_request"
	q := url.Values{}
	for name, values := range query {
		q[name] = values
	}
	q.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	q.Set("X-Amz-Credential", accessKey+"/"+scope)
	q.Set("X-Amz-Date", stamp)
	q.Set("X-Amz-Expires", fmt.Sprint(int64(expires/time.Second)))
	q.Set("X-Amz-SignedHeaders", "host")
	encoded := strings.ReplaceAll(q.Encode(), "+", "%20")
	canonical := strings.Join([]string{method, u.EscapedPath(), encoded, "host:" + u.Host + "\n", "host", "UNSIGNED-PAYLOAD"}, "\n")
	hashed := sha256.Sum256([]byte(canonical))
	sign := func(key []byte, text string) []byte {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(text))
		return m.Sum(nil)
	}
	key := sign(sign(sign(sign([]byte("AWS4"+secret), stamp[:8]), region), "s3"), "aws4_request")
	signature := sign(key, "AWS4-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+hex.EncodeToString(hashed[:]))
	return u.Scheme + "://" + u.Host + u.EscapedPath() + "?" + encoded + "&X-Amz-Signature=" + hex.EncodeToString(signature), nil
}

func (s *R2) url(method, key string, query url.Values, expires time.Duration) (string, error) {
	if !remoteKey.MatchString(key) {
		return "", fmt.Errorf("invalid storage path %q", key)
	}
	return presign(method, s.base+"/"+key, "auto", s.accessKey, s.secret, query, s.now(), expires)
}

// VisitorURL is a link to one archive that works for RedirectFor and saves it under the name in disposition.
func (s *R2) VisitorURL(key, disposition string) (string, error) {
	return s.url(http.MethodGet, key, url.Values{
		"response-content-disposition": {disposition},
		"response-content-type":        {"application/zip"},
		"response-cache-control":       {"no-store"},
	}, s.RedirectFor)
}

func (s *R2) do(ctx context.Context, method, key string, body io.Reader, size int64, header http.Header) (*http.Response, error) {
	link, err := s.url(method, key, nil, time.Hour)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, link, body)
	if err != nil {
		return nil, errors.New("invalid R2 request")
	}
	for name, values := range header {
		req.Header[name] = values
	}
	if body != nil {
		req.ContentLength = size
	}
	res, err := s.client.Do(req)
	// The error would name the URL, which is a key to the archive while it lasts: keep it out of the log.
	var failed *url.Error
	if errors.As(err, &failed) {
		err = failed.Err
	}
	if err != nil {
		return nil, fmt.Errorf("R2 %s %s: %w", method, key, err)
	}
	return res, nil
}

var remoteErrorCode = regexp.MustCompile(`<Code>([A-Za-z0-9]{1,64})</Code>`)

func remoteFailure(res *http.Response, method, key string) error {
	defer res.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	code := ""
	if m := remoteErrorCode.FindSubmatch(text); m != nil {
		code = " " + string(m[1])
	}
	return fmt.Errorf("R2 %s %s: status %d%s", method, key, res.StatusCode, code)
}

// Get asks for an archive, or for the part of it a Range header names. The caller closes the answer's body, whose
// status is 200, 206 or 416.
func (s *R2) Get(ctx context.Context, key, byteRange string) (*http.Response, error) {
	header := http.Header{}
	if byteRange != "" {
		header.Set("Range", byteRange)
	}
	res, err := s.do(ctx, http.MethodGet, key, nil, 0, header)
	if err != nil {
		return nil, err
	}
	switch res.StatusCode {
	case http.StatusOK, http.StatusPartialContent, http.StatusRequestedRangeNotSatisfiable:
		return res, nil
	}
	return nil, remoteFailure(res, http.MethodGet, key)
}

func (s *R2) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	// (NopCloser: the transport would close a file it was given)
	res, err := s.do(ctx, http.MethodPut, key, io.NopCloser(body), size, http.Header{"Content-Type": {"application/zip"}})
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return remoteFailure(res, http.MethodPut, key)
	}
	return res.Body.Close()
}

// Delete removes an archive. One that is not there is no error.
func (s *R2) Delete(ctx context.Context, key string) error {
	res, err := s.do(ctx, http.MethodDelete, key, nil, 0, nil)
	if err != nil {
		return err
	}
	switch res.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		return res.Body.Close()
	}
	return remoteFailure(res, http.MethodDelete, key)
}
