package rulesets

import (
	"bytes"
	"context"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"ferry/internal/routing"
	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/srs"
	sbrule "github.com/sagernet/sing-box/route/rule"
	M "github.com/sagernet/sing/common/metadata"
)

func TestCompileAdListParsesSupportedRulesAndSubtractsExceptions(t *testing.T) {
	content := []byte("! comment\n||ads.example^$all\n@@||allow.example^$document\n0.0.0.0 hosts.example\nplain.example\n##.cosmetic\n||path.example/path\n||bad.example^$script\n")
	preview, data, err := CompileAdList(content)
	if err != nil {
		t.Fatal(err)
	}
	if preview.BlockImported != 3 || preview.AllowImported != 1 || preview.Ignored != 3 || preview.Rejected != 0 {
		t.Fatalf("preview = %+v", preview)
	}
	if bytes.HasPrefix(data, []byte("SRS")) == false {
		t.Fatal("compiled data has no SRS magic")
	}
	decoded, err := srs.Read(bytes.NewReader(data), true)
	if err != nil || len(decoded.Options.Rules) != 1 {
		t.Fatalf("decoded = %+v, err=%v", decoded, err)
	}
	if len(preview.BlockDomains) != 3 || decoded.Options.Rules[0].Type != "logical" {
		t.Fatalf("domains = %v, rule = %+v", preview.BlockDomains, decoded.Options.Rules[0])
	}
	if len(preview.Samples) > 20 {
		t.Fatal("too many samples")
	}
	var _ telemetry.AdListImportPreview = preview
}

func TestAdListSuffixExceptionsSurviveCompilation(t *testing.T) {
	_, data, err := CompileAdList([]byte("||ADS.Example.^\n@@||safe.ads.example^\n||safe.ads.example^\n"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := validateSRS(data)
	if err != nil {
		t.Fatal(err)
	}
	matcher, err := sbrule.NewHeadlessRule(context.Background(), plain.Rules[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		domain string
		want   bool
	}{
		{"ads.example", true}, {"child.ads.example", true}, {"safe.ads.example", false}, {"child.safe.ads.example", false}, {"elsewhere.example", false},
	} {
		metadata := &adapter.InboundContext{Domain: tc.domain, Destination: M.ParseSocksaddr(tc.domain + ":443")}
		if got := matcher.Match(metadata); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.domain, got, tc.want)
		}
	}
}

func TestAdListUnsupportedAndMalformedSamplesAreBounded(t *testing.T) {
	input := strings.Repeat("##"+strings.Repeat("x", 8000)+"\n", 30) + "||bad.example^important\n||good.example^\n"
	preview, _, err := CompileAdList([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if preview.BlockImported != 1 {
		t.Fatalf("malformed modifier imported: %+v", preview.BlockDomains)
	}
	if len(preview.Samples) > 20 {
		t.Fatal("sample count unbounded")
	}
	for _, sample := range preview.Samples {
		if len(sample) > 256 {
			t.Fatal("sample text unbounded")
		}
	}
}

func TestAdListPreviewAndAllowOnlyOutputStayBounded(t *testing.T) {
	var input strings.Builder
	for index := 0; index < 500; index++ {
		input.WriteString("||host-")
		input.WriteString(strconv.Itoa(index))
		input.WriteString(".example^\n")
	}
	preview, data, err := CompileAdList([]byte(input.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.BlockDomains) != routing.AdListPreviewDomainLimit || len(data) == 0 {
		t.Fatalf("preview=%d bytes=%d", len(preview.BlockDomains), len(data))
	}
	_, allowOnly, err := CompileAdList([]byte("@@||safe.example^$document\n"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := validateSRS(allowOnly)
	if err != nil || len(plain.Rules) != 1 {
		t.Fatalf("allow-only list not safely compiled: %v", err)
	}
}

func TestManagerCompilesTextListsAndRetainsCacheOnInvalidRefresh(t *testing.T) {
	content := []byte("||blocked.example^\n@@||safe.blocked.example^\n")
	m := NewWithClient(t.TempDir(), tlsClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(content) })))
	if err := m.Update(context.Background(), "ads-privacy"); err != nil {
		t.Fatal(err)
	}
	plain, err := m.Load("ads-privacy")
	if err != nil || len(plain.Rules) != 1 {
		t.Fatalf("compiled list missing: %v", err)
	}
	digest, err := m.Digest("ads-privacy")
	if err != nil {
		t.Fatal(err)
	}
	content = []byte("<!doctype html><html>error</html>")
	if err := m.Update(context.Background(), "ads-privacy"); err == nil {
		t.Fatal("published invalid list")
	}
	current, err := m.Digest("ads-privacy")
	if err != nil || current != digest {
		t.Fatalf("invalid update replaced cache: %v", err)
	}
}

func TestManagerDoesNotInterpretInvalidBinarySourceAsText(t *testing.T) {
	m := NewWithClient(filepath.Join(t.TempDir(), "cache"), tlsClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("accidental.example")) })))
	if err := m.Update(context.Background(), "geosite-cn"); err == nil {
		t.Fatal("interpreted corrupted SRS as text")
	}
}

func TestCompileAdListRejectsOversizedLine(t *testing.T) {
	input := "||" + string(bytes.Repeat([]byte{'a'}, routing.AdListMaxLineLength)) + "^\n||valid.example^"
	preview, _, err := CompileAdList([]byte(input))
	if err != nil || preview.Rejected != 1 || preview.BlockImported != 1 {
		t.Fatalf("oversized line preview = %+v, err=%v", preview, err)
	}
}
