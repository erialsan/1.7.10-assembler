package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type ReleaseAsset struct {
	Name        string `json:"name"`
	DownloadURL string `json:"browser_download_url"`
}

type Release struct {
	TagName string         `json:"tag_name"`
	Assets  []ReleaseAsset `json:"assets"`
}

type GitHubClient struct {
	HTTP     *http.Client
	APIBase  string
	CacheDir string
	Token    string
}

func newGitHubClient(cacheDir string) *GitHubClient {
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		token = os.Getenv("GH_TOKEN")
	}
	return &GitHubClient{
		HTTP:     &http.Client{Timeout: 2 * time.Minute},
		APIBase:  "https://api.github.com",
		CacheDir: cacheDir,
		Token:    token,
	}
}

func splitRepo(repo string) (string, string, error) {
	parts := strings.Split(strings.Trim(strings.TrimSpace(repo), "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("invalid repo %q: expected owner/repo", repo)
	}
	return parts[0], parts[1], nil
}

func (c *GitHubClient) FetchRelease(ctx context.Context, repo, tag string) (*Release, error) {
	owner, name, err := splitRepo(repo)
	if err != nil {
		return nil, err
	}

	var endpoint string
	if tag == "" || strings.EqualFold(tag, "latest") {
		endpoint = fmt.Sprintf("%s/repos/%s/%s/releases/latest", c.APIBase, owner, name)
	} else {
		endpoint = fmt.Sprintf("%s/repos/%s/%s/releases/tags/%s", c.APIBase, owner, name, url.PathEscape(tag))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "modpack-assembler")
	req.Header.Set("Accept", "application/vnd.github+json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch release %s@%s: %w", repo, displayTag(tag), err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("github api %s returned HTTP %d: %s", endpoint, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var rel Release
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, fmt.Errorf("decode release %s: %w", repo, err)
	}
	if rel.TagName == "" {
		return nil, fmt.Errorf("release for %s returned empty tag_name", repo)
	}
	return &rel, nil
}

var excludedModJarSuffixes = []string{
	"-sources.jar",
	"-source.jar",
	"-javadoc.jar",
	"-dev.jar",
	"-dev-preshadow.jar",
	"-dev-prestub.jar",
	"-deobf.jar",
	"-api.jar",
	"-api-predowngrade.jar",
	"-predowngrade.jar",
	"-forgepatches.jar",
	"-deploader.jar",
	"-deploader_stub.jar",
	"+nomixin.jar",
	"-tests.jar",
	"-test.jar",
}

func selectRuntimeJar(assets []ReleaseAsset, glob string) (ReleaseAsset, error) {
	lowerGlob := strings.ToLower(strings.TrimSpace(glob))
	var candidates []ReleaseAsset
	for _, a := range assets {
		lower := strings.ToLower(a.Name)
		if !strings.HasSuffix(lower, ".jar") {
			continue
		}
		if hasExcludedSuffix(lower) {
			continue
		}
		if lowerGlob != "" {
			matched, err := path.Match(lowerGlob, lower)
			if err != nil {
				return ReleaseAsset{}, fmt.Errorf("invalid asset glob %q: %w", glob, err)
			}
			if !matched {
				continue
			}
		}
		candidates = append(candidates, a)
	}
	if len(candidates) == 0 {
		return ReleaseAsset{}, fmt.Errorf("no runtime mod jar matched (glob=%q, available=%s)", glob, formatAssetNames(assets))
	}
	return pickShortest(candidates), nil
}

func selectAssetGlob(assets []ReleaseAsset, glob string) (ReleaseAsset, error) {
	lowerGlob := strings.ToLower(strings.TrimSpace(glob))
	var candidates []ReleaseAsset
	for _, a := range assets {
		matched, err := path.Match(lowerGlob, strings.ToLower(a.Name))
		if err != nil {
			return ReleaseAsset{}, fmt.Errorf("invalid asset glob %q: %w", glob, err)
		}
		if matched {
			candidates = append(candidates, a)
		}
	}
	if len(candidates) == 0 {
		return ReleaseAsset{}, fmt.Errorf("no asset matched %q (available=%s)", glob, formatAssetNames(assets))
	}
	return pickShortest(candidates), nil
}

func hasExcludedSuffix(lowerName string) bool {
	for _, suf := range excludedModJarSuffixes {
		if strings.HasSuffix(lowerName, suf) {
			return true
		}
	}
	return false
}

func pickShortest(candidates []ReleaseAsset) ReleaseAsset {
	slices.SortFunc(candidates, func(a, b ReleaseAsset) int {
		if len(a.Name) != len(b.Name) {
			return len(a.Name) - len(b.Name)
		}
		return strings.Compare(a.Name, b.Name)
	})
	return candidates[0]
}

func formatAssetNames(assets []ReleaseAsset) string {
	names := make([]string, len(assets))
	for i, a := range assets {
		names[i] = a.Name
	}
	return strings.Join(names, ", ")
}

func (c *GitHubClient) DownloadToCache(ctx context.Context, repo, tag string, asset ReleaseAsset) (string, string, error) {
	owner, name, err := splitRepo(repo)
	if err != nil {
		return "", "", err
	}
	destDir := filepath.Join(c.CacheDir, sanitizeElem(owner), sanitizeElem(name), sanitizeElem(tag))
	destPath := filepath.Join(destDir, filepath.Base(asset.Name))

	if info, statErr := os.Stat(destPath); statErr == nil && !info.IsDir() && info.Size() > 0 {
		sum, hashErr := sha256File(destPath)
		if hashErr != nil {
			return "", "", hashErr
		}
		return destPath, sum, nil
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", "", fmt.Errorf("create cache dir: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.DownloadURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "modpack-assembler")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("download %s: %w", asset.DownloadURL, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("download %s returned HTTP %d", asset.DownloadURL, resp.StatusCode)
	}

	tmp, err := os.CreateTemp(destDir, ".dl-*.tmp")
	if err != nil {
		return "", "", err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), resp.Body); err != nil {
		return "", "", fmt.Errorf("write %s: %w", destPath, err)
	}
	if err := tmp.Close(); err != nil {
		return "", "", err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return "", "", err
	}
	ok = true
	return destPath, hex.EncodeToString(h.Sum(nil)), nil
}

func sha256File(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sanitizeElem(s string) string {
	r := strings.NewReplacer("/", "_", "\\", "_", "..", "_")
	return r.Replace(s)
}

func displayTag(tag string) string {
	if tag == "" {
		return "latest"
	}
	return tag
}
