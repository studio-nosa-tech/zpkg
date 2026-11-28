package bump

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const maxResponse = 8 << 20 // 8 MiB

// httpFetcher performs upstream API requests with a timeout, an optional
// GitHub token and an ETag cache. It never follows a non-http(s) scheme.
type httpFetcher struct {
	client   *http.Client
	cacheDir string
	token    string
}

func newHTTPFetcher(cacheDir string) *httpFetcher {
	return &httpFetcher{
		client:   &http.Client{Timeout: 45 * time.Second},
		cacheDir: cacheDir,
		token:    firstEnv("GITHUB_TOKEN", "GH_TOKEN"),
	}
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// get returns the body of rawurl. accept selects the representation. When an
// ETag cache entry exists it is revalidated with If-None-Match.
func (h *httpFetcher) get(ctx context.Context, rawurl, accept string) ([]byte, error) {
	if !strings.HasPrefix(rawurl, "https://") && !strings.HasPrefix(rawurl, "http://") {
		return nil, fmt.Errorf("%s: unsupported URL scheme", rawurl)
	}
	cacheBase := ""
	if h.cacheDir != "" {
		key := sha256.Sum256([]byte(accept + "\n" + rawurl))
		cacheBase = filepath.Join(h.cacheDir, "upstream", hex.EncodeToString(key[:]))
	}
	var etag string
	if cacheBase != "" {
		if b, err := os.ReadFile(cacheBase + ".etag"); err == nil {
			etag = strings.TrimSpace(string(b))
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawurl, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "zpkg-bump/1")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if h.token != "" && strings.HasPrefix(rawurl, "https://api.github.com/") {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified && cacheBase != "" {
		return os.ReadFile(cacheBase + ".body")
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		if reset := resp.Header.Get("X-RateLimit-Reset"); reset != "" {
			if n, err := strconv.ParseInt(reset, 10, 64); err == nil {
				return nil, fmt.Errorf("%s: rate limited until %s", rawurl, time.Unix(n, 0).Format(time.RFC3339))
			}
		}
		if retry := resp.Header.Get("Retry-After"); retry != "" {
			return nil, fmt.Errorf("%s: rate limited (retry after %s)", rawurl, retry)
		}
		return nil, fmt.Errorf("%s: %s", rawurl, resp.Status)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", rawurl, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxResponse {
		return nil, fmt.Errorf("%s: response larger than %d bytes", rawurl, maxResponse)
	}
	if cacheBase != "" && resp.Header.Get("ETag") != "" {
		if err := os.MkdirAll(filepath.Dir(cacheBase), 0o755); err == nil {
			_ = os.WriteFile(cacheBase+".body", body, 0o644)
			_ = os.WriteFile(cacheBase+".etag", []byte(resp.Header.Get("ETag")+"\n"), 0o644)
		}
	}
	return body, nil
}

func (h *httpFetcher) getJSON(ctx context.Context, rawurl, accept string, out any) error {
	body, err := h.get(ctx, rawurl, accept)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%s: invalid JSON: %w", rawurl, err)
	}
	return nil
}
