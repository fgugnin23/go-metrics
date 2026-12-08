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
)

func sendMetric(client http.Client, baseURL string, metric models.Metrics) error {
	body, err := json.Marshal(metric)
	if err != nil {
		return fmt.Errorf("encode metric %s: %w", metric.ID, err)
	}
	_, err = postGzipJSON(&client, baseURL, "/update", body)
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
	return postGzipJSON(&client, baseURL, "/updates/", body)
}

func postGzipJSON(client *http.Client, baseURL, path string, body []byte) (int, error) {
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
