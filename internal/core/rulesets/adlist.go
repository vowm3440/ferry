package rulesets

import (
	"bytes"
	"errors"

	"ferry/internal/routing"
	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/common/srs"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

// CompileAdList parses the domain subset in routing and encodes the result as SRS.
func CompileAdList(content []byte) (telemetry.AdListImportPreview, []byte, error) {
	parsed, err := routing.ParseAdList(content)
	if err != nil {
		return telemetry.AdListImportPreview{}, nil, err
	}
	blocks := withoutAllowed(parsed.BlockDomains, parsed.AllowDomains)
	plain := option.PlainRuleSet{Rules: []option.HeadlessRule{compiledAdDomains(blocks, parsed.AllowDomains)}}
	var output bytes.Buffer
	if err := srs.Write(&output, plain, C.RuleSetVersionCurrent); err != nil {
		return telemetry.AdListImportPreview{}, nil, errors.New("failed to compile ad filter list")
	}
	return parsed.Preview, output.Bytes(), nil
}

func withoutAllowed(blocks, allows []string) []string {
	allowed := make(map[string]struct{}, len(allows))
	for _, domain := range allows {
		allowed[domain] = struct{}{}
	}
	result := make([]string, 0, len(blocks))
	for _, domain := range blocks {
		if _, ok := allowed[domain]; !ok {
			result = append(result, domain)
		}
	}
	return result
}

func compiledAdDomains(blocks, allows []string) option.HeadlessRule {
	positive := option.HeadlessRule{Type: C.RuleTypeDefault, DefaultOptions: option.DefaultHeadlessRule{DomainSuffix: blocks}}
	if len(blocks) == 0 {
		positive.DefaultOptions.Domain = []string{"empty.invalid"}
		allows = []string{"empty.invalid"}
	}
	if len(allows) == 0 {
		return positive
	}
	negative := option.HeadlessRule{Type: C.RuleTypeDefault, DefaultOptions: option.DefaultHeadlessRule{DomainSuffix: allows, Invert: true}}
	return option.HeadlessRule{Type: C.RuleTypeLogical, LogicalOptions: option.LogicalHeadlessRule{Mode: "and", Rules: []option.HeadlessRule{positive, negative}}}
}
