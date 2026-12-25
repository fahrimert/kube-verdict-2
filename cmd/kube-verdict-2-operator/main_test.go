package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// writeKubeconfig creates a file with one cluster per name. The addresses lead
// nowhere.
func writeKubeconfig(t *testing.T, names ...string) string {
	t.Helper()
	config := clientcmdapi.NewConfig()
	for _, name := range names {
		config.Clusters[name] = &clientcmdapi.Cluster{Server: "https://127.0.0.1:1"}
		config.Contexts[name] = &clientcmdapi.Context{Cluster: name}
		config.CurrentContext = name
	}
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := clientcmd.WriteToFile(*config, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunRefusesUnclearClusters(t *testing.T) {
	one, two := writeKubeconfig(t, "a"), writeKubeconfig(t, "a", "b")
	// What kubectl would use must never be used silently.
	t.Setenv("KUBECONFIG", one)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, ".kube"), 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(one)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".kube", "config"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, want string
		args       []string
	}{
		{"no test cluster", "are required", []string{"--kubeconfig", one}},
		{"no ID", "are required", []string{"--kubeconfig", one, "--sandbox-kubeconfig", one}},
		{"no control cluster", "--kubeconfig is required", []string{"--sandbox-kubeconfig", one, "--sandbox-id", "x"}},
		{"several control clusters", "2 contexts", []string{"--kubeconfig", two, "--sandbox-kubeconfig", one, "--sandbox-id", "x"}},
		{"several test clusters", "2 contexts", []string{"--kubeconfig", one, "--sandbox-kubeconfig", two, "--sandbox-id", "x"}},
		{"missing file", "no such file", []string{"--kubeconfig", one, "--sandbox-kubeconfig", one + "-missing", "--sandbox-id", "x"}},
		{"no Kyverno", "check the Kyverno version", []string{"--kubeconfig", one, "--sandbox-kubeconfig", one, "--sandbox-id", "x", "--kyverno", one + "-missing"}},
		{"extra argument", "unexpected argument", []string{"extra"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := run(t.Context(), tt.args, io.Discard); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}
