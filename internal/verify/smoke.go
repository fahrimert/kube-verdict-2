package verify

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	utilnet "k8s.io/apimachinery/pkg/util/net"
	"k8s.io/client-go/kubernetes"
)

const (
	// smokeTimeout limits how long a ready application may give no answer,
	// for example because the Service does not route to its Pod yet.
	smokeTimeout = 15 * time.Second
	// smokeAttemptTimeout limits one request.
	smokeAttemptTimeout = 5 * time.Second
	smokePath           = "smoke"
)

// SmokeResult is the outcome of the smoke test. Detail describes the answer.
type SmokeResult struct {
	Result Result
	Detail string
}

// HTTPSmoke returns a smoke test that sends a random value to /smoke through
// the API server and expects the same value back as {"nonce": "..."}. The
// random value rules out a canned or cached answer.
func HTTPSmoke(client kubernetes.Interface, service *corev1.Service) func(context.Context, string) SmokeResult {
	port := service.Spec.Ports[0].Name
	if port == "" {
		port = strconv.Itoa(int(service.Spec.Ports[0].Port))
	}
	return func(ctx context.Context, namespace string) SmokeResult {
		nonce := rand.Text()
		response := client.CoreV1().RESTClient().Get().
			Namespace(namespace).Resource("services").
			Name(utilnet.JoinSchemeNamePort("http", service.Name, port)).
			SubResource("proxy").Suffix(smokePath).
			Param("nonce", nonce).
			MaxRetries(0). // the caller repeats the test itself
			Do(ctx)
		var status int
		response.StatusCode(&status)
		body, err := response.Raw()
		if status == 0 || fromAPIServer(status, body) {
			return SmokeResult{Unknown, fmt.Sprintf("no answer from the application: %v", err)}
		}

		var answer struct {
			Nonce string `json:"nonce"`
		}
		if status == 200 && json.Unmarshal(body, &answer) == nil && answer.Nonce == nonce {
			return SmokeResult{Passed, "the application returned the value it was sent"}
		}
		return SmokeResult{Failed, redact(fmt.Sprintf("status %d, body %.200q", status, body))}
	}
}

// fromAPIServer tells an error of the proxy itself, such as a Service without
// endpoints, from an error of the application behind it.
func fromAPIServer(status int, body []byte) bool {
	var answer struct {
		Kind       string `json:"kind"`
		APIVersion string `json:"apiVersion"`
	}
	return status >= 400 && json.Unmarshal(body, &answer) == nil && answer.Kind == "Status" && answer.APIVersion == "v1"
}
