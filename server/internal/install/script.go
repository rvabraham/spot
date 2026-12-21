package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
)

func DefaultScriptURL() string {
	host := os.Getenv("SPOT_PACKAGE_HOST")
	if host == "" {
		return ""
	}
	return "https://" + host + "/spot/install.sh"
}

func FetchScript(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	if client == nil {
		client = http.DefaultClient
	}
	if url == "" {
		url = DefaultScriptURL()
		if url == "" {
			return nil, errors.New("set SPOT_PACKAGE_HOST to a Spot package host")
		}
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
