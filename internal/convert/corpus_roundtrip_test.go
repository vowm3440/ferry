package convert_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ferry/internal/convert"
	"ferry/internal/spec"
)

func TestCorpusInputsValidateAndReportExactCounts(t *testing.T) {
	cases := []struct {
		file         string
		wantNodes    int
		wantGroups   int
		wantSkipped  int
		wantWarnings int
	}{
		{file: "corpus/base64_mixed_uri.txt", wantNodes: 9, wantGroups: 0, wantSkipped: 0, wantWarnings: 0},
		{file: "corpus/plain_uri_edge_cases.txt", wantNodes: 5, wantGroups: 0, wantSkipped: 2, wantWarnings: 0},
		{file: "corpus/sip008_ss.json", wantNodes: 2, wantGroups: 0, wantSkipped: 1, wantWarnings: 0},
		{file: "corpus/clash_full_airport.yaml", wantNodes: 11, wantGroups: 4, wantSkipped: 1, wantWarnings: 2},
		{file: "corpus/singbox_full_bundle.json", wantNodes: 12, wantGroups: 2, wantSkipped: 0, wantWarnings: 2},
		{file: "corpus/omhy_hysteria2_corpus.txt", wantNodes: 2, wantGroups: 0, wantSkipped: 0, wantWarnings: 0},
	}
	for _, tc := range cases {
		t.Run(filepath.Base(tc.file), func(t *testing.T) {
			parsed, err := convert.ParseText(readCorpusFixture(t, tc.file))
			if err != nil {
				t.Fatalf("ParseText(%s): %v", tc.file, err)
			}
			if len(parsed.Nodes) != tc.wantNodes || len(parsed.Groups) != tc.wantGroups || len(parsed.Skipped) != tc.wantSkipped || len(parsed.Warnings) != tc.wantWarnings {
				t.Fatalf("counts = (nodes=%d groups=%d skipped=%d warnings=%d), want (%d,%d,%d,%d); skipped=%+v warnings=%v",
					len(parsed.Nodes), len(parsed.Groups), len(parsed.Skipped), len(parsed.Warnings),
					tc.wantNodes, tc.wantGroups, tc.wantSkipped, tc.wantWarnings, parsed.Skipped, parsed.Warnings)
			}
			config := spec.Default()
			config.Nodes, config.Groups = parsed.Nodes, parsed.Groups
			if err := config.Validate(); err != nil {
				t.Fatalf("RunSpec.Validate(%s): %v", tc.file, err)
			}
		})
	}
}

