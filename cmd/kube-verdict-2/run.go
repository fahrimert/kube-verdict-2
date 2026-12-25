package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/fahrimert/kube-verdict-2/internal/candidate"
	"github.com/fahrimert/kube-verdict-2/internal/evidence"
	"github.com/fahrimert/kube-verdict-2/internal/policy"
	"github.com/fahrimert/kube-verdict-2/internal/sandbox"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

const (
	runTimeout   = 10 * time.Minute
	caseTimeout  = 90 * time.Second
	pollInterval = 500 * time.Millisecond
)

// inputs are the parsed files of one run.
type inputs struct {
	baseline   *appsv1.Deployment
	service    *corev1.Service
	candidates []verify.Candidate
	policies   verify.Policies
}

// runExperiment implements the run command and returns the exit code.
func runExperiment(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.SetOutput(stderr)
	baselinePath := flags.String("baseline", "", "Deployment to use as the healthy starting point (required)")
	servicePath := flags.String("service", "", "Service that exposes the Deployment (required)")
	var patchPaths []string
	flags.Func("patch", "strategic merge patch to verify; repeat for more candidates (required)", func(path string) error {
		patchPaths = append(patchPaths, path)
		return nil
	})
	target := flags.String("policy", "", "Kyverno policy that the patches are meant to satisfy: require-ro-rootfs or require-run-as-nonroot; without it only readOnlyRootFilesystem is checked")
	kyvernoPath := flags.String("kyverno", filepath.Join("bin", "kyverno"), "path to the Kyverno CLI; only needed with --policy")
	keep := flags.Bool("keep", false, "keep the test cluster for inspection")
	cfg := sandboxFlags(flags, stdout)
	if err := flags.Parse(args); err != nil {
		return exitError, err
	}
	if flags.NArg() > 0 {
		return exitError, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if *baselinePath == "" || *servicePath == "" || len(patchPaths) == 0 {
		return exitError, errors.New("--baseline, --service and --patch are required")
	}

	runID := sandbox.NewRunID(time.Now())
	report := evidence.New(runID, evidence.Environment{
		Cluster:     sandbox.ClusterName(runID),
		KindVersion: sandbox.KindVersion,
		NodeImage:   sandbox.NodeImage,
	})
	// Every file is checked before a cluster exists, so a patch that is not
	// allowed never runs.
	if *target != "" {
		if err := policy.CheckTarget(*target); err != nil {
			return exitError, err
		}
		report.TargetPolicy = *target
	}
	in, err := readInputs(report, *baselinePath, *servicePath, patchPaths)
	if err != nil {
		return exitError, err
	}
	if *target != "" {
		kyverno, err := policy.NewKyverno(ctx, *kyvernoPath)
		if err != nil {
			return exitError, err
		}
		defer func() { _ = kyverno.Close() }()
		in.policies = verify.Policies{Set: kyverno.Set(), Evaluate: kyverno.Evaluate}
	}

	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	box, err := sandbox.Create(ctx, *cfg, runID)
	if err != nil {
		return exitError, err
	}
	experimentErr := experiment(ctx, box, in, report, stdout)
	if experimentErr != nil {
		report.Error = experimentErr.Error()
		report.Candidates = inconclusive(in.candidates, experimentErr)
	}

	var cleanupErr error
	if *keep {
		report.Cleanup = "the test cluster was kept on request"
	} else if cleanupErr = box.Delete(ctx); cleanupErr != nil {
		report.Cleanup = "failed: " + cleanupErr.Error()
	} else {
		report.Cleanup = "the test cluster was deleted"
	}
	report.FinishedAt = time.Now().UTC()
	reportPath, writeErr := report.Write(filepath.Join(cfg.RunsDir, runID))

	printSummary(stdout, report, reportPath)
	if *keep {
		_, _ = fmt.Fprintf(stdout, "\ninspect: kubectl --kubeconfig %q get pods -A\ndelete:  kube-verdict-2 cleanup --run-id %s\n", box.Kubeconfig(), runID)
	}
	if err := errors.Join(experimentErr, cleanupErr, writeErr); err != nil {
		return exitError, err
	}
	return exitCode(report.Candidates), nil
}

func readInputs(report *evidence.Report, baselinePath, servicePath string, patchPaths []string) (*inputs, error) {
	read := func(role, path string) ([]byte, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", role, err)
		}
		report.AddInput(role, path, data)
		return data, nil
	}

	var in inputs
	data, err := read("baseline", baselinePath)
	if err != nil {
		return nil, err
	}
	if in.baseline, err = candidate.ParseBaseline(data); err != nil {
		return nil, err
	}
	if data, err = read("service", servicePath); err != nil {
		return nil, err
	}
	if in.service, err = candidate.ParseService(data); err != nil {
		return nil, err
	}
	for _, path := range patchPaths {
		if data, err = read("patch", path); err != nil {
			return nil, err
		}
		built, err := candidate.Build(in.baseline, data, report.TargetPolicy)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		if slices.ContainsFunc(in.candidates, func(c verify.Candidate) bool { return c.Name == name }) {
			return nil, fmt.Errorf("two patches are named %q", name)
		}
		in.candidates = append(in.candidates, verify.Candidate{Name: name, Deployment: built.Deployment})
	}
	return &in, nil
}

