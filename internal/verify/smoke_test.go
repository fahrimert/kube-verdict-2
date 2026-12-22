package verify

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func demoService() *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Name: "http", Port: 80}}},
	}
}

func TestHTTPSmoke(t *testing.T) {
	reply := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = fmt.Fprint(w, strings.ReplaceAll(body, "NONCE", r.URL.Query().Get("nonce")))
		}
	}
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    Result
	}{
		{"value comes back", reply(200, `{"nonce":"NONCE"}`), Passed},
		{"canned answer", reply(200, `{"nonce":"abc"}`), Failed},
		{"not JSON", reply(200, `ok`), Failed},
		{"application error", reply(500, `{"error":"read-only file system"}`), Failed},
		{"application unavailable", reply(503, `busy`), Failed},
		{"right value with an error status", reply(500, `{"nonce":"NONCE"}`), Failed},
		{"no endpoints, reported by the API server", reply(503, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"ServiceUnavailable","code":503}`), Unknown},
		{"connection lost", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, Unknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths <- r.URL.Path
				tt.handler(w, r)
			}))
			defer server.Close()
			client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			got := HTTPSmoke(client, demoService())(t.Context(), "ns")
			if got.Result != tt.want {
				t.Errorf("result = %q (%s), want %q", got.Result, got.Detail, tt.want)
			}
			if want := "/api/v1/namespaces/ns/services/http:demo:http/proxy/smoke"; <-paths != want {
				t.Errorf("the request did not go to %q", want)
			}
		})
	}
}
