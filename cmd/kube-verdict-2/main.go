// Command kube-verdict-2 is the local KubeVerdict runner.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/fahrimert/kube-verdict-2/internal/sandbox"
)

const (
	exitOK    = 0
	exitError = 2
)

const usage = `Usage:
  kube-verdict-2 cleanup                 list runs that left a test cluster behind
  kube-verdict-2 cleanup --run-id ID     delete the test cluster of one run
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "cleanup" {
		_, _ = fmt.Fprint(stderr, usage)
		return exitError
	}
	err := cleanup(ctx, args[1:], stdout, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return exitError
	}
	return exitOK
}

func cleanup(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("cleanup", flag.ContinueOnError)
	flags.SetOutput(stderr)
	runID := flags.String("run-id", "", "run whose test cluster to delete")
	runsDir := flags.String("runs-dir", "runs", "directory that holds run data")
	kindPath := flags.String("kind", filepath.Join("bin", "kind"), "path to the Kind binary")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}

	cfg := sandbox.Config{KindPath: *kindPath, RunsDir: *runsDir, Log: stdout}
	if *runID != "" {
		return sandbox.Cleanup(ctx, cfg, *runID)
	}
	runs, err := sandbox.Leftovers(cfg)
	if err != nil {
		return err
	}
	if len(runs) == 0 {
		_, _ = fmt.Fprintln(stdout, "no test clusters left behind")
		return nil
	}
	_, _ = fmt.Fprintln(stdout, "test clusters left behind; delete one with: kube-verdict-2 cleanup --run-id ID")
	for _, run := range runs {
		_, _ = fmt.Fprintln(stdout, "  "+run)
	}
	return nil
}
