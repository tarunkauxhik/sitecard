//go:build sitecard_egress_proxy

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/stripe/smokescreen/pkg/smokescreen"
	"golang.org/x/net/netutil"
)

const (
	listenAddress = "0.0.0.0:4750"
	maxClients    = 64
	maxTunnels    = 48
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		slog.Error("egress proxy startup failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	// goproxy can otherwise use a proxy injected through Docker's environment.
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy"} {
		if err := os.Unsetenv(name); err != nil {
			return fmt.Errorf("disable inherited upstream proxy: %w", err)
		}
	}
	config := smokescreen.NewConfig()
	for _, path := range []string{"/etc/smokescreen/deny.txt", "/etc/smokescreen/extra-deny.txt"} {
		if err := loadDenyRanges(config, path); err != nil {
			return fmt.Errorf("load deny ranges from %s: %w", path, err)
		}
	}
	config.ConnectTimeout = 5 * time.Second
	config.DNSTimeout = 3 * time.Second
	config.IdleTimeout = 30 * time.Second
	config.ReadHeaderTimeout = 5 * time.Second
	config.ReadTimeout = 30 * time.Second
	config.WriteTimeout = 45 * time.Second
	config.ExitTimeout = 5 * time.Second
	config.TransportMaxIdleConns = maxClients
	config.TransportMaxIdleConnsPerHost = 4
	config.MaxConcurrentConnectTunnels = maxTunnels
	config.PostDecisionRequestHandler = checkRequest
	config.RejectResponseHandler = redactRejection

	// Upstream request logs include client socket addresses and trace headers.
	config.Log.SetOutput(io.Discard)
	log.SetOutput(io.Discard)
	if err := config.Validate(); err != nil {
		return fmt.Errorf("validate proxy config: %w", err)
	}

	listener, err := net.Listen("tcp4", listenAddress)
	if err != nil {
		return fmt.Errorf("listen for proxy clients: %w", err)
	}
	config.Listener = netutil.LimitListener(listener, maxClients)
	slog.Info("egress proxy listening", "address", listenAddress, "max_clients", maxClients, "max_tunnels", maxTunnels)
	smokescreen.StartWithConfig(config, nil)
	return nil
}

func loadDenyRanges(config *smokescreen.Config, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for line := 1; scanner.Scan(); line++ {
		prefix, _, _ := strings.Cut(scanner.Text(), "#")
		prefix = strings.TrimSpace(prefix)
		if prefix != "" {
			if err := config.SetDenyRanges([]string{prefix}); err != nil {
				return fmt.Errorf("invalid CIDR at line %d", line)
			}
		}
	}
	return scanner.Err()
}

func checkRequest(req *http.Request) error {
	if len(req.Header.Values("X-Upstream-Https-Proxy")) != 0 {
		return errors.New("client-selected upstream proxy is disabled")
	}
	if req.Method == http.MethodConnect {
		_, port, err := net.SplitHostPort(req.Host)
		if err == nil && port == "443" {
			return nil
		}
		return errors.New("CONNECT requires port 443")
	}
	if req.URL.Scheme == "http" && req.URL.Host != "" && req.URL.User == nil {
		port := req.URL.Port()
		if port == "" || port == "80" {
			return nil
		}
	}
	return errors.New("HTTP proxy requests require port 80")
}

func redactRejection(resp *http.Response) {
	if resp.StatusCode == http.StatusProxyAuthRequired {
		slog.Warn("egress request denied", "status", resp.StatusCode)
	}
	message := resp.Status + "\n"
	resp.Body = io.NopCloser(strings.NewReader(message))
	resp.ContentLength = int64(len(message))
	resp.Header.Set("Content-Length", strconv.Itoa(len(message)))
	resp.Header.Set("X-Smokescreen-Error", resp.Status)
}
