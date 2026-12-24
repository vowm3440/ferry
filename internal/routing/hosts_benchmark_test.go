package routing

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"ferry/internal/spec"
)

func TestRuleConditionSlicesDeduplicate(t *testing.T) {
	s := spec.Default()
	hosts := hostConditions(s, []string{"EXAMPLE.com", "example.COM", "*.example.org", "*.EXAMPLE.org", "203.0.113.4", "203.0.113.4"})
	if len(hosts) != 3 {
		t.Fatalf("host condition categories = %d, want 3", len(hosts))
	}
	rule := spec.Rule{Apps: []string{"app.exe", "app.exe"}, Network: "any", Ports: []string{"443", "443", "8000-9000", "8000-9000"}}
	other := otherConditions(rule)
	if len(other[0]["process_path_regex"].([]string)) != 1 {
		t.Fatal("duplicate process regex was not removed")
	}
	portRules := other[1]["rules"].([]map[string]any)
	if len(portRules[0]["port"].([]uint16)) != 1 || len(portRules[1]["port_range"].([]string)) != 1 {
		t.Fatal("duplicate port conditions were not removed")
	}
}

func TestGlobPatternPreservesRegexpQuoting(t *testing.T) {
	for _, value := range []string{"alpha.beta", "[one](two)+", "\\server\\app.exe"} {
		if got, want := globPattern(value), regexp.QuoteMeta(value); got != want {
			t.Errorf("globPattern(%q) = %q, want %q", value, got, want)
		}
	}
	want := "app." + string(rune(92)) + ".exe.*"
	if got := globPattern("app?.exe*"); got != want {
		t.Fatalf("wildcard glob = %q", got)
	}
}

func TestProcessPatternMergePreservesCaseAndPathGlobSemantics(t *testing.T) {
	apps := []string{"alpha.exe", "BETA.exe", `C:\Apps\Agent.exe`, `C:\Tools\*.exe`}
	conditions := otherConditions(spec.Rule{Apps: apps})
	merged, ok := conditions[0]["process_path_regex"].([]string)
	if !ok || len(merged) != 3 {
		t.Fatalf("process regex groups = %#v, want one basename group and two path patterns", conditions[0]["process_path_regex"])
	}
	before := compilePatterns(t, []string{
		processPattern(apps[0]), processPattern(apps[1]), processPattern(apps[2]), processPattern(apps[3]),
	})
	after := compilePatterns(t, merged)
	for _, path := range []string{
		`C:\One\ALPHA.EXE`, `D:\BETA.EXE`, `C:\Apps\Agent.exe`, `C:\Tools\other.exe`,
		`C:\Apps\Other.exe`, `C:\Tools\other.txt`, `C:\Apps\Agent.exe.bak`,
	} {
		if want, got := matchIndependent(before, path), matchIndependent(after, path); got != want {
			t.Errorf("merged process patterns match %q = %v, want %v", path, got, want)
		}
	}
}

func BenchmarkExactProcessRegexStrategies(b *testing.B) {
	patterns := make([]string, 16)
	names := make([]string, len(patterns))
	for index := range patterns {
		names[index] = fmt.Sprintf("application-%02d.exe", index)
		patterns[index] = processPattern(names[index])
	}
	mergedPattern := "(?i)(?:" + strings.Join(stripCasePrefix(patterns), "|") + ")"
	candidates := []string{"C:\\Apps\\application-00.exe", "D:\\Tools\\application-15.exe", "C:\\Apps\\other.exe"}
	b.Run("compile-independent", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			for _, pattern := range patterns {
				if _, err := regexp.Compile(pattern); err != nil {
					b.Fatal(err)
				}
			}
		}
	})
	b.Run("compile-merged", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := regexp.Compile(mergedPattern); err != nil {
				b.Fatal(err)
			}
		}
	})
	independent := compilePatterns(b, patterns)
	merged, err := regexp.Compile(mergedPattern)
	if err != nil {
		b.Fatal(err)
	}
	for _, candidate := range candidates {
		if matchIndependent(independent, candidate) != merged.MatchString(candidate) {
			b.Fatalf("merged regex mismatch for %q", candidate)
		}
	}
	b.Run("match-independent", func(b *testing.B) {
		b.ReportAllocs()
		for index := 0; index < b.N; index++ {
			matchIndependent(independent, candidates[index%len(candidates)])
		}
	})
	b.Run("match-merged", func(b *testing.B) {
		b.ReportAllocs()
		for index := 0; index < b.N; index++ {
			merged.MatchString(candidates[index%len(candidates)])
		}
	})
	b.Run("match-basename-equal-fold", func(b *testing.B) {
		b.ReportAllocs()
		for index := 0; index < b.N; index++ {
			candidate := filepath.Base(candidates[index%len(candidates)])
			for _, name := range names {
				if strings.EqualFold(candidate, name) {
					break
				}
			}
		}
	})
}

func BenchmarkProcessConditionConstruction(b *testing.B) {
	for _, count := range []int{2, 16, 128} {
		apps := make([]string, count)
		for index := range apps {
			apps[index] = fmt.Sprintf("application-%03d.exe", index)
		}
		rule := spec.Rule{Apps: apps}
		b.Run(fmt.Sprintf("basenames-%d", count), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				benchmarkProcessConditions = otherConditions(rule)
			}
		})
	}
}

var benchmarkProcessConditions []map[string]any

func stripCasePrefix(patterns []string) []string {
	result := make([]string, len(patterns))
	for index, pattern := range patterns {
		result[index] = strings.TrimPrefix(pattern, "(?i)")
	}
	return result
}

func compilePatterns(tb testing.TB, patterns []string) []*regexp.Regexp {
	tb.Helper()
	result := make([]*regexp.Regexp, 0, len(patterns))
	for _, pattern := range patterns {
		compiled, err := regexp.Compile(pattern)
		if err != nil {
			tb.Fatal(err)
		}
		result = append(result, compiled)
	}
	return result
}

func matchIndependent(patterns []*regexp.Regexp, candidate string) bool {
	for _, pattern := range patterns {
		if pattern.MatchString(candidate) {
			return true
		}
	}
	return false
}
