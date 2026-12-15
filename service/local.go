// SPDX-License-Identifier: MIT

package service

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ListenSocket listens on the Unix socket at path for local clients. Every
// user on the machine may connect: the socket is mode 666 in a directory
// they can enter. A stale socket left by a crash is replaced; one a running
// server still answers on is not. The socket is removed when the listener
// closes.
func ListenSocket(path string) (net.Listener, error) {
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket", path)
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			_ = c.Close()
			return nil, fmt.Errorf("%s is in use by another server", path)
		}
		_ = os.Remove(path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o666); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

// LocalServer returns the server for local clients, to serve on a
// ListenSocket listener: the whole API with gRPC and protobuf (any Connect
// protocol works), plus the probes and /mcp.
func (s *Service) LocalServer(mcp http.Handler) *http.Server {
	return s.newServer("", s.Handler(mcp))
}

// Server returns the public server at addr: the API with JSON bodies over
// plain HTTP (the Connect protocol), plus the probes, /metrics and /mcp.
// gRPC and protobuf requests are refused; they are for the local socket.
func (s *Service) Server(addr string, mcp http.Handler) *http.Server {
	return s.newServer(addr, jsonOnly(s.Handler(mcp)))
}

func (s *Service) newServer(addr string, h http.Handler) *http.Server {
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		Protocols:         &protocols,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
}

// errJSONOnly is what the public address answers to a binary API request.
var errJSONOnly = errors.New(`this address takes JSON: send Content-Type: application/json (gRPC and protobuf are for the local socket)`)

// jsonOnly lets through API calls with JSON bodies (Connect unary
// application/json, streaming application/connect+json) and everything
// that is not an API call.
func jsonOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/newspaper.v1.") {
			ct, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
			switch strings.TrimSpace(strings.ToLower(ct)) {
			case "application/json", "application/connect+json":
			default:
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnsupportedMediaType)
				_, _ = fmt.Fprintf(w, `{"code":"invalid_argument","message":%q}`+"\n", errJSONOnly.Error())
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
