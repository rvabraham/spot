package install

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

const defaultReleaseBase = "https://github.com/rvabraham/spot/releases/download"

func ReleaseBaseOverride() string {
	return os.Getenv("SPOT_RELEASE_BASE_URL")
}

func DefaultScriptURL() string {
	if base := ReleaseBaseOverride(); base != "" {
		return strings.TrimRight(base, "/") + "/channel-stable/install.sh"
	}
	host := os.Getenv("SPOT_PACKAGE_HOST")
	if host != "" {
		return "https://" + host + "/spot/install.sh"
	}
	return defaultReleaseBase + "/channel-stable/install.sh"
}

func FetchScript(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	if client == nil {
		client = http.DefaultClient
	}
	if url == "" {
		url = DefaultScriptURL()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("install script: %s", resp.Status)
	}
	// ? The clean downloader imposes a bounded response.
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > limit {
		return nil, fmt.Errorf("invalid install script size: %d", len(data))
	}
	return data, nil
}
