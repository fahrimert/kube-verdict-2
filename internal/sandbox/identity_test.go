package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestLoadKubeconfig(t *testing.T) {
	t.Parallel()
	const contextEntry = "- {name: CONTEXT, context: {cluster: c, user: u}}\n"
	config := func(context, server, extra string) string {
		return "apiVersion: v1\nkind: Config\ncurrent-context: " + context + "\n" +
			"clusters:\n- {name: c, cluster: {server: \"" + server + "\"}}\n" +
			"users:\n- {name: u, user: {}}\n" +
			"contexts:\n" + strings.ReplaceAll(contextEntry, "CONTEXT", context) + extra
	}
	const own = "kind-" + testCluster
	tests := []struct{ name, config, wantErr string }{
		{"own cluster", config(own, "https://127.0.0.1:6443", ""), ""},
		{"another context", config("kubernetes-admin@staging", "https://127.0.0.1:6443", ""), "context is"},
		{"remote address", config(own, "https://10.0.0.5:6443", ""), "not a local"},
		{"host name", config(own, "https://staging.example.com:6443", ""), "not a local"},
		{"no TLS", config(own, "http://127.0.0.1:8080", ""), "not a local"},
		{"second context", config(own, "https://127.0.0.1:6443", strings.ReplaceAll(contextEntry, "CONTEXT", "other")), "2 contexts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "kubeconfig")
			if err := os.WriteFile(path, []byte(tt.config), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := loadKubeconfig(path, testCluster)
			if tt.wantErr == "" {
				if err != nil || got.Host != "https://127.0.0.1:6443" {
					t.Fatalf("got %v, %v", got, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestVerifyNodes(t *testing.T) {
	t.Parallel()
	node := func(name string, ready corev1.ConditionStatus) *corev1.Node {
		return &corev1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Status:     corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: ready}}},
		}
	}
	const own = testCluster + "-control-plane"
	tests := []struct {
		name    string
		nodes   []*corev1.Node
		wantErr string
	}{
		{"own node", []*corev1.Node{node(own, corev1.ConditionTrue)}, ""},
		{"own node, not ready", []*corev1.Node{node(own, corev1.ConditionFalse)}, "not ready"},
		{"node of another cluster", []*corev1.Node{node("staging-1", corev1.ConditionTrue)}, "cluster node is"},
		{"more nodes than expected", []*corev1.Node{node(own, corev1.ConditionTrue), node("other", corev1.ConditionTrue)}, "2 nodes"},
		{"no nodes", nil, "0 nodes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			client := fake.NewClientset()
			for _, n := range tt.nodes {
				if err := client.Tracker().Add(n); err != nil {
					t.Fatal(err)
				}
			}
			err := verifyNodes(t.Context(), client, testCluster)
			if tt.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}
