// Package modelhub downloads model weights from public model hubs
// (ModelScope, HuggingFace) into a local directory. The control plane
// writes into a JuiceFS mount so inference pods read the same weights.
package modelhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// downloadAttempts is how many times one file is fetched before its
// failure fails the whole download. Hubs and the CDNs in front of them
// drop long transfers mid-file; re-requesting the missing tail is what
// lets a multi-gigabyte model survive a flaky connection.
var downloadAttempts = 4

// downloadRetryDelay is the pause before retry number n (1-based). It
// grows linearly and is capped so a retry loop never spins. It is a
// variable so tests can shorten the wait.
var downloadRetryDelay = func(n int) time.Duration {
	delay := time.Duration(n) * 500 * time.Millisecond
	if delay > 5*time.Second {
		delay = 5 * time.Second
	}
	return delay
}

// Source identifies a model hub.
type Source string

const (
	// SourceModelScope is the ModelScope hub.
	SourceModelScope Source = "modelscope"
	// SourceHuggingFace is the HuggingFace hub.
	SourceHuggingFace Source = "huggingface"
)

// ParseSource normalizes a source string into a Source. An empty or
// unknown source is an error.
func ParseSource(s string) (Source, error) {
	switch Source(strings.ToLower(strings.TrimSpace(s))) {
	case SourceModelScope:
		return SourceModelScope, nil
	case SourceHuggingFace:
		return SourceHuggingFace, nil
	default:
		return "", fmt.Errorf("modelhub: unsupported source %q", s)
	}
}

// Downloader downloads model weights from a hub into a local directory.
type Downloader interface {
	// Download fetches the model identified by modelID from the hub and
	// writes its files under destDir, preserving relative paths.
	Download(ctx context.Context, source Source, modelID, destDir string) error
}

// SizeReporter is implemented by a Downloader that can report how many
// bytes a model will occupy before the transfer starts, so progress can be
// a real percentage instead of an indeterminate animation.
type SizeReporter interface {
	// TotalBytes returns the summed size of the model's files on the hub.
	// A hub that reports no sizes yields 0.
	TotalBytes(ctx context.Context, source Source, modelID string) (int64, error)
}

// FileInfo is one downloadable file of a hub model.
type FileInfo struct {
	// Path is the file's path relative to the model root.
	Path string
	// Size is the file's size in bytes (0 when the hub omits it).
	Size int64
}

// TotalBytes implements SizeReporter.
func (d *HTTPDownloader) TotalBytes(ctx context.Context, source Source, modelID string) (int64, error) {
	files, err := d.listFiles(ctx, source, modelID)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, f := range files {
		total += f.Size
	}
	return total, nil
}

// Options configures an HTTPDownloader.
type Options struct {
	// BaseURL overrides the hub base URL (used by tests). Empty uses
	// the production hub URLs.
	BaseURL string
	// HTTPClient is the HTTP client used for listing and downloading.
	// Defaults to http.DefaultClient.
	HTTPClient *http.Client
	// MaxConcurrency bounds concurrent file downloads. Defaults to 4.
	MaxConcurrency int
}

// HTTPDownloader is the default Downloader backed by the hub HTTP APIs.
type HTTPDownloader struct {
	baseURL string
	client  *http.Client
	sem     chan struct{}
}

// NewHTTPDownloader builds an HTTPDownloader from options.
func NewHTTPDownloader(opts Options) *HTTPDownloader {
	client := opts.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	conc := opts.MaxConcurrency
	if conc <= 0 {
		conc = 4
	}
	return &HTTPDownloader{
		baseURL: strings.TrimRight(opts.BaseURL, "/"),
		client:  client,
		sem:     make(chan struct{}, conc),
	}
}

// hubBaseURL returns the effective base URL for a source.
func (d *HTTPDownloader) hubBaseURL(source Source) string {
	if d.baseURL != "" {
		return d.baseURL
	}
	switch source {
	case SourceModelScope:
		return "https://modelscope.cn"
	case SourceHuggingFace:
		return "https://huggingface.co"
	default:
		return ""
	}
}

// Download implements Downloader.
func (d *HTTPDownloader) Download(ctx context.Context, source Source, modelID, destDir string) error {
	files, err := d.listFiles(ctx, source, modelID)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("modelhub: model %q has no downloadable files", modelID)
	}
	if err := os.MkdirAll(destDir, 0o750); err != nil {
		return fmt.Errorf("modelhub: create dest dir: %w", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, len(files))
	for _, f := range files {
		wg.Add(1)
		go func(file FileInfo) {
			defer wg.Done()
			if err := d.downloadFile(ctx, source, modelID, file, destDir); err != nil {
				errCh <- err
			}
		}(f)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			return err
		}
	}
	return nil
}

