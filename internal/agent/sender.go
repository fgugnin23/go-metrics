package agent

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	models "github.com/fgugnin23/go-metrics/internal/model"
	"github.com/fgugnin23/go-metrics/internal/retry"
)

func sendMetric(client http.Client, baseURL string, metric models.Metrics) error {
	body, err := json.Marshal(metric)
	if err != nil {
		return fmt.Errorf("encode metric %s: %w", metric.ID, err)
	}
	_, err = postGzipJSON(client, baseURL, "/update", body)
	return err
}

func sendBatch(client http.Client, baseURL string, metrics []models.Metrics) (int, error) {
	if len(metrics) == 0 {
		return 0, nil
	}
	body, err := json.Marshal(metrics)
	if err != nil {
		return 0, fmt.Errorf("encode metrics batch: %w", err)
	}

	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return postGzipJSON(client, baseURL, "/updates/", body)
}

func postGzipJSON(client http.Client, baseURL, path string, body []byte) (int, error) {
	url := strings.TrimRight(baseURL, "/") + path
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(body); err != nil {
		_ = writer.Close()
		return 0, fmt.Errorf("compress request %s: %w", url, err)
	}
	if err := writer.Close(); err != nil {
		return 0, fmt.Errorf("compress request %s: %w", url, err)
	}

	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(compressed.Bytes()))
	if err != nil {
		return 0, fmt.Errorf("build request %s: %w", url, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")

	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client.Transport = &retryTransport{base: transport}
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("send request %s: %w", url, err)
	}

	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("запрос на адрес %s: неожиданный статус %d", url, resp.StatusCode)
	}

	return resp.StatusCode, nil
}

type retryTransport struct {
	base    http.RoundTripper
	backoff retry.Backoff
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	getBody := req.GetBody
	if req.Body != nil {
		defer req.Body.Close()
		if getBody == nil {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, fmt.Errorf("read request body: %w", err)
			}
			getBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
		}
	}

	var resp *http.Response
	err := t.backoff.Do(req.Context(), retry.IsTransientDialError, func() error {
		attempt := req.Clone(req.Context())
		if getBody != nil {
			body, err := getBody()
			if err != nil {
				return err
			}
			attempt.Body = body
		}
		attemptResp, err := t.base.RoundTrip(attempt)
		if err != nil {
			if attemptResp != nil && attemptResp.Body != nil {
				_ = attemptResp.Body.Close()
			}
			return err
		}
		resp = attemptResp
		return nil
	})
	return resp, err
}
