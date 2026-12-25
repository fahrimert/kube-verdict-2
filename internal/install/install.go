// Package install runs the operator in a pair of local Kind clusters: one for
// the operator and the ValidationRuns, one for the workloads under test.
package install

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fahrimert/kube-verdict-2/internal/controller"
	"github.com/fahrimert/kube-verdict-2/internal/sandbox"
)

const (
	// OperatorImage has to exist in the local Docker.
	OperatorImage = "kube-verdict-2/operator:dev"

	setUpTimeout = 2 * time.Minute
	pollInterval = 500 * time.Millisecond
	logLines     = 10
)

// Config describes one installation.
type Config struct {
	Clusters sandbox.Config
	// Name tells installations on the same machine apart.
	Name string
}

func (c Config) controlID() string { return c.Name + "-control" }
func (c Config) sandboxID() string { return c.Name + "-sandbox" }
func (c Config) ids() []string     { return []string{c.controlID(), c.sandboxID()} }

func (c Config) logf(format string, args ...any) {
	_, _ = fmt.Fprintf(c.Clusters.Log, format+"\n", args...)
}

// quiet is for work on both clusters at once. Its messages would be mixed up.
func (c Config) quiet() sandbox.Config {
	clusters := c.Clusters
	clusters.Log = io.Discard
	return clusters
}

// both does the same for the operator's cluster and the test cluster at once.
func both(do func(i int) error) error {
	second := make(chan error, 1)
	go func() { second <- do(1) }()
	return errors.Join(do(0), <-second)
}

// Install creates both clusters and starts the operator. It returns the
// kubeconfig of the cluster that takes ValidationRuns. If anything fails,
// including a cancelled ctx, it deletes the clusters it created.
func Install(ctx context.Context, cfg Config) (string, error) {
	for _, id := range cfg.ids() {
		exists, err := sandbox.Recorded(cfg.Clusters, id)
		if err != nil {
			return "", err
		}
		if exists {
			return "", fmt.Errorf("cluster %s was already installed; uninstall it first", sandbox.ClusterName(id))
		}
	}
	if err := sandbox.RequireImage(ctx, OperatorImage); err != nil {
		return "", fmt.Errorf("%w\nbuild it with 'make operator-image'", err)
	}

	cfg.logf("creating the clusters %s and %s", sandbox.ClusterName(cfg.controlID()), sandbox.ClusterName(cfg.sandboxID()))
	boxes := make([]*sandbox.Sandbox, 2)
	err := both(func(i int) (err error) {
		boxes[i], err = sandbox.Create(ctx, cfg.quiet(), cfg.ids()[i])
		return err
	})
	if err == nil {
		err = setUp(ctx, cfg, boxes[0], boxes[1])
	}
	if err != nil {
		cfg.logf("the installation failed, deleting its clusters")
		return "", errors.Join(err, both(func(i int) error {
			if boxes[i] == nil {
				return nil
			}
			return boxes[i].Delete(ctx)
		}))
	}
	return boxes[0].Kubeconfig(), nil
}

