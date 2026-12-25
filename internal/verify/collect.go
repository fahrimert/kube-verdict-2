package verify

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/fahrimert/kube-verdict-2/internal/policy"
)

const (
	collectTimeout  = 15 * time.Second
	maxLogLines     = 20
	maxLogBytes     = 4096
	maxEvents       = 10
	maxMessageBytes = 400

	logAttempts = 6
	logPause    = 500 * time.Millisecond
	// The kubelet sends this in place of a log, without an error, when it has
	// just removed the container. That happens while a container keeps crashing.
	logGone = "unable to retrieve container logs for "
)

// Details explains an observation to a human reader. It never influences a
// verdict.
type Details struct {
	Pod                    *PodSummary      `json:"pod,omitempty"`
	WritableRootContainers []string         `json:"writableRootContainers,omitempty"`
	Violations             []policy.Finding `json:"violations,omitempty"`
	MissingFields          []string         `json:"missingFields,omitempty"`
	Smoke                  string           `json:"smoke,omitempty"`
	Logs                   []Log            `json:"logs,omitempty"`
	Events                 []string         `json:"events,omitempty"`
}

// PodSummary is the part of the Pod status worth keeping.
type PodSummary struct {
	Name     string            `json:"name"`
	Phase    string            `json:"phase"`
	Restarts int32             `json:"restarts"`
	ImageIDs map[string]string `json:"imageIDs"`
	// UserIDs are the users that the containers really ran as; 0 is root.
	UserIDs map[string]int64 `json:"userIDs,omitempty"`
}

// Log is the end of one container's output.
type Log struct {
	Container string `json:"container"`
	Text      string `json:"text"`
}

func summarize(pod *corev1.Pod) *PodSummary {
	summary := &PodSummary{Name: pod.Name, Phase: string(pod.Status.Phase), ImageIDs: map[string]string{}, UserIDs: map[string]int64{}}
	for _, status := range containerStatuses(pod) {
		summary.Restarts += status.RestartCount
		summary.ImageIDs[status.Name] = status.ImageID
		if status.User != nil && status.User.Linux != nil {
			summary.UserIDs[status.Name] = status.User.Linux.UID
		}
	}
	return summary
}

// collect adds logs and events. Both are best effort: the checks already have
// their results, so a missing log must not change them.
func (e Experiment) collect(ctx context.Context, result *CaseResult) {
	ctx, cancel := context.WithTimeout(ctx, collectTimeout)
	defer cancel()

	if result.Details.Pod != nil {
		pod, err := e.Client.CoreV1().Pods(result.Namespace).Get(ctx, result.Details.Pod.Name, metav1.GetOptions{})
		if err == nil {
			for _, status := range containerStatuses(pod) {
				if text := e.containerLog(ctx, pod, status); text != "" {
					result.Details.Logs = append(result.Details.Logs, Log{status.Name, text})
				}
			}
		}
	}

	events, err := e.Client.CoreV1().Events(result.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return
	}
	slices.SortStableFunc(events.Items, func(a, b corev1.Event) int {
		return a.LastTimestamp.Compare(b.LastTimestamp.Time)
	})
	for _, event := range events.Items[max(0, len(events.Items)-maxEvents):] {
		message := event.Message
		if len(message) > maxMessageBytes {
			message = strings.ToValidUTF8(message[:maxMessageBytes], "") + "..."
		}
		result.Details.Events = append(result.Details.Events, redact(fmt.Sprintf("%s %s: %s", event.Type, event.Reason, message)))
	}
}

// containerLog returns the end of a container's output, or "" if there is none.
func (e Experiment) containerLog(ctx context.Context, pod *corev1.Pod, status corev1.ContainerStatus) string {
	for range logAttempts {
		text, gone := e.tryContainerLog(ctx, pod, status)
		if !gone {
			return text
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(logPause):
		}
	}
	return ""
}

// tryContainerLog prefers the output of a crashed container over the output of
// the one that replaced it. It reports gone if a container was removed before
// its log could be read. The next crash leaves a new one.
func (e Experiment) tryContainerLog(ctx context.Context, pod *corev1.Pod, status corev1.ContainerStatus) (text string, gone bool) {
	lines, bytes := int64(maxLogLines), int64(maxLogBytes)
	for _, previous := range []bool{status.LastTerminationState.Terminated != nil, false} {
		data, err := e.Client.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
			Container: status.Name, Previous: previous, TailLines: &lines, LimitBytes: &bytes,
		}).DoRaw(ctx)
		text := strings.TrimSpace(string(data))
		if strings.HasPrefix(text, logGone) {
			gone = true
		} else if err == nil && text != "" {
			return redact(strings.ToValidUTF8(text, "?")), false
		}
	}
	return "", gone
}

var secretPattern = regexp.MustCompile(`(?i)([\w-]*(?:password|passwd|secret|token|api[-_]?key|authorization)[\w-]*["']?\s*[:=]\s*)(?:(?:bearer|basic)\s+)?("[^"]*"|'[^']*'|[^\s,;}]+)`)

// redact hides values that follow a name like "password". It catches common
// cases only and does not make logs from real systems safe to share.
func redact(text string) string {
	return secretPattern.ReplaceAllString(text, "${1}[REDACTED]")
}
