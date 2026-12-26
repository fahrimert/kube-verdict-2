// Package evidence writes down what a run did, saw and concluded.
package evidence

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fahrimert/kube-verdict-2/internal/suggest"
	"github.com/fahrimert/kube-verdict-2/internal/verify"
)

const (
	schemaVersion = "kube-verdict-2/v1alpha1"

	// JSONFile and MarkdownFile are the names under which a report is stored.
	JSONFile     = "evidence.json"
	MarkdownFile = "report.md"

	scope = "PASS means that the checks in this report passed under the recorded test conditions. " +
		"It does not prove that a patch is safe in another environment."
)

// Report is the full record of one run.
type Report struct {
	SchemaVersion string      `json:"schemaVersion"`
	Scope         string      `json:"scope"`
	RunID         string      `json:"runID"`
	StartedAt     time.Time   `json:"startedAt"`
	FinishedAt    time.Time   `json:"finishedAt"`
	Environment   Environment `json:"environment"`
	Inputs        []Input     `json:"inputs"`
	// TargetPolicy is the Kyverno policy that the candidates are meant to
	// satisfy. It is empty if the built-in check was used.
	TargetPolicy string `json:"targetPolicy,omitempty"`
	// Error is a problem that kept the experiment from running.
	Error      string                   `json:"error,omitempty"`
	Baseline   *verify.CaseResult       `json:"baseline,omitempty"`
	Candidates []verify.CandidateResult `json:"candidates"`
	// Suggestion describes how a model came up with the candidates. It is nil
	// if they were written by hand.
	Suggestion *suggest.Outcome `json:"suggestion,omitempty"`
	// NotRun lists checks that KubeVerdict plans but did not perform.
	NotRun  []string `json:"notRun"`
	Cleanup string   `json:"cleanup"`
}

// Environment identifies the test conditions.
type Environment struct {
	Cluster           string `json:"cluster"`
	KindVersion       string `json:"kindVersion,omitempty"`
	NodeImage         string `json:"nodeImage,omitempty"`
	KubernetesVersion string `json:"kubernetesVersion,omitempty"`
}