// Uninstall deletes both clusters. It also works for an installation that was
// killed halfway, and reports whether there was anything to delete.
func Uninstall(ctx context.Context, cfg Config) (bool, error) {
	var ids []string
	for _, id := range cfg.ids() {
		exists, err := sandbox.Recorded(cfg.Clusters, id)
		if err != nil {
			return false, err
		}
		if exists {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		if err := sandbox.Cleanup(ctx, cfg.Clusters, id); err != nil {
			return true, err
		}
	}
	return len(ids) > 0, nil
}

// LoadImage copies a local Docker image into the test cluster.
func LoadImage(ctx context.Context, cfg Config, image string) error {
	box, err := sandbox.Open(ctx, cfg.Clusters, cfg.sandboxID())
	if err != nil {
		return err
	}
	return box.LoadImage(ctx, image)
}

func setUp(ctx context.Context, cfg Config, control, test *sandbox.Sandbox) error {
	ctx, cancel := context.WithTimeout(ctx, setUpTimeout)
	defer cancel()
	sandboxID := rand.Text()
	cfg.logf("preparing the test cluster")
	token, err := prepareSandbox(ctx, test, sandboxID)
	if err != nil {
		return fmt.Errorf("prepare the test cluster: %w", err)
	}
	access, err := kubeconfig(test.InternalServer(), test.REST.CAData, token)
	if err != nil {
		return err
	}
	if err := control.LoadImage(ctx, OperatorImage); err != nil {
		return err
	}
	cfg.logf("starting the operator")
	if err := startOperator(ctx, control, access, sandboxID); err != nil {
		return fmt.Errorf("start the operator: %w", err)
	}
	return nil
}

// prepareSandbox marks the test cluster and returns a token with the limited
// rights that the operator gets there.
func prepareSandbox(ctx context.Context, test *sandbox.Sandbox, id string) (string, error) {
	c, err := client.New(test.REST, client.Options{})
	if err != nil {
		return "", err
	}
	objects, err := sandboxObjects(id)
	if err != nil {
		return "", err
	}
	if err := apply(ctx, c, objects); err != nil {
		return "", err
	}
	secret := &corev1.Secret{}
	err = poll(ctx, func() (bool, error) {
		key := client.ObjectKey{Namespace: controller.SystemNamespace, Name: "operator-token"}
		if err := c.Get(ctx, key, secret); err != nil {
			return false, err
		}
		return len(secret.Data[corev1.ServiceAccountTokenKey]) > 0, nil
	})
	if err != nil {
		return "", fmt.Errorf("wait for the operator's token: %w", err)
	}
	return string(secret.Data[corev1.ServiceAccountTokenKey]), nil
}

func sandboxObjects(id string) ([]*unstructured.Unstructured, error) {
	objects, err := manifests("sandbox")
	if err != nil {
		return nil, err
	}
	for _, object := range objects {
		if object.GetKind() == "Namespace" {
			labels := object.GetLabels()
			labels[controller.SandboxLabel] = id
			object.SetLabels(labels)
		}
	}
	return objects, nil
}

// kubeconfig describes the test cluster for the operator.
func kubeconfig(server string, ca []byte, token string) ([]byte, error) {
	const name = "sandbox"
	config := clientcmdapi.NewConfig()
	config.Clusters[name] = &clientcmdapi.Cluster{Server: server, CertificateAuthorityData: ca}
	config.AuthInfos[name] = &clientcmdapi.AuthInfo{Token: token}
	config.Contexts[name] = &clientcmdapi.Context{Cluster: name, AuthInfo: name}
	config.CurrentContext = name
	data, err := clientcmd.Write(*config)
	if err != nil {
		return nil, fmt.Errorf("encode kubeconfig: %w", err)
	}
	return data, nil
}

func startOperator(ctx context.Context, control *sandbox.Sandbox, access []byte, sandboxID string) error {
	c, err := client.New(control.REST, client.Options{})
	if err != nil {
		return err
	}
	for _, directory := range []string{"crd", "operator"} {
		objects, err := manifests(directory)
		if err != nil {
			return err
		}
		if err := apply(ctx, c, objects); err != nil {
			return err
		}
	}
	// The Pod waits for this Secret.
	err = c.Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: controller.SystemNamespace, Name: "sandbox"},
		Data:       map[string][]byte{"kubeconfig": access, "id": []byte(sandboxID)},
	})
	if err != nil {
		return fmt.Errorf("store the access to the test cluster: %w", err)
	}
	err = poll(ctx, func() (bool, error) {
		deployment := &appsv1.Deployment{}
		if err := c.Get(ctx, client.ObjectKey{Namespace: controller.SystemNamespace, Name: "operator"}, deployment); err != nil {
			return false, err
		}
		return deployment.Status.AvailableReplicas > 0, nil
	})
	if err != nil {
		return fmt.Errorf("wait until it is available: %w%s", err, diagnose(ctx, control))
	}
	return nil
}

// poll repeats a check until it succeeds. The last error explains a timeout.
func poll(ctx context.Context, done func() (bool, error)) error {
	for {
		ok, err := done()
		if ok && err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), err)
		case <-time.After(pollInterval):
		}
	}
}

// diagnose explains why the operator does not run. The cluster is about to be
// deleted, so this is the last chance to look.
func diagnose(ctx context.Context, control *sandbox.Sandbox) string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	c, err := kubernetes.NewForConfig(control.REST)
	if err != nil {
		return ""
	}
	pods, err := c.CoreV1().Pods(controller.SystemNamespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return ""
	}
	var text strings.Builder
	for _, pod := range pods.Items {
		_, _ = fmt.Fprintf(&text, "\nPod %s: %s", pod.Name, pod.Status.Phase)
		for _, status := range pod.Status.ContainerStatuses {
			if waiting := status.State.Waiting; waiting != nil {
				_, _ = fmt.Fprintf(&text, ", %s %s", waiting.Reason, waiting.Message)
			}
		}
		lines := int64(logLines)
		logs, err := c.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{TailLines: &lines}).DoRaw(ctx)
		if err == nil && len(logs) > 0 {
			_, _ = fmt.Fprintf(&text, "\n%s", logs)
		}
	}
	return text.String()
}