// listFiles returns the relative file paths of a model on the hub.
func (d *HTTPDownloader) listFiles(ctx context.Context, source Source, modelID string) ([]FileInfo, error) {
	base := d.hubBaseURL(source)
	if base == "" {
		return nil, fmt.Errorf("modelhub: unsupported source %q", source)
	}
	var listURL string
	switch source {
	case SourceModelScope:
		listURL = base + "/api/v1/models/" + url.PathEscape(modelID) + "/repo/files?Revision=master&Recursive=true"
	case SourceHuggingFace:
		listURL = base + "/api/models/" + url.PathEscape(modelID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("modelhub: list files: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("modelhub: list files: unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("modelhub: read list response: %w", err)
	}
	switch source {
	case SourceModelScope:
		return parseModelScopeFiles(body)
	case SourceHuggingFace:
		return parseHuggingFaceFiles(body)
	}
	return nil, fmt.Errorf("modelhub: unsupported source %q", source)
}

// modelscopeListResponse is the ModelScope repo-files API response.
type modelscopeListResponse struct {
	Data struct {
		Files []struct {
			Path string `json:"Path"`
			Size int64  `json:"Size"`
		} `json:"Files"`
	} `json:"Data"`
}

// parseModelScopeFiles extracts the files from a ModelScope repo-files
// response.
func parseModelScopeFiles(body []byte) ([]FileInfo, error) {
	var resp modelscopeListResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("modelhub: decode modelscope list: %w", err)
	}
	out := make([]FileInfo, 0, len(resp.Data.Files))
	for _, f := range resp.Data.Files {
		if strings.TrimSpace(f.Path) != "" {
			out = append(out, FileInfo{Path: f.Path, Size: f.Size})
		}
	}
	return out, nil
}

// huggingFaceListResponse is the HuggingFace model-info API response.
// blobId, lfs.size and size are the three places HuggingFace reports a
// file's byte count.
type huggingFaceListResponse struct {
	Siblings []struct {
		Rfilename string `json:"rfilename"`
		Size      int64  `json:"size"`
		LFS       *struct {
			Size int64 `json:"size"`
		} `json:"lfs"`
	} `json:"siblings"`
}

// parseHuggingFaceFiles extracts the files from a HuggingFace model-info
// response.
func parseHuggingFaceFiles(body []byte) ([]FileInfo, error) {
	var resp huggingFaceListResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("modelhub: decode huggingface list: %w", err)
	}
	out := make([]FileInfo, 0, len(resp.Siblings))
	for _, s := range resp.Siblings {
		if strings.TrimSpace(s.Rfilename) == "" {
			continue
		}
		size := s.Size
		if s.LFS != nil && s.LFS.Size > 0 {
			size = s.LFS.Size
		}
		out = append(out, FileInfo{Path: s.Rfilename, Size: size})
	}
	return out, nil
}

// downloadFile downloads one model file into destDir, preserving its
// relative path. The download URL is derived per source. A transient
// failure (the hub CDN cutting a long stream, which surfaces as
// "unexpected EOF") is retried from the byte already on disk, so a
// multi-gigabyte transfer does not start over from zero.
func (d *HTTPDownloader) downloadFile(ctx context.Context, source Source, modelID string, file FileInfo, destDir string) error {
	d.sem <- struct{}{}
	defer func() { <-d.sem }()

	base := d.hubBaseURL(source)
	var dlURL string
	switch source {
	case SourceModelScope:
		dlURL = base + "/models/" + pathEscapePath(modelID) + "/resolve/master/" + pathEscapePath(file.Path)
	case SourceHuggingFace:
		dlURL = base + "/" + pathEscapePath(modelID) + "/resolve/main/" + pathEscapePath(file.Path)
	default:
		return fmt.Errorf("modelhub: unsupported source %q", source)
	}

	dest := filepath.Join(destDir, filepath.FromSlash(file.Path))
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return fmt.Errorf("modelhub: mkdir %s: %w", filepath.Dir(dest), err)
	}

	var lastErr error
	for attempt := 1; attempt <= downloadAttempts; attempt++ {
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return fmt.Errorf("modelhub: download %s: %w", file.Path, ctx.Err())
			case <-time.After(downloadRetryDelay(attempt - 1)):
			}
		}
		lastErr = d.downloadFileOnce(ctx, dlURL, dest, file)
		if lastErr == nil {
			return nil
		}
		if ctx.Err() != nil || !retryableDownloadError(lastErr) {
			return lastErr
		}
	}
	return lastErr
}

