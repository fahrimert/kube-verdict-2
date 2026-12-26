package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/fahrimert/kube-verdict-2/internal/suggest"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

const (
	proposeTimeout = 20 * time.Minute
	patchFile      = "proposed-patch.yaml"
)

// propose implements the propose command and returns the exit code: 0 only if a
// proposal passed, 1 if none did.
func propose(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	flags := flag.NewFlagSet("propose", flag.ContinueOnError)
	flags.SetOutput(stderr)
	options := addRunFlags(flags, stdout)
	answers := flags.String("answers", "", "JSON list of recorded model answers to replay (required); no live model is supported yet")
	attempts := flags.Int("max-attempts", suggest.DefaultAttempts, fmt.Sprintf("how many proposals to try, at most %d", suggest.MaxAttempts))
	if err := flags.Parse(args); err != nil {
		return exitError, err
	}
	if flags.NArg() > 0 {
		return exitError, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if options.baseline == "" || options.service == "" || options.target == "" || *answers == "" {
		return exitError, errors.New("--baseline, --service, --policy and --answers are required")
	}
	if *attempts < 1 || *attempts > suggest.MaxAttempts {
		return exitError, fmt.Errorf("--max-attempts must be 1 to %d", suggest.MaxAttempts)
	}

	report := newReport()
	recorded, err := os.ReadFile(*answers)
	if err != nil {
		return exitError, fmt.Errorf("read answers: %w", err)
	}
	provider, err := suggest.NewRecorded(recorded)
	if err != nil {
		return exitError, err
	}
	in, done, err := prepare(ctx, options, report, nil)
	if err != nil {
		return exitError, err
	}
	defer done()
	report.AddInput("answers", *answers, recorded)

	ctx, cancel := context.WithTimeout(ctx, proposeTimeout)
	defer cancel()
	save := func(name string, data []byte) error {
		return os.WriteFile(filepath.Join(options.sandbox.RunsDir, report.RunID, name), data, 0o600)
	}
	err = inSandbox(ctx, options, in, report, stdout, func(experiment verify.Experiment, problem error) error {
		if problem != nil {
			report.Suggestion = &suggest.Outcome{Status: suggest.Stopped, Reason: "infrastructure error: " + problem.Error(), MaxAttempts: *attempts}
			return nil
		}
		baseline := experiment.RunBaseline(ctx, in.baseline)
		report.Baseline = &baseline
		report.Suggestion = suggest.Loop{
			Provider:    provider,
			Target:      options.target,
			MaxAttempts: *attempts,
			Try: func(ctx context.Context, number int, c verify.Candidate) verify.CandidateResult {
				result := experiment.RunCandidate(ctx, baseline, number, c)
				report.Candidates = append(report.Candidates, result)
				return result
			},
			Save: save,
			Log:  stdout,
		}.Run(ctx, in.baseline, baseline)
		if report.Suggestion.Status != suggest.PatchFound {
			return nil
		}
		if err := save(patchFile, []byte(report.Suggestion.Patch)); err != nil {
			return fmt.Errorf("store the patch: %w", err)
		}
		_, _ = fmt.Fprintf(stdout, "\npatch for review: %s\n", filepath.Join(options.sandbox.RunsDir, report.RunID, patchFile))
		return nil
	})
	if err != nil {
		return exitError, err
	}
	switch report.Suggestion.Status {
	case suggest.PatchFound:
		return exitOK, nil
	case suggest.NoPatch:
		return exitFail, nil
	}
	return exitError, nil
}
