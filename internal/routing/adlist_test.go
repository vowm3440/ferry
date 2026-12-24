package routing

import (
	"strings"
	"testing"
)

func TestParseAdListReturnsDomainRulesAndBoundedReasons(t *testing.T) {
	input := strings.Join([]string{
		"! title",
		"||ads.example^$all",
		"@@||safe.ads.example^$document",
		"0.0.0.0 hosts-one.example hosts-two.example # source",
		"plain.example",
		"##.cosmetic",
		"||path.example/banner.js",
		"||bad.example^important",
		"not a domain",
	}, "\n")
	result, err := ParseAdList([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if result.Preview.BlockImported != 4 || result.Preview.AllowImported != 1 || result.Preview.Ignored != 3 || result.Preview.Rejected != 1 {
		t.Fatalf("preview = %+v", result.Preview)
	}
	if strings.Join(result.BlockDomains, ",") != "ads.example,hosts-one.example,hosts-two.example,plain.example" {
		t.Fatalf("block domains = %v", result.BlockDomains)
	}
	if strings.Join(result.AllowDomains, ",") != "safe.ads.example" {
		t.Fatalf("allow domains = %v", result.AllowDomains)
	}
	if len(result.Preview.Samples) != 4 || !strings.HasPrefix(result.Preview.Samples[0], "ignored:") || !strings.HasPrefix(result.Preview.Samples[3], "rejected:") {
		t.Fatalf("reason samples = %v", result.Preview.Samples)
	}
}

func TestParseAdListBoundsTextAndDomains(t *testing.T) {
	if _, err := ParseAdList(nil); err == nil {
		t.Fatal("empty list accepted")
	}
	if _, err := ParseAdList([]byte(strings.Repeat("x", maxAdListBytes+1))); err == nil {
		t.Fatal("oversized list accepted")
	}
	line := "||" + strings.Repeat("a", AdListMaxLineLength) + "^\n||valid.example^"
	result, err := ParseAdList([]byte(line))
	if err != nil || result.Preview.Rejected != 1 || result.Preview.BlockImported != 1 || len(result.Preview.Samples) != 1 {
		t.Fatalf("oversized-line result = %+v, err=%v", result, err)
	}
}
