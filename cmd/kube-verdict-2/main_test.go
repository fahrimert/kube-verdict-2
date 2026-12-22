package main

import (
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name, args string
		wantCode   int
		wantOutput string
	}{
		{"no command", "", exitError, "Usage:"},
		{"unknown command", "destroy", exitError, "Usage:"},
		{"help", "cleanup -h", exitOK, "-run-id"},
		{"nothing left behind", "cleanup", exitOK, "no test clusters left behind"},
		{"unknown run", "cleanup --run-id 20261222-120000-abc123", exitError, "no ownership record"},
		{"forgotten flag name", "cleanup 20261222-120000-abc123", exitError, "unexpected argument"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			var output strings.Builder
			if code := run(t.Context(), strings.Fields(tt.args), &output, &output); code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if !strings.Contains(output.String(), tt.wantOutput) {
				t.Errorf("output = %q, want it to contain %q", output.String(), tt.wantOutput)
			}
		})
	}
}
