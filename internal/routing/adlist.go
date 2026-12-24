package routing

import (
	"errors"
	"net/netip"
	"sort"
	"strings"
	"unicode"

	"ferry/internal/telemetry"
)

const (
	maxAdListBytes          = 16 << 20
	maxAdListLines          = 1_000_000
	maxAdListDomains        = 250_000
	maxAdListSamples        = AdListPreviewDomainLimit
)

const (
	AdListMaxLineLength       = 8192
	AdListPreviewDomainLimit = 20
)

var errAdListLimit = errors.New("ad filter list exceeds an import limit")

type AdListParseResult struct {
	Preview      telemetry.AdListImportPreview
	BlockDomains []string
	AllowDomains []string
}

type adListParser struct {
	blocks  map[string]struct{}
	allows  map[string]struct{}
	preview telemetry.AdListImportPreview
}

// ParseAdList extracts bounded domain-level block and exception rules from
// ABP, uBlock Origin Lite-compatible, AdGuard and hosts text lists.
func ParseAdList(content []byte) (AdListParseResult, error) {
	if len(content) == 0 || len(content) > maxAdListBytes {
		return AdListParseResult{}, errAdListLimit
	}
	parser := adListParser{blocks: map[string]struct{}{}, allows: map[string]struct{}{}}
	lines := strings.Split(string(content), "\n")
	if len(lines) > maxAdListLines {
		return AdListParseResult{}, errAdListLimit
	}
	for _, raw := range lines {
		if err := parser.parseLine(raw); err != nil {
			return AdListParseResult{}, err
		}
	}
	blocks, allows := sortedAdDomains(parser.blocks), sortedAdDomains(parser.allows)
	parser.preview.BlockDomains = previewAdDomains(blocks)
	parser.preview.AllowDomains = previewAdDomains(allows)
	return AdListParseResult{Preview: parser.preview, BlockDomains: blocks, AllowDomains: allows}, nil
}

func (p *adListParser) parseLine(raw string) error {
	if len(raw) > AdListMaxLineLength {
		p.add("rejected", "line too long", raw)
		return nil
	}
	line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
	if line == "" || strings.HasPrefix(line, "!") || strings.HasPrefix(line, "[Adblock") {
		return nil
	}
	if strings.HasPrefix(line, "#") && !browserAdRule(line) {
		return nil
	}
	if browserAdRule(line) {
		p.add("ignored", "cosmetic rule", line)
		return nil
	}
	if hosts, matched := parseHostsDomains(line); matched {
		for _, domain := range hosts {
			p.addDomain(domain, false)
		}
		if len(p.blocks)+len(p.allows) > maxAdListDomains {
			return errAdListLimit
		}
		return nil
	}
	domain, allow, status, reason := parseAdDomainRule(line)
	if status == "block" || status == "allow" {
		p.addDomain(domain, allow)
	} else {
		p.add(status, reason, line)
	}
	if len(p.blocks)+len(p.allows) > maxAdListDomains {
		return errAdListLimit
	}
	return nil
}

func parseAdDomainRule(line string) (string, bool, string, string) {
	allow := strings.HasPrefix(line, "@@")
	if allow {
		line = strings.TrimPrefix(line, "@@")
	}
	if strings.HasPrefix(line, "||") {
		return parseAdSuffixRule(strings.TrimPrefix(line, "||"), allow)
	}
	if strings.Contains(line, "/") {
		return "", false, "ignored", "path or resource rule"
	}
	if strings.ContainsAny(line, "^|$@ \t") {
		return "", false, "rejected", "invalid domain rule"
	}
	domain := normalizeAdDomain(line)
	if !validAdDomain(domain) {
		return "", false, "rejected", "invalid domain rule"
	}
	return domain, allow, adRuleStatus(allow), ""
}

func parseAdSuffixRule(body string, allow bool) (string, bool, string, string) {
	marker := strings.IndexByte(body, '^')
	if marker < 1 {
		if strings.Contains(body, "/") {
			return "", false, "ignored", "path or resource rule"
		}
		return "", false, "rejected", "invalid domain rule"
	}
	domain, suffix := normalizeAdDomain(body[:marker]), body[marker+1:]
	if strings.Contains(domain, "/") {
		return "", false, "ignored", "path or resource rule"
	}
	if !validAdDomain(domain) {
		return "", false, "rejected", "invalid domain rule"
	}
	if suffix != "" && !supportedAdModifier(suffix) {
		return "", false, "ignored", "unsupported resource modifier"
	}
	return domain, allow, adRuleStatus(allow), ""
}

func parseHostsDomains(line string) ([]string, bool) {
	fields := strings.Fields(line)
	if len(fields) < 2 || !hostsAddress(fields[0]) {
		return nil, false
	}
	var domains []string
	for _, field := range fields[1:] {
		if strings.HasPrefix(field, "#") {
			break
		}
		if domain := normalizeAdDomain(field); validAdDomain(domain) {
			domains = append(domains, domain)
		}
	}
	return domains, true
}

func hostsAddress(value string) bool {
	return value == "0.0.0.0" || value == "127.0.0.1" || value == "::" || value == "::1"
}

func (p *adListParser) addDomain(domain string, allow bool) {
	if allow {
		if _, exists := p.allows[domain]; !exists {
			p.preview.AllowImported++
		}
		p.allows[domain] = struct{}{}
		return
	}
	if _, exists := p.blocks[domain]; !exists {
		p.preview.BlockImported++
	}
	p.blocks[domain] = struct{}{}
}

func (p *adListParser) add(status, reason, line string) {
	if status == "ignored" {
		p.preview.Ignored++
	} else {
		p.preview.Rejected++
	}
	if len(p.preview.Samples) < maxAdListSamples {
		if len(line) > 192 {
			line = line[:192] + "…"
		}
		p.preview.Samples = append(p.preview.Samples, status+": "+reason+": "+line)
	}
}

func supportedAdModifier(value string) bool {
	if !strings.HasPrefix(value, "$") {
		return false
	}
	for _, item := range strings.Split(strings.TrimPrefix(value, "$"), ",") {
		if item != "all" && item != "document" && item != "doc" && item != "important" {
			return false
		}
	}
	return true
}

func validAdDomain(value string) bool {
	if value == "" || len(value) > 253 || strings.ContainsFunc(value, unicode.IsControl) {
		return false
	}
	if _, err := netip.ParseAddr(value); err == nil {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, char := range label {
			if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '-' {
				return false
			}
		}
	}
	return strings.Contains(value, ".")
}

func browserAdRule(line string) bool {
	return strings.Contains(line, "##") || strings.Contains(line, "#@#") || strings.Contains(line, "#%#") || strings.Contains(line, "#?#") || strings.Contains(line, "#$#")
}

func adRuleStatus(allow bool) string {
	if allow {
		return "allow"
	}
	return "block"
}

func normalizeAdDomain(value string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(value), "."))
}

func sortedAdDomains(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func previewAdDomains(values []string) []string {
	if len(values) > AdListPreviewDomainLimit {
		values = values[:AdListPreviewDomainLimit]
	}
	return values
}
