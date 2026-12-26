// Command demo is a small HTTP service that needs one writable directory: /tmp,
// or the one that its image names in DEMO_DIR.
//
// It is the test subject for KubeVerdict: it runs normally with a writable
// root filesystem and fails once the root filesystem is made read-only.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

const (
	listenAddr  = ":8080"
	defaultDir  = "/tmp"
	maxNonceLen = 128
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("demo: %v", err)
	}
}

func run() error {
	workDir := cmp.Or(os.Getenv("DEMO_DIR"), defaultDir)
	if err := writeStartupFile(workDir); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	server := &http.Server{
		Addr:              listenAddr,
		Handler:           newHandler(workDir),
		ReadHeaderTimeout: 5 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ListenAndServe() }()
	log.Printf("demo: listening on %s", listenAddr)

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}

// writeStartupFile makes a writable work directory a hard startup requirement.
func writeStartupFile(dir string) error {
	path := filepath.Join(dir, "kube-verdict-2-demo.started")
	if err := os.WriteFile(path, []byte("started\n"), 0o600); err != nil {
		return fmt.Errorf("write startup file: %w", err)
	}
	return nil
}

func newHandler(dir string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /smoke", func(w http.ResponseWriter, r *http.Request) {
		nonce := r.URL.Query().Get("nonce")
		if nonce == "" || len(nonce) > maxNonceLen {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "nonce must be 1 to 128 bytes"})
			return
		}
		got, err := roundTrip(dir, nonce)
		if err != nil {
			log.Printf("demo: smoke: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"nonce": got})
	})
	return mux
}

// roundTrip writes value to a temporary file and returns what it reads back.
func roundTrip(dir, value string) (_ string, err error) {
	file, err := os.CreateTemp(dir, "smoke-*")
	if err != nil {
		return "", fmt.Errorf("create smoke file: %w", err)
	}
	path := file.Name()
	defer func() { err = errors.Join(err, os.Remove(path)) }()

	_, writeErr := file.WriteString(value)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return "", fmt.Errorf("write smoke file: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read smoke file: %w", err)
	}
	return string(data), nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("demo: write response: %v", err)
	}
}