// experiment runs all cases in the test cluster and stores the results.
func experiment(ctx context.Context, box *sandbox.Sandbox, in *inputs, report *evidence.Report, stdout io.Writer) error {
	client, err := kubernetes.NewForConfig(box.REST)
	if err != nil {
		return fmt.Errorf("connect to the test cluster: %w", err)
	}
	version, err := client.Discovery().ServerVersion()
	if err != nil {
		return fmt.Errorf("read the Kubernetes version: %w", err)
	}
	report.Environment.KubernetesVersion = version.GitVersion
	for _, image := range images(in.baseline.Spec.Template.Spec) {
		if err := box.LoadImage(ctx, image); err != nil {
			return err
		}
	}

	baseline, candidates := verify.Experiment{
		Client:       client,
		Owner:        box.RunID,
		Service:      in.service,
		Smoke:        verify.HTTPSmoke(client, in.service),
		Target:       report.TargetPolicy,
		Policies:     in.policies,
		CaseTimeout:  caseTimeout,
		PollInterval: pollInterval,
		Log:          stdout,
	}.Run(ctx, in.baseline, in.candidates)
	report.Baseline, report.Candidates = &baseline, candidates
	return nil
}

// images returns each image once. Patches cannot change images, so those of
// the baseline are enough.
func images(spec corev1.PodSpec) []string {
	var names []string
	for _, container := range slices.Concat(spec.InitContainers, spec.Containers) {
		if !slices.Contains(names, container.Image) {
			names = append(names, container.Image)
		}
	}
	return names
}

func inconclusive(candidates []verify.Candidate, cause error) []verify.CandidateResult {
	var results []verify.CandidateResult
	for _, c := range candidates {
		results = append(results, verify.CandidateResult{
			Name:     c.Name,
			Decision: verify.Decision{Verdict: verify.Inconclusive, Reason: "infrastructure error: " + cause.Error()},
		})
	}
	return results
}

func exitCode(candidates []verify.CandidateResult) int {
	code := exitOK
	for _, c := range candidates {
		switch c.Verdict {
		case verify.Fail:
			return exitFail
		case verify.Pass:
		default:
			code = exitError
		}
	}
	return code
}

func printSummary(stdout io.Writer, report *evidence.Report, reportPath string) {
	_, _ = fmt.Fprintln(stdout)
	for _, c := range report.Candidates {
		_, _ = fmt.Fprintf(stdout, "%-12s  %s: %s\n", c.Verdict, c.Name, c.Reason)
		if c.Verdict != verify.Fail || c.Case == nil {
			continue
		}
		for _, log := range c.Case.Details.Logs {
			lines := strings.Split(log.Text, "\n")
			_, _ = fmt.Fprintf(stdout, "%-12s  last log line of %s: %s\n", "", log.Container, lines[len(lines)-1])
		}
	}
	if report.TargetPolicy != "" && report.Baseline != nil {
		_, _ = fmt.Fprintf(stdout, "\npolicy %s:\n", report.TargetPolicy)
		for _, c := range report.Cases() {
			_, _ = fmt.Fprintf(stdout, "  %-11s %s\n", c.PolicyResult(report.TargetPolicy), c.Name)
		}
	}
	if reportPath != "" {
		_, _ = fmt.Fprintf(stdout, "\nreport: %s\n", reportPath)
	}
}
