package verify

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// TestContainerLog lists the answers of the API server for the crashed
// container and for the one that replaced it, one pair per attempt.
func TestContainerLog(t *testing.T) {
	const gone = "unable to retrieve container logs for containerd://7d6919"
	type answers struct{ previous, current string }
	crashed := corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}}
	tests := []struct {
		name      string
		last      corev1.ContainerState
		answers   []answers
		want      string
		wantCalls int
	}{
		{"healthy", corev1.ContainerState{}, []answers{{"", "listening"}}, "listening", 2},
		{"healthy and quiet", corev1.ContainerState{}, []answers{{"", ""}}, "", 2},
		{"crashed", crashed, []answers{{"read-only file system", "starting"}}, "read-only file system", 1},
		{"crashed without output", crashed, []answers{{"", "starting"}}, "starting", 2},
		{"removed, replacement has the error", crashed, []answers{{gone, "read-only file system"}}, "read-only file system", 2},
		{"removed, next crash has the error", crashed, []answers{{gone, ""}, {gone, gone}, {"read-only file system", ""}}, "read-only file system", 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				previous := r.URL.Query().Get("previous") == "true"
				// Every attempt makes two requests, unless the first one is enough.
				answer := tt.answers[min(calls/2, len(tt.answers)-1)]
				calls++
				if previous {
					_, _ = fmt.Fprint(w, answer.previous)
				} else {
					_, _ = fmt.Fprint(w, answer.current)
				}
			}))
			defer server.Close()
			client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "demo-1", Namespace: "ns"}}
			got := Experiment{Client: client}.containerLog(t.Context(), pod, corev1.ContainerStatus{Name: "demo", LastTerminationState: tt.last})
			if got != tt.want {
				t.Errorf("log = %q, want %q", got, tt.want)
			}
			if calls > tt.wantCalls {
				t.Errorf("%d requests, want at most %d", calls, tt.wantCalls)
			}
		})
	}
}

// TestLostLogIsNoEvidence makes sure that the kubelet's own words never appear
// as the output of the application.
func TestLostLogIsNoEvidence(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "unable to retrieve container logs for containerd://7d6919")
	}))
	defer server.Close()
	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "demo-1", Namespace: "ns"}}
	if got := (Experiment{Client: client}).containerLog(t.Context(), pod, corev1.ContainerStatus{Name: "demo"}); got != "" {
		t.Errorf("log = %q, want none", got)
	}
}
