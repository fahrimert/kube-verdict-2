// Package policy asks Kyverno which security policies a Pod violates.
package policy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	corev1 "k8s.io/api/core/v1"
)

const (
	// KyvernoVersion is the only version that the policies and the report
	// format were tested with.
	KyvernoVersion = "v1.20.0"

	// ReadOnlyRoot and NonRoot are the policies that can be a target.
	ReadOnlyRoot = "require-ro-rootfs"
	NonRoot      = "require-run-as-nonroot"

	callTimeout    = 30 * time.Second
	maxReportBytes = 4 << 20
	maxErrorBytes  = 500
)

//go:embed policies/*.yaml
var policyFiles embed.FS

// targets are the policies that an allowed patch can satisfy.
var targets = []string{ReadOnlyRoot, NonRoot}

// CheckTarget refuses a policy that no patch could be verified against.
func CheckTarget(name string) error {
	if !slices.Contains(targets, name) {
		return fmt.Errorf("policy %q cannot be a target; choose one of: %s", name, strings.Join(targets, ", "))
	}
	return nil
}

// Finding is the answer of one policy for one Pod.
type Finding struct {
	Policy   string `json:"policy"`
	Violated bool   `json:"violated"`
	Message  string `json:"message,omitempty"`
}

// Kyverno runs the Kyverno CLI with the built-in policies. It needs no cluster
// and is not told about any.
type Kyverno struct {
	binary   string
	dir      string
	policies []string
	set      string
	timeout  time.Duration
	// turn lets one evaluation run at a time, because each needs far more memory
	// than the rest of the program.
	turn chan struct{}
}

// NewKyverno checks the CLI's version and writes the policies to a temporary
// directory. Close deletes it.
func NewKyverno(ctx context.Context, binary string) (*Kyverno, error) {
	k := &Kyverno{binary: binary, timeout: callTimeout, turn: make(chan struct{}, 1)}
	output, _, err := k.call(ctx, nil, "version")
	if err != nil {
		return nil, fmt.Errorf("check the Kyverno version: %w", err)
	}
	first, _, _ := strings.Cut(string(output), "\n")
	if version := strings.TrimSpace(strings.TrimPrefix(first, "Version:")); version != KyvernoVersion {
		return nil, fmt.Errorf("Kyverno %s is required, found %q", KyvernoVersion, version)
	}

	if k.dir, err = os.MkdirTemp("", "kube-verdict-2-policies-"); err != nil {
		return nil, fmt.Errorf("create the policy directory: %w", err)
	}
	if err := k.writePolicies(); err != nil {
		return nil, errors.Join(err, k.Close())
	}
	return k, nil
}

func (k *Kyverno) writePolicies() error {
	files, err := fs.Glob(policyFiles, "policies/*.yaml")
	if err != nil {
		return fmt.Errorf("list the policies: %w", err)
	}
	// The same as "sha256sum *.yaml | sha256sum" in a shell with LC_ALL=C.
	digest := sha256.New()
	for _, file := range files {
		data, err := policyFiles.ReadFile(file)
		if err != nil {
			return fmt.Errorf("read a policy: %w", err)
		}
		name := filepath.Base(file)
		if err := os.WriteFile(filepath.Join(k.dir, name), data, 0o600); err != nil {
			return fmt.Errorf("write a policy: %w", err)
		}
		_, _ = fmt.Fprintf(digest, "%x  %s\n", sha256.Sum256(data), name)
		k.policies = append(k.policies, strings.TrimSuffix(name, ".yaml"))
	}
	slices.Sort(k.policies)
	k.set = fmt.Sprintf("Kyverno %s with %d policies, SHA-256 %x", KyvernoVersion, len(files), digest.Sum(nil))
	return nil
}

// Close deletes the temporary directory.
func (k *Kyverno) Close() error {
	return os.RemoveAll(k.dir)
}

// Set names the tool and the policies behind the findings. Findings can only be
// compared if their sets are equal.
func (k *Kyverno) Set() string { return k.set }

// Evaluate returns one finding for every policy, sorted by name. If the
// answer of a single policy is missing or unclear, it returns an error and no
// findings, so that a gap cannot look like a Pod without problems.
func (k *Kyverno) Evaluate(ctx context.Context, pod *corev1.Pod) ([]Finding, error) {
	// Objects read through client-go do not say what they are.
	pod = pod.DeepCopy()
	pod.APIVersion, pod.Kind = "v1", "Pod"
	// Kyverno silently drops a line of more than 64 KiB, so a large Pod must not
	// be written as a single one.
	input, err := json.MarshalIndent(pod, "", " ")
	if err != nil {
		return nil, fmt.Errorf("encode the Pod: %w", err)
	}
	select {
	case k.turn <- struct{}{}:
		defer func() { <-k.turn }()
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for another evaluation: %w", ctx.Err())
	}
	output, code, err := k.call(ctx, input, "apply", k.dir, "--resource", "-", "--policy-report", "--output-format", "json")
	if err != nil {
		return nil, err
	}
	findings, err := parseReport(output, k.policies, pod)
	if err != nil {
		return nil, fmt.Errorf("unusable Kyverno report: %w", err)
	}
	if code != 0 && !anyViolated(findings) {
		return nil, fmt.Errorf("kyverno ended with code %d but reported no violation", code)
	}
	return findings, nil
}

// call runs the CLI and returns its output. Kyverno ends with code 1 for a
// violation as well as for many errors, so code 1 is left to the caller.
func (k *Kyverno) call(ctx context.Context, input []byte, args ...string) (output []byte, code int, err error) {
	ctx, cancel := context.WithTimeout(ctx, k.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, k.binary, args...)
	// Nothing of our environment is passed on. It could name a kubeconfig, or
	// the API server when running inside a cluster.
	cmd.Env = []string{"HOME=/nonexistent"}
	// In a group of its own the process does not receive the user's Ctrl-C
	// before we do, and everything it started can be stopped with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(input)
	stdout, stderr := capped{max: maxReportBytes}, capped{max: maxErrorBytes}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return nil, 0, fmt.Errorf("kyverno %s did not finish: %w", args[0], ctx.Err())
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		code = 1
	case err != nil:
		return nil, 0, fmt.Errorf("kyverno %s: %w%s", args[0], err, stderr.detail())
	}
	if stdout.overflow {
		return nil, 0, fmt.Errorf("kyverno %s wrote more than %d bytes", args[0], stdout.max)
	}
	if len(bytes.TrimSpace(stdout.data)) == 0 {
		return nil, 0, fmt.Errorf("kyverno %s wrote no output (exit code %d)%s", args[0], code, stderr.detail())
	}
	return stdout.data, code, nil
}

// capped keeps the first max bytes and drops the rest.
type capped struct {
	data     []byte
	max      int
	overflow bool
}

func (c *capped) Write(p []byte) (int, error) {
	kept := p[:min(len(p), c.max-len(c.data))]
	c.data = append(c.data, kept...)
	c.overflow = c.overflow || len(kept) < len(p)
	return len(p), nil
}

// detail returns the text as an addition to an error message.
func (c *capped) detail() string {
	text := strings.TrimSpace(string(c.data))
	if text == "" {
		return ""
	}
	return ": " + strings.ToValidUTF8(text, "?")
}
