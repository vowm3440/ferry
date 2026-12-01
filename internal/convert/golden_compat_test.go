package convert_test

import (
	"os"
	"path/filepath"
	"testing"

	"ferry/internal/convert"
	"ferry/internal/spec"
)

func TestGoldenMultiClientCompatibilitySuite(t *testing.T) {
	cases := []struct {
		file          string
		wantNodes     int
		wantMinGroups int
		wantWarnings  bool
		wantSkipped   int
	}{
		{file: "v2rayn.txt", wantNodes: 4, wantMinGroups: 0, wantWarnings: false, wantSkipped: 0},
		{file: "3xui.txt", wantNodes: 3, wantMinGroups: 0, wantWarnings: false, wantSkipped: 0},
		{file: "substore.yaml", wantNodes: 3, wantMinGroups: 4, wantWarnings: true, wantSkipped: 0},
		{file: "mihomo.yaml", wantNodes: 2, wantMinGroups: 1, wantWarnings: true, wantSkipped: 1},
		{file: "shadowrocket.txt", wantNodes: 3, wantMinGroups: 0, wantWarnings: false, wantSkipped: 0},
		{file: "hiddify.json", wantNodes: 2, wantMinGroups: 2, wantWarnings: true, wantSkipped: 0},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", tc.file))
			if err != nil {
				t.Fatalf("read fixture %s: %v", tc.file, err)
			}
			res, err := convert.ParseText(string(raw))
			if err != nil {
				t.Fatalf("ParseText(%s) failed: %v", tc.file, err)
			}
			if len(res.Nodes) != tc.wantNodes {
				t.Fatalf("nodes = %d, want %d (skipped=%+v)", len(res.Nodes), tc.wantNodes, res.Skipped)
			}
			if len(res.Groups) < tc.wantMinGroups {
				t.Fatalf("groups = %d, want >= %d", len(res.Groups), tc.wantMinGroups)
			}
			if tc.wantWarnings && len(res.Warnings) == 0 {
				t.Fatalf("expected non-empty document warnings for %s", tc.file)
			}
			if len(res.Skipped) != tc.wantSkipped {
				t.Fatalf("skipped = %d (%+v), want %d", len(res.Skipped), res.Skipped, tc.wantSkipped)
			}
			cfg := spec.Default()
			cfg.Nodes = res.Nodes
			cfg.Groups = res.Groups
			if err := cfg.Validate(); err != nil {
				t.Fatalf("RunSpec.Validate(%s) failed: %v", tc.file, err)
			}
		})
	}
}
