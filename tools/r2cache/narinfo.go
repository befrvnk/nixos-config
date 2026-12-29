package r2cache

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	headTimeout     = 15 * time.Second
	maxHeadAttempts = 3
)

// Overridable in unit tests.
var httpRetryDelay = 2 * time.Second

// StorePathHash extracts the 32-character Nix store hash prefix from a store
// path (`/nix/store/<hash>-<name>`).
func StorePathHash(storePath string) (string, bool) {
	rest := strings.TrimPrefix(storePath, "/nix/store/")
	if rest == "" || rest == storePath {
		return "", false
	}
	hash, _, _ := strings.Cut(rest, "-")
	if hash == "" {
		return "", false
	}
	return hash, true
}

// ParseNarinfo extracts the `URL:` field and `References:` entries from a
// `.narinfo` file.
func ParseNarinfo(content string) (narURL string, refs []string) {
	for _, line := range strings.Split(content, "\n") {
		if narURL == "" {
			if after, ok := strings.CutPrefix(line, "URL: "); ok {
				fields := strings.Fields(after)
				if len(fields) > 0 {
					narURL = fields[0]
				}
				continue
			}
		}
		if refs == nil {
			if after, ok := strings.CutPrefix(line, "References: "); ok {
				refs = strings.Fields(after)
			}
		}
	}
	return narURL, refs
}

func narinfoURL(baseURL, hash string) string {
	return strings.TrimRight(baseURL, "/") + "/" + hash + ".narinfo"
}

// NarinfoExists performs a HEAD request (with retries) against baseURL for the
// given store path's `.narinfo`.
func NarinfoExists(ctx context.Context, client *http.Client, baseURL, storePath string) bool {
	hash, ok := StorePathHash(storePath)
	if !ok {
		return false
	}
	return narinfoHashExists(ctx, client, baseURL, hash, maxHeadAttempts)
}

func narinfoHashExists(ctx context.Context, client *http.Client, baseURL, hash string, attempts int) bool {
	if client == nil {
		client = http.DefaultClient
	}
	url := narinfoURL(baseURL, hash)
	for attempt := 0; attempt < attempts; attempt++ {
		if ctx.Err() != nil {
			return false
		}
		reqCtx, cancel := context.WithTimeout(ctx, headTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, url, nil)
		if err != nil {
			cancel()
			return false
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			cancel()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return true
			}
			// Do not retry definite 404/410 misses.
			if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
				return false
			}
		} else {
			cancel()
		}
		if attempt+1 < attempts {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(httpRetryDelay):
			}
		}
	}
	return false
}

// FilterUncachedPaths returns storePaths not present in r2PublicURL or any
// upstream cache, preserving input order.
func FilterUncachedPaths(ctx context.Context, client *http.Client, r2PublicURL string, upstreams []string, storePaths []string, concurrency int) []string {
	if len(storePaths) == 0 {
		return nil
	}
	if concurrency < 1 {
		concurrency = 1
	}
	keep := make([]bool, len(storePaths))
	jobs := make(chan int, len(storePaths))
	for i := range storePaths {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	workers := min(concurrency, len(storePaths))
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					return
				}
				hash, ok := StorePathHash(storePaths[idx])
				if !ok {
					continue
				}
				if narinfoHashExists(ctx, client, r2PublicURL, hash, 1) {
					continue
				}
				cachedUpstream := false
				for _, upstream := range upstreams {
					if narinfoHashExists(ctx, client, upstream, hash, 1) {
						cachedUpstream = true
						break
					}
				}
				if !cachedUpstream {
					keep[idx] = true
				}
			}
		}()
	}
	wg.Wait()

	var result []string
	for i, path := range storePaths {
		if keep[i] {
			result = append(result, path)
		}
	}
	return result
}
