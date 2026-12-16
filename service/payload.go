// SPDX-License-Identifier: MIT

package service

import (
	"io"
	"net/http"
	"strings"

	"github.com/prometheus/client_golang/prometheus"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
)

// payloadMetrics measure API messages as they travel: bytes on the wire,
// after compression, per procedure, codec (proto or json) and encoding
// (gzip or identity).
type payloadMetrics struct {
	req, res *prometheus.HistogramVec
	methods  map[string]bool // the API's procedures, to keep labels bounded
}

func newPayloadMetrics() *payloadMetrics {
	labels := []string{"procedure", "codec", "encoding"}
	buckets := prometheus.ExponentialBuckets(64, 4, 10) // 64 B to 16 MiB
	m := &payloadMetrics{
		req: prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: "newspaper", Name: "api_request_bytes",
			Help: "Size of an API request body on the wire, after compression.", Buckets: buckets}, labels),
		res: prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: "newspaper", Name: "api_response_bytes",
			Help: "Size of an API response body on the wire, after compression (a stream: all its messages).", Buckets: buckets}, labels),
		methods: map[string]bool{},
	}
	ms := pb.File_newspaper_v1_newspaper_proto.Services().Get(0).Methods()
	for i := range ms.Len() {
		m.methods[string(ms.Get(i).Name())] = true
	}
	return m
}

func (m *payloadMetrics) collectors() []prometheus.Collector {
	return []prometheus.Collector{m.req, m.res}
}

// wrap measures the API calls h serves.
func (m *payloadMetrics) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proc := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]
		if !m.methods[proc] {
			proc = "other"
		}
		codec := "proto"
		if strings.Contains(r.Header.Get("Content-Type"), "json") {
			codec = "json"
		}
		body := &countingReader{r: r.Body}
		r.Body = body
		cw := &countingWriter{ResponseWriter: w}
		h.ServeHTTP(cw, r)
		reqEnc := encodingOf(r.Header.Get("Content-Encoding"), r.Header.Get("Grpc-Encoding"))
		resEnc := encodingOf(w.Header().Get("Content-Encoding"), w.Header().Get("Grpc-Encoding"))
		m.req.WithLabelValues(proc, codec, reqEnc).Observe(float64(body.n))
		m.res.WithLabelValues(proc, codec, resEnc).Observe(float64(cw.n))
	})
}

func encodingOf(vals ...string) string {
	for _, v := range vals {
		if v != "" && v != "identity" {
			return "gzip"
		}
	}
	return "identity"
}

type countingReader struct {
	r io.ReadCloser
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func (c *countingReader) Close() error { return c.r.Close() }

// countingWriter counts what is written, and passes on flushes (streams)
// and the rest through Unwrap (http.ResponseController).
type countingWriter struct {
	http.ResponseWriter
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.n += int64(n)
	return n, err
}

func (c *countingWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *countingWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }
