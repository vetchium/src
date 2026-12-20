package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Sample is one series of an instant query result.
type Sample struct {
	Labels map[string]string
	Value  float64
}

// Querier runs a PromQL instant query. The decision logic depends on this
// interface only, so tests feed canned results.
type Querier interface {
	Query(ctx context.Context, expr string, at time.Time) ([]Sample, error)
}

// httpQuerier queries the Prometheus HTTP API of VictoriaMetrics.
type httpQuerier struct {
	base   string
	client *http.Client
}

func newHTTPQuerier(base string) *httpQuerier {
	return &httpQuerier{
		base:   strings.TrimRight(base, "/"),
		client: &http.Client{Timeout: 60 * time.Second},
	}
}

func (q *httpQuerier) Query(
	ctx context.Context, expr string, at time.Time,
) ([]Sample, error) {
	form := url.Values{
		"query": {expr},
		"time":  {strconv.FormatInt(at.Unix(), 10)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		q.base+"/api/v1/query", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := q.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("query %q: HTTP %d: %.200s",
			expr, resp.StatusCode, body)
	}
	return parseQueryResponse(body)
}

type queryResponse struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string  `json:"metric"`
			Value  [2]json.RawMessage `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

// parseQueryResponse decodes a vector result. NaN and infinite values drop
// out, because histogram_quantile answers NaN for a series with no samples.
func parseQueryResponse(body []byte) ([]Sample, error) {
	var r queryResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("decode query response: %w", err)
	}
	if r.Status != "success" {
		return nil, fmt.Errorf("query failed: %s", r.Error)
	}
	if r.Data.ResultType != "vector" {
		return nil, fmt.Errorf("result type %q, want vector", r.Data.ResultType)
	}
	var out []Sample
	for _, item := range r.Data.Result {
		var text string
		if err := json.Unmarshal(item.Value[1], &text); err != nil {
			return nil, fmt.Errorf("decode sample value: %w", err)
		}
		v, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return nil, fmt.Errorf("parse sample value %q: %w", text, err)
		}
		if v != v || v > 1e300 || v < -1e300 {
			continue
		}
		out = append(out, Sample{Labels: item.Metric, Value: v})
	}
	return out, nil
}
