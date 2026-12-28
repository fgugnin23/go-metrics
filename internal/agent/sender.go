package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	models "github.com/fgugnin23/go-metrics/internal/model"
	"github.com/fgugnin23/go-metrics/internal/retry"
	"github.com/fgugnin23/go-metrics/internal/signature"
)

func sendReports(ctx context.Context, cfg SenderConfig, jobs <-chan agentState, unsent chan<- int64) {
	client := http.Client{}
	for {
		var snapshot agentState
		select {
		case <-ctx.Done():
			return
		case snapshot = <-jobs:
		}

		err := snapshot.report(ctx, client, cfg)
		if err == nil {
			log.Println("Метрики отправлены на сервер, всего опросов:", snapshot.totalPolls)
			continue
		}
		if ctx.Err() != nil {
			return
		}
		log.Println("Ошибка при отправке метрик:", err)
		select {
		case unsent <- snapshot.pollCount.value:
		case <-ctx.Done():
			return
		}
	}
}

func sendBatch(ctx context.Context, client http.Client, cfg SenderConfig, metrics []models.Metrics) error {
	body, err := json.Marshal(metrics)
	if err != nil {
		return fmt.Errorf("encode metrics batch: %w", err)
	}

	url := strings.TrimRight(cfg.ServerBaseURL, "/") + "/updates/"
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(body); err != nil {
		_ = writer.Close()
		return fmt.Errorf("compress request %s: %w", url, err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("compress request %s: %w", url, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(compressed.Bytes()))
	if err != nil {
		return fmt.Errorf("build request %s: %w", url, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	if cfg.Key != "" {
		req.Header.Set(signature.Header, signature.Sign(compressed.Bytes(), cfg.Key))
	}

	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client.Transport = &retryTransport{base: transport}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("send request %s: %w", url, err)
	}

	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("запрос на адрес %s: неожиданный статус %d", url, resp.StatusCode)
	}

	return nil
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
