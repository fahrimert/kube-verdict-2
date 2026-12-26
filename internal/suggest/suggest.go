// Package suggest asks a model for a patch. A model only fills in a few fields;
// this package writes the patch from them. It takes no part in the verdict.
package suggest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Request is everything a model is told. It contains no credentials and offers
// no tools.
type Request struct {
	// Instructions are ours. Data also holds text from the tested application,
	// which must not be trusted.
	Instructions string
	Data         string
	// Schema is the JSON schema of the answer.
	Schema map[string]any
}

// Reply is a model's unchecked answer.
type Reply struct {
	Text         string
	Model        string
	InputTokens  int64
	OutputTokens int64
}

// Provider reaches one model. It returns an error whenever the model did not
// finish a normal answer, for example after a refusal or at a token limit.
type Provider interface {
	Suggest(ctx context.Context, request Request) (Reply, error)
}

// Recorded replays answers from a file, in order. It needs no network.
type Recorded struct {
	replies []json.RawMessage
}

// NewRecorded reads a JSON list with one answer per attempt.
func NewRecorded(data []byte) (*Recorded, error) {
	var replies []json.RawMessage
	if err := json.Unmarshal(data, &replies); err != nil {
		return nil, fmt.Errorf("recorded answers: %w", err)
	}
	if len(replies) == 0 {
		return nil, errors.New("recorded answers: the list is empty")
	}
	return &Recorded{replies}, nil
}

// Suggest returns the next recorded answer.
func (r *Recorded) Suggest(ctx context.Context, _ Request) (Reply, error) {
	if err := ctx.Err(); err != nil {
		return Reply{}, err
	}
	if len(r.replies) == 0 {
		return Reply{}, errors.New("no recorded answer is left")
	}
	next := r.replies[0]
	r.replies = r.replies[1:]
	return Reply{Text: string(next), Model: "recorded"}, nil
}
