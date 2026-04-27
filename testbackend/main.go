// testbackend is a minimal HTTP server used to test Tiding locally.
// Launch it multiple times on different ports to simulate a backend pool.
//
//   go run ./testbackend -port 9001
//   go run ./testbackend -port 9002
//   go run ./testbackend -port 9003
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"
)

func main() {
	port := flag.Int("port", 9001, "port to listen on")
	flag.Parse()

	addr := fmt.Sprintf(":%d", *port)

	mux := http.NewServeMux()

	// /healthz — Tiding's health checker polls this.
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "ok (backend :%d)\n", *port)
	})

	// / — echo back which backend handled the request.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w,
			"Hello from backend :%d\n  method: %s\n  path:   %s\n  time:   %s\n",
			*port, r.Method, r.URL.Path, time.Now().Format(time.RFC3339),
		)
	})

	log.Printf("testbackend listening on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}