func TestCorpusExportRoundTripPreservesFields(t *testing.T) {
	t.Run("singbox-full-bundle-roundtrip", func(t *testing.T) {
		parsed, err := convert.ParseText(readCorpusFixture(t, "corpus/singbox_full_bundle.json"))
		if err != nil {
			t.Fatal(err)
		}
		exported, err := convert.Export(parsed.Nodes, parsed.Groups, "singbox")
		if err != nil {
			t.Fatalf("Export(singbox): %v", err)
		}
		reimported, err := convert.ParseText(exported)
		if err != nil {
			t.Fatalf("ParseText(singbox export): %v", err)
		}
		assertNodesPreserved(t, parsed.Nodes, reimported.Nodes)
		assertGroupsPreserved(t, parsed.Nodes, parsed.Groups, reimported.Nodes, reimported.Groups, false)
	})

	t.Run("clash-full-airport-roundtrip", func(t *testing.T) {
		parsed, err := convert.ParseText(readCorpusFixture(t, "corpus/clash_full_airport.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		// Export Clash-representable subset (all nodes except non-Hy2 TUIC ALPN & SS UOT which Clash export explicitly guards).
		clashNodes := filterNodesByTag(parsed.Nodes, func(tag string) bool {
			return tag != "TUIC" && tag != "SS2022-UOT"
		})
		clashGroups := filterGroupsForNodes(parsed.Groups, clashNodes)
		exported, err := convert.Export(clashNodes, clashGroups, "clash")
		if err != nil {
			t.Fatalf("Export(clash): %v", err)
		}
		reimported, err := convert.ParseText(exported)
		if err != nil {
			t.Fatalf("ParseText(clash export): %v", err)
		}
		assertNodesPreserved(t, clashNodes, reimported.Nodes)
		assertGroupsPreserved(t, clashNodes, clashGroups, reimported.Nodes, reimported.Groups, false)

		// Full airport -> sing-box JSON preserves all 11 nodes (including TUIC & SS2022-UOT) and maps fallback -> urltest.
		sbExported, err := convert.Export(parsed.Nodes, parsed.Groups, "singbox")
		if err != nil {
			t.Fatalf("Export(clash->singbox): %v", err)
		}
		sbReimported, err := convert.ParseText(sbExported)
		if err != nil {
			t.Fatalf("ParseText(clash->singbox): %v", err)
		}
		assertNodesPreserved(t, parsed.Nodes, sbReimported.Nodes)
		assertGroupsPreserved(t, parsed.Nodes, parsed.Groups, sbReimported.Nodes, sbReimported.Groups, true)
	})

	t.Run("uri-and-base64-mixed-roundtrip", func(t *testing.T) {
		parsed, err := convert.ParseText(readCorpusFixture(t, "corpus/base64_mixed_uri.txt"))
		if err != nil {
			t.Fatal(err)
		}
		for _, format := range []string{"uri", "base64"} {
			exported, err := convert.Export(parsed.Nodes, nil, format)
			if err != nil {
				t.Fatalf("Export(%s): %v", format, err)
			}
			reimported, err := convert.ParseText(exported)
			if err != nil {
				t.Fatalf("ParseText(%s): %v", format, err)
			}
			assertNodesPreserved(t, parsed.Nodes, reimported.Nodes)
		}
	})

	t.Run("plain-uri-edge-cases-and-sip008-roundtrip", func(t *testing.T) {
		for _, file := range []string{"corpus/plain_uri_edge_cases.txt", "corpus/sip008_ss.json"} {
			parsed, err := convert.ParseText(readCorpusFixture(t, file))
			if err != nil {
				t.Fatal(err)
			}
			sb, err := convert.Export(parsed.Nodes, nil, "singbox")
			if err != nil {
				t.Fatalf("%s Export(singbox): %v", file, err)
			}
			reimported, err := convert.ParseText(sb)
			if err != nil {
				t.Fatalf("%s ParseText(singbox): %v", file, err)
			}
			assertNodesPreserved(t, parsed.Nodes, reimported.Nodes)
		}
	})
}

func TestCorpusExportExplicitRefusalsNeverSilentlyDropFields(t *testing.T) {
	omhyParsed, err := convert.ParseText(readCorpusFixture(t, "corpus/omhy_hysteria2_corpus.txt"))
	if err != nil {
		t.Fatal(err)
	}
	omhyNode := findNodeByTag(t, omhyParsed.Nodes, "OMHY-full")
	if _, err := convert.Export([]spec.Node{omhyNode}, nil, "clash"); err == nil {
		t.Fatal("Clash export must refuse oh-my-hysteria instead of dropping fields")
	}
	if _, err := convert.Export([]spec.Node{omhyNode}, nil, "uri"); err == nil {
		t.Fatal("URI export must refuse OMHY hop/fast_open options instead of dropping fields")
	}

	clashParsed, err := convert.ParseText(readCorpusFixture(t, "corpus/clash_full_airport.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	detourNode := findNodeByTag(t, clashParsed.Nodes, "Relay-two")
	relayOne := findNodeByTag(t, clashParsed.Nodes, "Relay-one")
	if _, err := convert.Export([]spec.Node{relayOne, detourNode}, nil, "uri"); err == nil {
		t.Fatal("URI export must refuse detour chains instead of silently dropping detour")
	}
	ssUOT := findNodeByTag(t, clashParsed.Nodes, "SS2022-UOT")
	if _, err := convert.Export([]spec.Node{ssUOT}, nil, "uri"); err == nil {
		t.Fatal("URI export must refuse Shadowsocks udp_over_tcp instead of silently dropping it")
	}

	mihomoParsed, err := convert.ParseText(readCorpusFixture(t, "mihomo.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	httpUpgrade := findNodeByTag(t, mihomoParsed.Nodes, "TW-HTTPUpgrade")
	if _, err := convert.Export([]spec.Node{httpUpgrade}, nil, "clash"); err == nil {
		t.Fatal("Clash export must refuse unsupported httpupgrade transport instead of dropping it")
	}
	if _, err := convert.Export([]spec.Node{httpUpgrade}, nil, "uri"); err == nil {
		t.Fatal("URI export must refuse unsupported httpupgrade transport instead of dropping it")
	}
}

func assertNodesPreserved(t *testing.T, want, got []spec.Node) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("node count = %d, want %d", len(got), len(want))
	}
	wantTagByID := map[string]string{}
	gotTagByID := map[string]string{}
	for _, n := range want {
		wantTagByID[n.ID] = n.Tag
	}
	for _, n := range got {
		gotTagByID[n.ID] = n.Tag
	}
	for i := range want {
		w, g := want[i], got[i]
		if w.Tag != g.Tag {
			t.Fatalf("node[%d] tag = %q, want %q", i, g.Tag, w.Tag)
		}
		if wantTagByID[w.Detour] != gotTagByID[g.Detour] {
			t.Fatalf("node %q detour target = %q, want %q", w.Tag, gotTagByID[g.Detour], wantTagByID[w.Detour])
		}
		wo, goObj := decodeNormalizedOutbound(t, w.Outbound), decodeNormalizedOutbound(t, g.Outbound)
		if !reflect.DeepEqual(wo, goObj) {
			t.Fatalf("node %q outbound mismatch:\n got: %#v\nwant: %#v", w.Tag, goObj, wo)
		}
	}
}

func assertGroupsPreserved(t *testing.T, wantNodes []spec.Node, wantGroups []spec.Group, gotNodes []spec.Node, gotGroups []spec.Group, allowFallbackDowngrade bool) {
	t.Helper()
	if len(wantGroups) != len(gotGroups) {
		t.Fatalf("group count = %d, want %d", len(gotGroups), len(wantGroups))
	}
	wantNames := map[string]string{"__direct": "__direct", "__block": "__block"}
	gotNames := map[string]string{"__direct": "__direct", "__block": "__block"}
	for _, n := range wantNodes {
		wantNames[n.ID] = n.Tag
	}
	for _, g := range wantGroups {
		wantNames[g.ID] = g.Name
	}
	for _, n := range gotNodes {
		gotNames[n.ID] = n.Tag
	}
	for _, g := range gotGroups {
		gotNames[g.ID] = g.Name
	}
	for i := range wantGroups {
		w, g := wantGroups[i], gotGroups[i]
		wantType := w.Type
		if allowFallbackDowngrade && wantType == "fallback" {
			wantType = "urltest"
		}
		if g.Name != w.Name || g.Type != wantType || g.Interval != w.Interval || g.Tolerance != w.Tolerance || g.TestURL != w.TestURL {
			t.Fatalf("group %q mismatch: got=%+v want=%+v", w.Name, g, w)
		}
		wMembers, gMembers := resolveMemberNames(w.Members, wantNames), resolveMemberNames(g.Members, gotNames)
		if !reflect.DeepEqual(wMembers, gMembers) {
			t.Fatalf("group %q members = %v, want %v", w.Name, gMembers, wMembers)
		}
	}
}

func decodeNormalizedOutbound(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal outbound: %v", err)
	}
	delete(obj, "detour")
	return obj
}

func resolveMemberNames(ids []string, lookup map[string]string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = lookup[id]
	}
	return out
}

func filterNodesByTag(nodes []spec.Node, keep func(string) bool) []spec.Node {
	out := make([]spec.Node, 0, len(nodes))
	for _, n := range nodes {
		if keep(n.Tag) {
			out = append(out, n)
		}
	}
	return out
}

func filterGroupsForNodes(groups []spec.Group, nodes []spec.Node) []spec.Group {
	valid := map[string]bool{"__direct": true, "__block": true}
	for _, n := range nodes {
		valid[n.ID] = true
	}
	for _, g := range groups {
		valid[g.ID] = true
	}
	out := make([]spec.Group, 0, len(groups))
	for _, g := range groups {
		members := make([]string, 0, len(g.Members))
		for _, id := range g.Members {
			if valid[id] {
				members = append(members, id)
			}
		}
		if len(members) > 0 {
			g.Members = members
			out = append(out, g)
		}
	}
	return out
}

func findNodeByTag(t *testing.T, nodes []spec.Node, tag string) spec.Node {
	t.Helper()
	for _, n := range nodes {
		if n.Tag == tag {
			return n
		}
	}
	t.Fatalf("node %q not found", tag)
	return spec.Node{}
}

func readCorpusFixture(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatalf("read fixture %s: %v", file, err)
	}
	return strings.TrimSpace(string(data))
}
