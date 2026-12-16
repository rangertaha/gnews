// SPDX-License-Identifier: MIT

// Package ollama is a small client for a local Ollama server's HTTP API:
// embeddings and chat, for offline work (topics, stories) that never runs
// on the crawl path.
package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// DefaultURL is where Ollama listens by default.
const DefaultURL = "http://localhost:11434"

// Client talks to one Ollama server.
type Client struct {
	URL  string
	HTTP *http.Client
}

// New returns a client for url ("" for DefaultURL).
func New(url string) *Client {
	if url == "" {
		url = DefaultURL
	}
	return &Client{URL: strings.TrimRight(url, "/"), HTTP: &http.Client{Timeout: 10 * time.Minute}}
}

func (c *Client) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("ollama %s: %s: %s", path, resp.Status, bytes.TrimSpace(msg))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Embed returns model's embedding of each text, in order.
func (c *Client) Embed(ctx context.Context, model string, texts []string) ([][]float32, error) {
	var out struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err := c.post(ctx, "/api/embed", map[string]any{"model": model, "input": texts}, &out); err != nil {
		return nil, err
	}
	if len(out.Embeddings) != len(texts) {
		return nil, fmt.Errorf("ollama: %d embeddings for %d texts", len(out.Embeddings), len(texts))
	}
	return out.Embeddings, nil
}

// Chat sends one user message to model and returns the reply. A non-nil
// format (a JSON schema) makes the model answer in that shape.
func (c *Client) Chat(ctx context.Context, model, prompt string, format any) (string, error) {
	in := map[string]any{
		"model":    model,
		"stream":   false,
		"options":  map[string]any{"temperature": 0},
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	}
	if format != nil {
		in["format"] = format
	}
	var out struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := c.post(ctx, "/api/chat", in, &out); err != nil {
		return "", err
	}
	return out.Message.Content, nil
}

// Cosine is the cosine similarity of a and b (0 if either is zero).
func Cosine(a, b []float32) float32 {
	var dot, na, nb float64
	for i := range min(len(a), len(b)) {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return float32(dot / (math.Sqrt(na) * math.Sqrt(nb)))
}
