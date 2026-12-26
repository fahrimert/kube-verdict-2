package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const maxErrorOutput = 2000

// run executes a command and returns its standard output. When ctx ends, the
// command and everything it started are stopped.
func run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = commandEnv(os.Environ())
	// Kind starts Docker commands of its own. A separate process group lets us
	// stop all of them together.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second

	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		output := strings.TrimSpace(stderr.String())
		if len(output) > maxErrorOutput {
			output = "..." + output[len(output)-maxErrorOutput:]
		}
		return "", fmt.Errorf("%s %s: %w\n%s", filepath.Base(name), args[0], err, output)
	}
	return stdout.String(), nil
}

// commandEnv drops settings that could point Kind at the user's own clusters
// or at another container runtime.
func commandEnv(environ []string) []string {
	var env []string
	for _, entry := range environ {
		if strings.HasPrefix(entry, "KUBECONFIG=") || strings.HasPrefix(entry, "KIND_") ||
			strings.HasPrefix(entry, "ANTHROPIC_") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "KIND_EXPERIMENTAL_PROVIDER=docker")
}
