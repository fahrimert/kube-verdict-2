package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Kind and Kyverno paths do not exist, so nothing can be started.
func TestProposeChecksItsInputFirst(t *testing.T) {
	demo, err := filepath.Abs("../../demo")
	if err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(t.TempDir(), "empty.json")
	if err := os.WriteFile(empty, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := "--baseline " + demo + "/manifests/baseline-v2.yaml --service " + demo + "/manifests/service.yaml"
	answers, target := " --answers "+demo+"/answers/v2.json", " --policy require-ro-rootfs"
	tests := []struct{ name, args, want string }{
		{"no target", files + answers, "are required"},
		{"no answers", files + target, "are required"},
		{"empty answers", files + target + " --answers " + empty, "the list is empty"},
		{"unknown target", files + answers + " --policy mine", "choose one of"},
		{"no attempts", files + answers + target + " --max-attempts 0", "must be 1 to 5"},
		{"too many attempts", files + answers + target + " --max-attempts 6", "must be 1 to 5"},
		{"patch of my own", files + answers + target + " --patch x", "not defined: -patch"},
		{"everything given", files + answers + target, "check the Kyverno version"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			var output strings.Builder
			code := run(t.Context(), append([]string{"propose", "--kind", "/does/not/exist"}, strings.Fields(tt.args)...), &output, &output)
			if code != exitError || !strings.Contains(output.String(), tt.want) {
				t.Errorf("exit code = %d, output = %q, want %q", code, output.String(), tt.want)
			}
			if _, err := os.Stat("runs"); !os.IsNotExist(err) {
				t.Errorf("a run directory was created: %v", err)
			}
		})
	}
}
