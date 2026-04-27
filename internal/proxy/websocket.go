// Package proxy — WebSocket tunneling via raw TCP hijacking.
//
// httputil.ReverseProxy strips the Upgrade and Connection hop-by-hop headers,
// which breaks WebSocket handshakes. Instead we:
//  1. Hijack the HTTP connection (grab the raw TCP socket from net/http).
//  2. Dial a direct TCP connection to the backend.
//  3. Replay the original HTTP Upgrade request to the backend.
//  4. Pipe bytes bidirectionally until either side closes.
package proxy

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// isWebSocketUpgrade returns true when the request carries a WebSocket upgrade.
func isWebSocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

// proxyWebSocket tunnels a WebSocket connection to backendURL (e.g. "http://localhost:8080").
// It hijacks the incoming HTTP connection, dials the backend, replays the Upgrade
// request, and then copies bytes in both directions until one side disconnects.
func proxyWebSocket(w http.ResponseWriter, r *http.Request, backendURL string) {
	// ── 1. Hijack the client connection ───────────────────────────────────────
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "WebSocket not supported by this server", http.StatusInternalServerError)
		return
	}
	clientConn, clientBuf, err := hijacker.Hijack()
	if err != nil {
		http.Error(w, "Failed to hijack connection", http.StatusInternalServerError)
		return
	}
	defer clientConn.Close()

	// ── 2. Dial backend over raw TCP ──────────────────────────────────────────
	// Extract host:port from the backend URL.
	host := backendHost(backendURL)
	backendConn, err := net.DialTimeout("tcp", host, 10*time.Second)
	if err != nil {
		// Backend unreachable — send HTTP 502 back over the hijacked conn.
		fmt.Fprintf(clientConn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
		return
	}
	defer backendConn.Close()

	// ── 3. Replay the original Upgrade request to the backend ─────────────────
	// Write the request line.
	requestURI := r.RequestURI
	if requestURI == "" {
		requestURI = r.URL.RequestURI()
	}
	fmt.Fprintf(backendConn, "%s %s HTTP/1.1\r\n", r.Method, requestURI)

	// Forward all headers (including Upgrade, Connection, Sec-WebSocket-Key, etc.)
	for name, values := range r.Header {
		for _, v := range values {
			fmt.Fprintf(backendConn, "%s: %s\r\n", name, v)
		}
	}

	// Ensure the Host header is set to the backend host.
	fmt.Fprintf(backendConn, "Host: %s\r\n", host)
	fmt.Fprintf(backendConn, "\r\n")

	// If the client already sent body bytes into the bufio.Reader buffer, flush them.
	if clientBuf != nil && clientBuf.Reader.Buffered() > 0 {
		buffered := make([]byte, clientBuf.Reader.Buffered())
		clientBuf.Reader.Read(buffered)
		backendConn.Write(buffered)
	}

	// ── 4. Bidirectional pipe ─────────────────────────────────────────────────
	done := make(chan struct{}, 2)

	go func() {
		io.Copy(backendConn, clientConn) // client → backend
		done <- struct{}{}
	}()
	go func() {
		io.Copy(clientConn, backendConn) // backend → client
		done <- struct{}{}
	}()

	// Wait for either direction to finish (connection closed / error).
	<-done
}

// backendHost extracts the host:port from a URL string like "http://localhost:8080".
// Falls back to the raw string if parsing fails.
func backendHost(rawURL string) string {
	// Strip scheme.
	s := strings.TrimPrefix(rawURL, "https://")
	s = strings.TrimPrefix(s, "http://")
	// Strip any path component.
	if idx := strings.Index(s, "/"); idx != -1 {
		s = s[:idx]
	}
	// If no port is present, default to 80.
	if !strings.Contains(s, ":") {
		s += ":80"
	}
	return s
}
