package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// ListModels asks the provider which models the key may use, for the
// model field's "fetch" button. The wire styles list them differently:
// OpenAI-style and Anthropic-style both answer {"data":[{"id":...}]},
// Google answers {"models":[{"name":"models/..."}]} with the key in the
// query. A provider that answers something else fails with the status
// and a snippet, as a chat does.
func ListModels(ctx context.Context, style ProviderStyle, baseURL, apiKey string) ([]string, error) {
	base := strings.TrimRight(baseURL, "/")
	if base == "" {
		return nil, fmt.Errorf("no API base URL")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var (
		req *http.Request
		err error
	)
	switch style {
	case StyleGoogle:
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, base+"/models?key="+url.QueryEscape(apiKey), nil)
	default:
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	}
	if err != nil {
		return nil, err
	}
	switch style {
	case StyleAnthropic:
		req.Header.Set("x-api-key", apiKey)
		req.Header.Set("anthropic-version", "2023-06-01")
	case StyleGoogle:
		// The key is in the query: Google takes no Authorization header.
	default:
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, &HTTPError{Status: resp.StatusCode, Body: string(body), URL: req.URL.String()}
	}

	var ids []string
	if style == StyleGoogle {
		var out struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, fmt.Errorf("parse the model list: %w", err)
		}
		for _, m := range out.Models {
			ids = append(ids, strings.TrimPrefix(m.Name, "models/"))
		}
	} else {
		var out struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, fmt.Errorf("parse the model list: %w", err)
		}
		for _, m := range out.Data {
			ids = append(ids, m.ID)
		}
	}

	// Servers repeat ids across groups and leave blanks; a sorted,
	// deduplicated list is what a picker wants.
	seen := make(map[string]bool, len(ids))
	out := ids[:0]
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}
