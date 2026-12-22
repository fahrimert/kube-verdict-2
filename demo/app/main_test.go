package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteStartupFile(t *testing.T) {
	if err := writeStartupFile(t.TempDir()); err != nil {
		t.Fatalf("writable dir: %v", err)
	}
	if err := writeStartupFile(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("unusable dir: want error, got nil")
	}
}

func TestHandler(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	tests := []struct {
		name, dir, target string
		wantStatus        int
		wantNonce         string
	}{
		{"health", t.TempDir(), "/healthz", http.StatusOK, ""},
		{"smoke returns the nonce", t.TempDir(), "/smoke?nonce=abc-123", http.StatusOK, "abc-123"},
		{"smoke without nonce", t.TempDir(), "/smoke", http.StatusBadRequest, ""},
		{"smoke with oversized nonce", t.TempDir(), "/smoke?nonce=" + strings.Repeat("x", maxNonceLen+1), http.StatusBadRequest, ""},
		{"smoke without usable dir", missing, "/smoke?nonce=abc", http.StatusInternalServerError, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			newHandler(tt.dir).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.target, nil))
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tt.wantStatus, rec.Body)
			}
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			if body["nonce"] != tt.wantNonce {
				t.Fatalf("nonce = %q, want %q", body["nonce"], tt.wantNonce)
			}
		})
	}
}

func TestSmokeRemovesItsFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := roundTrip(dir, "value"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("left %d files behind", len(entries))
	}
}
