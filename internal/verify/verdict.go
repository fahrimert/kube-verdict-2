// Package verify decides what an experiment's observations prove.
package verify

import (
	"fmt"
	"slices"
	"strings"
)

// Verdict is the outcome for one candidate. It only covers the checks that ran
// under the recorded test conditions.
type Verdict string

const (
	Pass         Verdict = "PASS"
	Fail         Verdict = "FAIL"
	Inconclusive Verdict = "INCONCLUSIVE"
)

// Result is the outcome of one check. The zero value is Unknown, so a check
// that never ran cannot count as passed.
type Result string

const (
	Unknown Result = ""
	Passed  Result = "passed"
	Failed  Result = "failed"
)

// MarshalText spells out Unknown in evidence files.
func (r Result) MarshalText() ([]byte, error) {
	if r == Unknown {
		return []byte("unknown"), nil
	}
	return []byte(r), nil
}

// UnmarshalText reverses MarshalText. An unexpected value is an error, so that
// damaged state cannot turn into a verdict.
func (r *Result) UnmarshalText(text []byte) error {
	switch value := Result(text); value {
	case "unknown":
		*r = Unknown
	case Unknown, Passed, Failed:
		*r = value
	default:
		return fmt.Errorf("invalid check result %q", text)
	}
	return nil
}

// Observation is what was measured for one case, baseline or candidate.
type Observation struct {
	// InfraError describes a problem outside the application, such as an image,
	// scheduling or API error. Empty means none was seen.
	InfraError string `json:"infraError,omitempty"`
	// Applied tells whether the live Pod carries the intended configuration.
	Applied Result `json:"applied"`
	// Security tells whether the live Pod passes the target security check.
	Security Result `json:"security"`
	// Violations names every policy that the live Pod violates. It is only
	// complete if Security has a result, and always empty without a target
	// policy.
	Violations []string `json:"violations,omitempty"`
	// Refused is why the kubelet does not start a container that must not run as
	// root. Empty means that it did not refuse any.
	Refused string `json:"refused,omitempty"`
	// Ready tells whether the Pod became ready in time.
	Ready Result `json:"ready"`
	// ExitCode is the last non-zero container exit code, or 0 if none was seen.
	ExitCode int32 `json:"exitCode"`
	// Smoke tells whether the application answered the smoke test correctly.
	// Failed means it answered wrongly; no answer at all is Unknown.
	Smoke Result `json:"smoke"`
}

// Decision is a verdict with the reason for it.
type Decision struct {
	Verdict Verdict `json:"verdict"`
	Reason  string  `json:"reason"`
}

// BaselineProblem explains why a baseline cannot be used for a comparison. It
// returns "" for a usable one: healthy, and showing the finding to fix.
func BaselineProblem(o Observation) string {
	switch {
	case o.InfraError != "":
		return "infrastructure error: " + o.InfraError
	case o.Applied != Passed:
		return "the live configuration was not confirmed"
	case o.Refused != "":
		return "a container was not allowed to start: " + o.Refused
	case o.ExitCode != 0:
		return fmt.Sprintf("a container exited with code %d", o.ExitCode)
	case o.Ready != Passed:
		return "the application did not become ready"
	case o.Smoke != Passed:
		return "the smoke test did not pass"
	case o.Security == Passed:
		return "the security finding is not present, so there is nothing to fix"
	case o.Security != Failed:
		return "the security check has no result"
	}
	return ""
}

// Decide compares a candidate with its baseline. FAIL needs evidence against
// the candidate and PASS needs every check to pass. Everything else, such as a
// timeout without a known cause, is INCONCLUSIVE.
func Decide(baseline, candidate Observation) Decision {
	if problem := BaselineProblem(baseline); problem != "" {
		return Decision{Inconclusive, "baseline is not usable: " + problem}
	}
	switch {
	case candidate.InfraError != "":
		return Decision{Inconclusive, "infrastructure error: " + candidate.InfraError}
	case candidate.Applied != Passed:
		return Decision{Inconclusive, "the patch was not confirmed on the live Pod"}
	case candidate.Security == Failed:
		return Decision{Fail, "the security finding is still present"}
	case candidate.Security != Passed:
		return Decision{Inconclusive, "the security check has no result"}
	case len(newViolations(baseline, candidate)) > 0:
		return Decision{Fail, "the patch causes a new finding: " + strings.Join(newViolations(baseline, candidate), ", ")}
	case candidate.Refused != "":
		// The same container started without the patch, and nothing but the
		// settings behind this refusal could have changed.
		return Decision{Fail, "the patched container is not allowed to start: " + candidate.Refused + "; the baseline did start"}
	case stoppedFromOutside(candidate.ExitCode):
		return Decision{Inconclusive, fmt.Sprintf("a container ended with code %d, which does not show who caused it", candidate.ExitCode)}
	case candidate.ExitCode != 0:
		return Decision{Fail, fmt.Sprintf("the application exited with code %d; the baseline did not", candidate.ExitCode)}
	case candidate.Smoke == Failed:
		return Decision{Fail, "the application gave a wrong answer to the smoke test; the baseline did not"}
	case candidate.Ready != Passed:
		return Decision{Inconclusive, "the application did not become ready and the cause is unknown"}
	case candidate.Smoke != Passed:
		return Decision{Inconclusive, "the smoke test has no result"}
	}
	return Decision{Pass, "the finding is fixed and the application passed every check that ran"}
}

// newViolations returns the policies that only the candidate violates. The ones
// that the baseline violates too are not the patch's fault.
func newViolations(baseline, candidate Observation) []string {
	var added []string
	for _, policy := range candidate.Violations {
		if !slices.Contains(baseline.Violations, policy) {
			added = append(added, policy)
		}
	}
	return added
}

// stoppedFromOutside reports exit codes that do not point at the application:
// 128 is a container the runtime could not start, 137 is SIGKILL (for example
// out of memory or eviction) and 143 is SIGTERM.
func stoppedFromOutside(code int32) bool {
	return code == 128 || code == 137 || code == 143
}
