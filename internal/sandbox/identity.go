package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// loadKubeconfig reads the kubeconfig Kind wrote for this run. It never looks
// at the user's own kubeconfig, and it fails unless the file points at exactly
// the expected cluster on this machine.
func loadKubeconfig(path, cluster string) (*rest.Config, error) {
	config, err := clientcmd.LoadFromFile(path)
	if err != nil {
		return nil, fmt.Errorf("read kubeconfig: %w", err)
	}
	want := "kind-" + cluster
	if config.CurrentContext != want {
		return nil, fmt.Errorf("kubeconfig context is %q, want %q", config.CurrentContext, want)
	}
	if len(config.Contexts) != 1 || len(config.Clusters) != 1 {
		return nil, fmt.Errorf("kubeconfig has %d contexts and %d clusters, want one of each", len(config.Contexts), len(config.Clusters))
	}
	restConfig, err := clientcmd.NewDefaultClientConfig(*config, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("read kubeconfig: %w", err)
	}
	server, err := url.Parse(restConfig.Host)
	if err != nil {
		return nil, fmt.Errorf("parse API server address: %w", err)
	}
	if ip := net.ParseIP(server.Hostname()); server.Scheme != "https" || ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("API server %q is not a local HTTPS address", restConfig.Host)
	}
	return restConfig, nil
}

// verifyNodes asks the cluster itself who it is. A local address alone proves
// nothing: a tunnel to a remote cluster also listens on this machine.
func verifyNodes(ctx context.Context, client kubernetes.Interface, cluster string) error {
	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list nodes: %w", err)
	}
	if len(nodes.Items) != 1 {
		return fmt.Errorf("cluster has %d nodes, want 1", len(nodes.Items))
	}
	node := nodes.Items[0]
	if want := cluster + "-control-plane"; node.Name != want {
		return fmt.Errorf("cluster node is %q, want %q", node.Name, want)
	}
	for _, condition := range node.Status.Conditions {
		if condition.Type == corev1.NodeReady && condition.Status == corev1.ConditionTrue {
			return nil
		}
	}
	// Kind only warns when --wait runs out, so readiness is checked here.
	return errors.New("cluster node is not ready")
}
