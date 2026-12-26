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
	exitOK    = 0 // every candidate passed
	exitFail  = 1 // at least one candidate failed
	exitError = 2 // no conclusion, or the command itself failed
)

const usage = `Usage:
  kube-verdict-2 run --baseline FILE --service FILE --patch FILE [--patch FILE ...]
                       [--policy NAME]   verify patches in a throwaway test cluster
  kube-verdict-2 propose --baseline FILE --service FILE --policy NAME --answers FILE
                       [--max-attempts N]  search for a patch with a model's answers
  kube-verdict-2 cleanup                 list runs that left a test cluster behind
  kube-verdict-2 cleanup --run-id ID     delete the test cluster of one run

  kube-verdict-2 install                 run the operator in two local clusters that stay
  kube-verdict-2 load-image IMAGE        copy a local image into the operator's test cluster
  kube-verdict-2 uninstall               delete both clusters
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	command := ""
	if len(args) > 0 {
		command = args[0]
	}
	code, err := exitOK, error(nil)
	switch command {
	case "run":
		code, err = runExperiment(ctx, args[1:], stdout, stderr)
	case "propose":
		code, err = propose(ctx, args[1:], stdout, stderr)
	case "cleanup":
		err = cleanup(ctx, args[1:], stdout, stderr)
	case "install":
		err = installOperator(ctx, args[1:], stdout, stderr)
	case "load-image":
		err = loadImage(ctx, args[1:], stdout, stderr)
	case "uninstall":
		err = uninstallOperator(ctx, args[1:], stdout, stderr)
	default:
		_, _ = fmt.Fprint(stderr, usage)
		return exitError
	}
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return exitError
	}
	return code
}

// sandboxFlags adds the flags that all commands share. The result is filled
// in once the flags are parsed.
func sandboxFlags(flags *flag.FlagSet, log io.Writer) *sandbox.Config {
	cfg := &sandbox.Config{Log: log}
	flags.StringVar(&cfg.RunsDir, "runs-dir", "runs", "directory that holds run data")
	flags.StringVar(&cfg.KindPath, "kind", filepath.Join("bin", "kind"), "path to the Kind binary")
	return cfg
}

func cleanup(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("cleanup", flag.ContinueOnError)
	flags.SetOutput(stderr)
	runID := flags.String("run-id", "", "run whose test cluster to delete")
	cfg := sandboxFlags(flags, stdout)
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}

	if *runID != "" {
		return sandbox.Cleanup(ctx, *cfg, *runID)
	}
	runs, err := sandbox.Leftovers(*cfg)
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
