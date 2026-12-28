package handler

import (
	"bytes"
	"io"
	"net/http"

	"github.com/fgugnin23/go-metrics/internal/signature"
)

func signatureMiddleware(key string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			response := &bufferedResponse{ResponseWriter: w}
			if verifyRequest(r, key) {
				next.ServeHTTP(response, r)
			} else {
				response.WriteHeader(http.StatusBadRequest)
			}

			w.Header().Set(signature.Header, signature.Sign(response.body.Bytes(), key))
			if response.status != 0 {
				w.WriteHeader(response.status)
			}
			_, _ = response.body.WriteTo(w)
		})
	}
}

func verifyRequest(r *http.Request, key string) bool {
	values := r.Header.Values(signature.Header)
	if len(values) == 0 {
		return true
	}
	if len(values) != 1 || len(values[0]) != signature.HexSize {
		return false
	}
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil || !signature.Verify(body, key, values[0]) {
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return true
}

type bufferedResponse struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (w *bufferedResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *bufferedResponse) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.body.Write(p)
}