// Input is a file that went into the run.
type Input struct {
	Role   string `json:"role"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// New starts a report.
func New(runID string, environment Environment) *Report {
	return &Report{
		SchemaVersion: schemaVersion,
		Scope:         scope,
		RunID:         runID,
		StartedAt:     time.Now().UTC(),
		Environment:   environment,
		NotRun:        []string{"resilience", "resource cost"},
	}
}

// AddInput records a file by its content.
func (r *Report) AddInput(role, path string, data []byte) {
	r.Inputs = append(r.Inputs, Input{role, path, fmt.Sprintf("%x", sha256.Sum256(data))})
}

// Write stores the report as JSON and Markdown and returns the Markdown path.
func (r *Report) Write(dir string) (string, error) {
	data, err := r.JSON()
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, JSONFile), data, 0o600); err != nil {
		return "", fmt.Errorf("write evidence: %w", err)
	}
	path := filepath.Join(dir, MarkdownFile)
	if err := os.WriteFile(path, []byte(r.Markdown()), 0o600); err != nil {
		return "", fmt.Errorf("write report: %w", err)
	}
	return path, nil
}

// JSON returns the report for tools.
func (r *Report) JSON() ([]byte, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode evidence: %w", err)
	}
	return append(data, '\n'), nil
}

// Markdown returns the report for people.
func (r *Report) Markdown() string {
	var b strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&b, format+"\n", args...) }

	line("# KubeVerdict report %s\n", r.RunID)
	line("| Candidate | Verdict | Reason |\n|---|---|---|")
	for _, candidate := range r.Candidates {
		line("| %s | **%s** | %s |", cell(candidate.Name), candidate.Verdict, cell(candidate.Reason))
	}
	line("\n%s\n", r.Scope)
	if r.Error != "" {
		line("The experiment did not run to the end:\n\n%s\n", indent(r.Error))
	}

	if r.Suggestion != nil {
		r.suggestion(line)
	}

	line("## Checks\n")
	security := "Security setting"
	if r.TargetPolicy != "" {
		security = "Target policy"
	}
	line("| Case | Patch applied | %s | Ready | Exit code | Smoke test |\n|---|---|---|---|---|---|", security)
	cases := r.Cases()
	for _, c := range cases {
		o := c.Observation
		line("| %s | %s | %s | %s | %d | %s |", cell(c.Name), text(o.Applied), text(o.Security), text(o.Ready), o.ExitCode, text(o.Smoke))
	}
	line("\nThe baseline is expected to fail the security check: that is the finding to fix.")
	if r.TargetPolicy != "" {
		r.policies(line)
	}

	for _, c := range cases {
		line("\n## Case: %s\n", c.Name)
		line("- Namespace: `%s`", c.Namespace)
		line("- Duration: %s", c.FinishedAt.Sub(c.StartedAt).Round(100*time.Millisecond))
		if c.Observation.InfraError != "" {
			line("- Infrastructure error: %s", cell(c.Observation.InfraError))
		}
		if pod := c.Details.Pod; pod != nil {
			line("- Pod: `%s`, phase %s, %d restarts", pod.Name, pod.Phase, pod.Restarts)
			for _, name := range slices.Sorted(maps.Keys(pod.UserIDs)) {
				line("- `%s` ran as %s", name, user(pod.UserIDs[name]))
			}
			for _, name := range slices.Sorted(maps.Keys(pod.ImageIDs)) {
				// A container that never started has none.
				if id := pod.ImageIDs[name]; id != "" {
					line("- Image of `%s`: `%s`", name, id)
				}
			}
		}
		if c.Observation.Refused != "" {
			line("- Not started by Kubernetes: %s", cell(c.Observation.Refused))
		}
		if len(c.Details.WritableRootContainers) > 0 {
			line("- Containers with a writable root filesystem: %s", strings.Join(c.Details.WritableRootContainers, ", "))
		}
		for _, violation := range c.Details.Violations {
			line("- Violates `%s`: %s", violation.Policy, cell(violation.Message))
		}
		if len(c.Details.MissingFields) > 0 {
			line("- Fields missing on the live Pod: %s", strings.Join(c.Details.MissingFields, ", "))
		}
		if c.Details.Smoke != "" {
			line("- Smoke test: %s", cell(c.Details.Smoke))
		}
		for _, log := range c.Details.Logs {
			line("\nLog of `%s`:\n\n%s", log.Container, indent(log.Text))
		}
		if len(c.Details.Events) > 0 {
			line("\nEvents:\n\n%s", indent(strings.Join(c.Details.Events, "\n")))
		}
	}

	line("\n## Conditions\n")
	line("- Started: %s", r.StartedAt.Format(time.RFC3339))
	line("- Finished: %s", r.FinishedAt.Format(time.RFC3339))
	line("- Cluster: `%s`", r.Environment.Cluster)
	line("- Kubernetes: %s", text(r.Environment.KubernetesVersion))
	line("- Pod Security Standard of the test namespaces: %s", verify.PodSecurityLevel(r.TargetPolicy))
	if r.Environment.KindVersion != "" {
		line("- Kind: %s, node image `%s`", r.Environment.KindVersion, r.Environment.NodeImage)
	}
	for _, input := range r.Inputs {
		line("- %s: `%s`, SHA-256 `%s`", input.Role, input.Path, input.SHA256)
	}
	line("- Not run: %s", strings.Join(r.NotRun, ", "))
	line("- Cleanup: %s", cell(r.Cleanup))
	return b.String()
}

// suggestion shows each proposal. A model's words only appear in code blocks,
// where they cannot pass for a part of the report.
func (r *Report) suggestion(line func(string, ...any)) {
	line("## Proposals\n")
	line("A model proposed these patches. It had no part in the verdicts.\n")
	line("- Result: **%s**, %s", r.Suggestion.Status, cell(r.Suggestion.Reason))
	line("- Attempts: %d of at most %d", len(r.Suggestion.Attempts), r.Suggestion.MaxAttempts)
	for i, attempt := range r.Suggestion.Attempts {
		line("\n### Proposal %d\n", i+1)
		switch {
		case attempt.Rejected != "":
			line("- Not run: %s", cell(attempt.Rejected))
		case attempt.Candidate != "":
			line("- Run as: %s", cell(attempt.Candidate))
		default:
			line("- Contains no patch")
		}
		line("- Model: %s, %d input and %d output tokens", cell(attempt.Model), attempt.InputTokens, attempt.OutputTokens)
		line("- Request: `request-%d.txt`, SHA-256 `%s`", i+1, attempt.RequestSHA256)
		if attempt.Patch != "" {
			line("\nPatch:\n\n%s", indent(attempt.Patch))
		}
		if attempt.Proposal.Reason != "" {
			line("\nThe model's reason, not verified:\n\n%s", indent(attempt.Proposal.Reason))
		}
	}
	if strings.Contains(r.Suggestion.Patch, "emptyDir") {
		line("\nThe patch mounts empty directories. They hide files that the image has there, and their content is lost with the Pod.")
	}
	line("")
}

// policies compares what the policies said about each case.
func (r *Report) policies(line func(string, ...any)) {
	cases := r.Cases()
	var violated, sets []string
	for _, c := range cases {
		violated = append(violated, c.Observation.Violations...)
		if c.PolicySet != "" && !slices.Contains(sets, c.PolicySet) {
			sets = append(sets, c.PolicySet)
		}
	}
	slices.Sort(violated)
	others := slices.DeleteFunc(slices.Compact(violated), func(name string) bool { return name == r.TargetPolicy })

	line("\n## Policies\n")
	line("- Target: `%s`", r.TargetPolicy)
	for _, set := range sets {
		line("- Evaluated: %s", cell(set))
	}
	header, rule := "| Policy |", "|---|"
	for _, c := range cases {
		header, rule = header+" "+cell(c.Name)+" |", rule+"---|"
	}
	line("\n%s\n%s", header, rule)
	for _, name := range append([]string{r.TargetPolicy}, others...) {
		row := "| `" + cell(name) + "` |"
		for _, c := range cases {
			row += " " + c.PolicyResult(name) + " |"
		}
		line("%s", row)
	}
	line("\nPolicies that no case violates are not listed. A policy that only a candidate violates is a new finding and leads to FAIL.")
}

// Cases returns the baseline and every candidate that was run.
func (r *Report) Cases() []verify.CaseResult {
	var cases []verify.CaseResult
	if r.Baseline != nil {
		cases = append(cases, *r.Baseline)
	}
	for _, candidate := range r.Candidates {
		if candidate.Case != nil {
			cases = append(cases, *candidate.Case)
		}
	}
	return cases
}

func user(id int64) string {
	if id == 0 {
		return "root"
	}
	return fmt.Sprintf("user %d", id)
}

func text[T ~string](value T) string {
	if value == "" {
		return "unknown"
	}
	return string(value)
}

// cell keeps text from the cluster on one line and inside its table cell.
func cell(value string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(value), " "), "|", `\|`)
}

// indent makes a code block that its content cannot close.
func indent(value string) string {
	return "    " + strings.ReplaceAll(strings.TrimSpace(value), "\n", "\n    ")
}
