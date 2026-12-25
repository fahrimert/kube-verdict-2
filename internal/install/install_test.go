package install

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"k8s.io/client-go/tools/clientcmd"

	"github.com/fahrimert/kube-verdict-2/internal/controller"
	"github.com/fahrimert/kube-verdict-2/internal/sandbox"
)

// fakeTools puts imitations of Kind and Docker in place. Kind creates clusters
// that cannot be reached. The returned function lists the clusters.
func fakeTools(t *testing.T, haveImage bool) (Config, func() []string) {
	t.Helper()
	dir := t.TempDir()
	imageExit := 0
	if !haveImage {
		imageExit = 1
	}
	files := map[string]string{
		"clusters": "someone-elses-cluster\n",
		"docker": fmt.Sprintf(`#!/bin/sh
case "$1" in
context) echo unix:///var/run/docker.sock ;;
info) echo / ;;
image) exit %d ;;
esac
`, imageExit),
		// Both clusters are handled at once, so the list needs a lock.
		"kind": fmt.Sprintf(`#!/bin/sh
cd %q
exec 9> lock
flock 9
case "$1" in
version) echo %s ;;
get) cat clusters ;;
create) echo "$4" >> clusters ;;
delete) grep -vx "$4" clusters > rest; mv rest clusters ;;
esac
`, dir, sandbox.KindVersion),
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	cfg := Config{
		Clusters: sandbox.Config{KindPath: filepath.Join(dir, "kind"), RunsDir: filepath.Join(dir, "runs"), Log: io.Discard},
		Name:     "test",
	}
	return cfg, func() []string {
		data, err := os.ReadFile(filepath.Join(dir, "clusters"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Fields(string(data))
	}
}

func wantClusters(t *testing.T, got []string, want ...string) {
	t.Helper()
	slices.Sort(got)
	if want = append(want, "someone-elses-cluster"); !slices.Equal(got, want) {
		t.Errorf("clusters = %v, want %v", got, want)
	}
}

func TestFailedInstallLeavesNothingBehind(t *testing.T) {
	cfg, clusters := fakeTools(t, true)
	for range 2 { // the second attempt shows that the names are free again
		_, err := Install(t.Context(), cfg)
		if err == nil || strings.Count(err.Error(), "verify cluster") != 2 {
			t.Fatalf("error = %v, want one about each cluster", err)
		}
		wantClusters(t, clusters())
	}
}

func TestInstallNeedsTheOperatorImage(t *testing.T) {
	cfg, clusters := fakeTools(t, false)
	if _, err := Install(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "make operator-image") {
		t.Errorf("error = %v, want advice on how to build the image", err)
	}
	wantClusters(t, clusters())
	if _, err := os.Stat(cfg.Clusters.RunsDir); !os.IsNotExist(err) {
		t.Errorf("something was created before the image was found: %v", err)
	}
}

// TestUninstallAfterKill covers an installation that died before it could
// clean up, with only one of its clusters.
func TestUninstallAfterKill(t *testing.T) {
	cfg, clusters := fakeTools(t, true)
	const cluster = "kube-verdict-2-test-control"
	directory := filepath.Join(cfg.Clusters.RunsDir, "test-control")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "owner.json"), []byte(`{"runID":"test-control","cluster":"`+cluster+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	list := filepath.Join(filepath.Dir(cfg.Clusters.KindPath), "clusters")
	if err := os.WriteFile(list, []byte(cluster+"\nsomeone-elses-cluster\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Install(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "uninstall it first") {
		t.Errorf("error = %v, want a second installation to be refused", err)
	}
	wantClusters(t, clusters(), cluster)

	for _, want := range []bool{true, false} {
		if found, err := Uninstall(t.Context(), cfg); err != nil || found != want {
			t.Errorf("uninstall = %t, %v; want %t", found, err, want)
		}
		wantClusters(t, clusters())
	}
}

// TestKubeconfig checks the file that the operator gets. The operator refuses
// files with several contexts.
func TestKubeconfig(t *testing.T) {
	data, err := kubeconfig("https://sandbox:6443", []byte("ca"), "token")
	if err != nil {
		t.Fatal(err)
	}
	file, err := clientcmd.Load(data)
	if err != nil {
		t.Fatal(err)
	}
	config, err := clientcmd.NewDefaultClientConfig(*file, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Contexts) != 1 || config.Host != "https://sandbox:6443" || config.BearerToken != "token" || string(config.CAData) != "ca" || config.Insecure {
		t.Errorf("contexts = %d, config = %+v", len(file.Contexts), config)
	}
}

func TestSandboxIsMarked(t *testing.T) {
	objects, err := sandboxObjects("some-id")
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range objects {
		if object.GetKind() == "Namespace" && object.GetName() == controller.SystemNamespace && object.GetLabels()[controller.SandboxLabel] == "some-id" {
			return
		}
	}
	t.Error("no namespace carries the ID of the test cluster")
}