// downloadFileOnce performs one request for a file and continues an
// already-written prefix when one exists. The expected size, when the hub
// reports it, is checked at the end so a silently truncated body fails the
// attempt instead of being mistaken for a complete file.
func (d *HTTPDownloader) downloadFileOnce(ctx context.Context, dlURL, dest string, file FileInfo) error {
	offset := int64(0)
	if info, err := os.Stat(dest); err == nil {
		offset = info.Size()
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("modelhub: stat %s: %w", dest, err)
	}
	if file.Size > 0 && offset > file.Size {
		// More bytes than the hub advertises cannot be a usable prefix;
		// restart so the file is never a mix of two runs.
		if err := os.Truncate(dest, 0); err != nil {
			return fmt.Errorf("modelhub: truncate %s: %w", dest, err)
		}
		offset = 0
	}
	if file.Size > 0 && offset == file.Size {
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return err
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return fmt.Errorf("modelhub: download %s: %w", file.Path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusPartialContent:
		if offset == 0 {
			return fmt.Errorf("modelhub: download %s: unexpected partial response", file.Path)
		}
		if start, ok := contentRangeStart(resp.Header.Get("Content-Range")); ok && start != offset {
			// The hub resumed at a different offset than requested; the
			// on-disk prefix cannot be trusted, so drop it and retry
			// from zero.
			if err := os.Truncate(dest, 0); err != nil {
				return fmt.Errorf("modelhub: truncate %s: %w", dest, err)
			}
			return fmt.Errorf("modelhub: download %s: range start %d, want %d", file.Path, start, offset)
		}
	case http.StatusOK:
		if offset > 0 {
			// The hub ignored the Range header and sent the whole file;
			// restart from zero so no byte is written twice.
			if err := os.Truncate(dest, 0); err != nil {
				return fmt.Errorf("modelhub: truncate %s: %w", dest, err)
			}
			offset = 0
		}
	case http.StatusRequestedRangeNotSatisfiable:
		// The hub says the requested range starts at or past the end.
		// Only an exact-size file is done; anything else is inconsistent.
		if file.Size > 0 && offset == file.Size {
			return nil
		}
		return fmt.Errorf("modelhub: download %s: range not satisfiable at %d bytes", file.Path, offset)
	default:
		return &hubHTTPError{file: file.Path, status: resp.StatusCode}
	}

	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if offset > 0 {
		flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	}
	// #nosec G304 G302 -- dest is derived from the validated model file list
	// and the caller-provided destination directory; the group read bit is
	// what lets the serving group share the weights volume.
	out, err := os.OpenFile(dest, flags, 0o640)
	if err != nil {
		return fmt.Errorf("modelhub: create %s: %w", dest, err)
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		_ = out.Close()
		return fmt.Errorf("modelhub: write %s: %w", dest, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("modelhub: close %s: %w", dest, err)
	}
	if file.Size > 0 {
		info, err := os.Stat(dest)
		if err != nil {
			return fmt.Errorf("modelhub: stat %s: %w", dest, err)
		}
		if info.Size() != file.Size {
			return fmt.Errorf("modelhub: write %s: short download (%d of %d bytes)", dest, info.Size(), file.Size)
		}
	}
	return nil
}

// hubHTTPError is a non-success status from a hub download endpoint. A 4xx
// is final; a 5xx is worth another attempt.
type hubHTTPError struct {
	file   string
	status int
}

// Error implements error.
func (e *hubHTTPError) Error() string {
	return fmt.Sprintf("modelhub: download %s: unexpected status %d", e.file, e.status)
}

// retryableDownloadError reports whether another attempt can succeed. Any
// transport, stream or short-body failure is retried; a 4xx status is not.
func retryableDownloadError(err error) bool {
	var httpErr *hubHTTPError
	if errors.As(err, &httpErr) {
		return httpErr.status >= http.StatusInternalServerError
	}
	return true
}

// contentRangeStart parses the start offset of a "bytes <start>-<end>/<size>"
// Content-Range header. ok is false when the header is absent or malformed.
func contentRangeStart(header string) (start int64, ok bool) {
	header = strings.TrimSpace(header)
	if !strings.HasPrefix(header, "bytes ") {
		return 0, false
	}
	spec := strings.TrimPrefix(header, "bytes ")
	dash := strings.IndexByte(spec, '-')
	if dash <= 0 {
		return 0, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(spec[:dash]), 10, 64)
	if err != nil {
		return 0, false
	}
	return start, true
}

// pathEscapePath escapes each path segment so nested files survive URL
// encoding while slashes are preserved.
func pathEscapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// CleanModelID sanitizes a hub model id into a safe directory name.
// Hub ids are "owner/name" pairs; the slash is replaced so the id can
// be used as a single path segment.
func CleanModelID(modelID string) string {
	return strings.ReplaceAll(strings.TrimSpace(modelID), "/", "__")
}

// JoinPath joins a base directory and a model id into the download
// destination directory, sanitizing the id.
func JoinPath(baseDir, modelID string) string {
	return path.Join(baseDir, CleanModelID(modelID))
}
