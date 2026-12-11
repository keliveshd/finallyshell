package ai

import (
	"context"
	"encoding/json"
	"errors"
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
	if strings.TrimSpace(baseURL) == "" {
		return nil, fmt.Errorf("no API base URL")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	// The first base that answers is the one the chat uses too, since a
	// 404 on the first is retried under /v1 there in the same way.
	var first error
	for _, base := range basesFor(baseURL) {
		out, err := listModelsAt(ctx, style, base, apiKey)
		if err == nil {
			return out, nil
		}
		if first == nil {
			first = err
		}
		var he *HTTPError
		if !errors.As(err, &he) || he.Status != http.StatusNotFound {
			return nil, err
		}
	}
	return nil, first
}

// listModelsAt asks one base URL for the model list.
func listModelsAt(ctx context.Context, style ProviderStyle, base, apiKey string) ([]string, error) {

	var (
		req *http.Request
		err error
	)
	switch style {
	case StyleGoogle:
		// The list is under the version path, and Google's version is
		// v1beta: a base that already ends in one, or in /v1beta, is
		// used as it is rather than having a second version appended.
		path := "/models?key=" + url.QueryEscape(apiKey)
		switch {
		case strings.HasSuffix(base, "/v1beta"):
		case strings.HasSuffix(base, "/v1"):
			base = strings.TrimSuffix(base, "/v1")
			path = "/v1beta" + path
		default:
			path = "/v1beta" + path
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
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
