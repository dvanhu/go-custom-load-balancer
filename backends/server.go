// backend_server.go — a tiny HTTP server used to simulate upstream backends
// during local testing.  Run 3 instances on ports 3001, 3002, 3003.
//
// Usage:
//
//	go run backends/server.go -port 3001 -name "backend-1"
//	go run backends/server.go -port 3002 -name "backend-2"
//	go run backends/server.go -port 3003 -name "backend-3"
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

var (
	port    = flag.String("port", "3001", "port to listen on")
	name    = flag.String("name", "backend", "friendly name for this server")
	latency = flag.Duration("latency", 0, "artificial latency to inject")
	fail    = flag.Bool("fail", false, "always return 500 (simulate failure)")
)

var requestCount int64

func main() {
	flag.Parse()

	mux := http.NewServeMux()

	// Health check endpoint — the load balancer probes this.
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if *fail {
			http.Error(w, "simulated failure", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status": "ok",
			"server": *name,
		})
	})

	// Echo endpoint — returns useful debug info so you can see which
	// backend handled the request.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if *latency > 0 {
			time.Sleep(*latency)
		}
		if *fail {
			http.Error(w, "simulated failure", http.StatusInternalServerError)
			return
		}

		n := atomic.AddInt64(&requestCount, 1)

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Served-By", *name)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"server":        *name,
			"port":          *port,
			"path":          r.URL.Path,
			"method":        r.Method,
			"request_count": n,
			"timestamp":     time.Now().Format(time.RFC3339),
			"headers": map[string]string{
				"X-Forwarded-For":   r.Header.Get("X-Forwarded-For"),
				"X-Real-IP":         r.Header.Get("X-Real-IP"),
				"X-Forwarded-Proto": r.Header.Get("X-Forwarded-Proto"),
				"X-Forwarded-Host":  r.Header.Get("X-Forwarded-Host"),
			},
		})

		log.Printf("[%s] %s %s — request #%d\n", *name, r.Method, r.URL.Path, n)
	})

	addr := fmt.Sprintf(":%s", *port)
	log.Printf("[%s] listening on %s (fail=%v latency=%v)\n",
		*name, addr, *fail, *latency)

	if err := http.ListenAndServe(addr, mux); err != nil {
		fmt.Fprintf(os.Stderr, "backend server error: %v\n", err)
		os.Exit(1)
	}
}
