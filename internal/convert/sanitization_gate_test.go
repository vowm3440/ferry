package convert_test

import (
	"encoding/base64"
	"io/fs"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

var (
	fixtureDomainPattern = regexp.MustCompile(`(?i)(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z][a-z0-9-]*|\blocalhost\b`)
	fixtureIPv4Pattern   = regexp.MustCompile(`(?:[0-9]{1,3}\.){3}[0-9]{1,3}`)
	fixtureIPv6Pattern   = regexp.MustCompile(`(?i)(?:[0-9a-f]{0,4}:){2,}[0-9a-f:]{0,4}(?:/[0-9]{1,3})?`)
	fixtureUUIDPattern   = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	fixtureBase64Pattern = regexp.MustCompile(`^[A-Za-z0-9_+/=-]+$`)
	fixtureVMessPattern  = regexp.MustCompile(`vmess://([A-Za-z0-9_+/=-]+)`)
	fixtureSecretPattern = regexp.MustCompile(`(?i)(password|private[-_]?key|public[-_]?key|presharedkey|pbk)`)
	fixtureDocsNetworks  = []netip.Prefix{
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("2001:db8::/32"),
	}
)

func TestSanitizedCorpusRedline(t *testing.T) {
	err := filepath.WalkDir("testdata", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Errorf("read %s: %v", path, readErr)
			return nil
		}
		scanFixtureText(t, path, string(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func scanFixtureText(t *testing.T, file, raw string) {
	queue, seen := []string{raw}, map[string]bool{}
	for len(queue) > 0 {
		text := queue[0]
		queue = queue[1:]
		if seen[text] {
			continue
		}
		seen[text] = true
		scanFixtureAddresses(t, file, text)
		scanFixtureSecrets(t, file, text)
		var document any
		if yaml.Unmarshal([]byte(text), &document) == nil {
			checkFixtureProbeURLs(t, file, document)
			checkStructuredFixtureSecrets(t, file, document)
		}
		queue = append(queue, decodeFixtureLayers(text)...)
	}
}

func decodeFixtureLayers(text string) []string {
	decoded := []string{}
	if value, err := url.QueryUnescape(text); err == nil && value != text && utf8.ValidString(value) {
		decoded = append(decoded, value)
	}
	compact := strings.Join(strings.Fields(text), "")
	if len(compact) > 40 && fixtureBase64Pattern.MatchString(compact) {
		if value := decodeFixtureBase64(compact); value != "" {
			decoded = append(decoded, value)
		}
	}
	for _, match := range fixtureVMessPattern.FindAllStringSubmatch(text, -1) {
		if value := decodeFixtureBase64(match[1]); value != "" {
			decoded = append(decoded, value)
		}
	}
	return decoded
}

func decodeFixtureBase64(value string) string {
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if data, err := encoding.DecodeString(value); err == nil && utf8.Valid(data) {
			return string(data)
		}
	}
	return ""
}

func scanFixtureAddresses(t *testing.T, file, text string) {
	for _, span := range fixtureDomainPattern.FindAllStringIndex(text, -1) {
		domain := text[span[0]:span[1]]
		if fixturePathWord(text, span[0]) || fixtureFilenameSuffix(domain) {
			continue
		}
		if _, err := netip.ParseAddr(strings.TrimSuffix(domain, ".")); err == nil {
			continue
		}
		if !allowedFixtureDomain(strings.TrimSuffix(strings.ToLower(domain), ".")) {
			t.Errorf("%s contains non-reserved domain %q", file, domain)
		}
	}
	for _, raw := range fixtureIPv4Pattern.FindAllString(text, -1) {
		checkFixtureIP(t, file, raw)
	}
	for _, raw := range fixtureIPv6Pattern.FindAllString(text, -1) {
		checkFixtureIP(t, file, raw)
	}
}

func fixtureFilenameSuffix(domain string) bool {
	for _, suffix := range []string{".txt", ".yaml", ".json", ".png", ".go", ".md"} {
		if strings.HasSuffix(strings.ToLower(domain), suffix) {
			return true
		}
	}
	return false
}

func fixturePathWord(text string, start int) bool {
	if start == 0 || text[start-1] != '/' && text[start-1] != '`' {
		return false
	}
	return start < 2 || text[start-2] != '/'
}

func allowedFixtureDomain(domain string) bool {
	if domain == "localhost" || domain == "example.com" || domain == "example.net" || domain == "example.org" {
		return true
	}
	for _, suffix := range []string{".example.com", ".example.net", ".example.org", ".test", ".invalid"} {
		if strings.HasSuffix(domain, suffix) {
			return true
		}
	}
	return false
}

func checkFixtureIP(t *testing.T, file, raw string) {
	address := raw
	if host, _, ok := strings.Cut(raw, "/"); ok {
		address = host
	}
	ip, err := netip.ParseAddr(address)
	if err != nil || allowedFixtureIP(ip) {
		return
	}
	t.Errorf("%s contains non-documentation public IP %q", file, raw)
}

func allowedFixtureIP(ip netip.Addr) bool {
	for _, network := range fixtureDocsNetworks {
		if network.Contains(ip) {
			return true
		}
	}
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast()
}

func scanFixtureSecrets(t *testing.T, file, text string) {
	for _, value := range fixtureUUIDPattern.FindAllString(text, -1) {
		if !placeholderUUID(value) {
			t.Errorf("%s contains non-placeholder UUID %q", file, value)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "://") {
			scanFixtureURISecrets(t, file, strings.TrimSpace(line))
		}
	}
}

func placeholderUUID(value string) bool {
	plain := strings.ReplaceAll(strings.ToLower(value), "-", "")
	if len(strings.Trim(plain, string(plain[0]))) == 0 {
		return true
	}
	base := plain[0]
	for index, char := range plain {
		if index == 12 && char >= '1' && char <= '8' || index == 16 && strings.ContainsRune("89ab", char) {
			continue
		}
		if char != rune(base) {
			return false
		}
	}
	return true
}

func scanFixtureURISecrets(t *testing.T, file, line string) {
	u, err := url.Parse(line)
	if err != nil || u.User == nil {
		return
	}
	user, password, hasPassword := u.User.Username(), "", false
	password, hasPassword = u.User.Password()
	switch strings.ToLower(u.Scheme) {
	case "vless", "tuic":
		if !placeholderUUID(user) {
			t.Errorf("%s contains non-placeholder URI UUID %q", file, user)
		}
		if hasPassword {
			checkFixtureSecret(t, file, "password", password)
		}
	case "wireguard":
		checkFixtureSecret(t, file, "private key", user)
	case "ss":
		if decoded := decodeFixtureBase64(user); decoded != "" {
			_, user, _ = strings.Cut(decoded, ":")
			checkFixtureSecret(t, file, "SS password", user)
		}
	default:
		if hasPassword {
			checkFixtureSecret(t, file, "username", user)
			checkFixtureSecret(t, file, "password", password)
		} else {
			checkFixtureSecret(t, file, "password", user)
		}
	}
	for key, values := range u.Query() {
		if fixtureSecretPattern.MatchString(key) {
			for _, value := range values {
				checkFixtureSecret(t, file, key, value)
			}
		}
	}
}

func checkFixtureSecret(t *testing.T, file, field, value string) {
	upper := strings.ToUpper(value)
	if strings.Contains(upper, "FIXTURE") || strings.Contains(upper, "PLACEHOLDER") {
		return
	}
	plain := strings.TrimRight(value, "=")
	if len(plain) >= 16 && len(strings.Trim(plain, string(plain[0]))) == 0 {
		return
	}
	t.Errorf("%s contains non-placeholder %s value %q", file, field, value)
}

func checkStructuredFixtureSecrets(t *testing.T, file string, value any) {
	switch current := value.(type) {
	case map[string]any:
		for key, child := range current {
			if fixtureSecretPattern.MatchString(key) {
				if secret, ok := child.(string); ok {
					checkFixtureSecret(t, file, key, secret)
				}
			}
			checkStructuredFixtureSecrets(t, file, child)
		}
	case []any:
		for _, child := range current {
			checkStructuredFixtureSecrets(t, file, child)
		}
	}
}

func checkFixtureProbeURLs(t *testing.T, file string, value any) {
	switch current := value.(type) {
	case map[string]any:
		kind, _ := current["type"].(string)
		if kind == "urltest" || kind == "url-test" || kind == "fallback" {
			if probe, ok := current["url"].(string); ok && probe != "https://cp.example.com/generate_204" {
				t.Errorf("%s has non-standard group probe URL %q", file, probe)
			}
		}
		for _, child := range current {
			checkFixtureProbeURLs(t, file, child)
		}
	case []any:
		for _, child := range current {
			checkFixtureProbeURLs(t, file, child)
		}
	}
}
