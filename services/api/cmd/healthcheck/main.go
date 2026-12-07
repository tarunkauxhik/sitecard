// Command healthcheck probes the API from inside its container.
package main

import (
	"fmt"
	"net/http"
	"os"
	"time"
)

func main() {
	client := &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.Get("http://127.0.0.1:8090/healthz")
	if err != nil {
		fmt.Fprintf(os.Stderr, "api health check: %v\n", err)
		os.Exit(1)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "api health check: HTTP %d\n", response.StatusCode)
		os.Exit(1)
	}
}
