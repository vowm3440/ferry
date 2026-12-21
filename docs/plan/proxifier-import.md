# Proxifier `.ppx` Import

Ferry accepts bounded Proxifier Profile XML v3/v4 profiles (version 101 and
version 102) and a standalone RuleList fragment. The import is a preview first:
Rules.Import(ppx, ...) returns an empty Rules slice and stores candidate nodes,
chains, and rules behind a random 256-bit token.

## Support Matrix

| Source section | Supported input | Result |
| --- | --- | --- |
| ProxyList | SOCKS5, HTTP, HTTPS; literal public IP or DNS endpoint; optional plain username/password | Preserved or adapted node candidate |
| ProxyList | SOCKS4, unknown types, NTLM, encrypted/unknown authentication, invalid or private literal endpoint | Skipped with a fixed reason code |
| ChainList | type=simple, 1-4 enabled proxy hops, unique and resolvable members | Adapted detour node chain |
| ChainList | redundancy, load_balancing, empty, duplicate, missing, cyclic, or more than four hops | Skipped |
| RuleList | Name, Comment, Applications, Targets, Ports, Direct, Block, Proxy, Chain | Preserved or adapted rule |
| Options | NameResolution, HandleDirectConnections, and other system options | Listed, never imported |

The fixed reason codes are: unsupported_protocol, unsupported_auth,
private_proxy_endpoint, invalid_proxy_endpoint, unsupported_chain_type,
chain_too_deep, chain_cycle_or_missing_hop, unresolved_action_target,
unsupported_rule_semantics, catch_all_adapted, system_option_skipped, and
comment_ignored.

## Field Mapping

Proxy.Address and Proxy.Port become the server and server_port fields of a
Ferry socks version 5 or http outbound. HTTPS is an HTTP outbound with
tls.enabled=true. Plain Authentication credentials become username and
password in the backend candidate node only. Preview names, summaries,
warnings, and errors are always redacted and never contain either credential.
The importer treats encrypted=true, mode/type values that request NTLM, other
unknown authentication attributes, and control characters as unsupported
authentication. A bare printable password ending in an ordinary marker such
as == is not rejected solely on that appearance, avoiding false positives.

Rule.Applications, Rule.Targets, and Rule.Ports map to Ferry Apps, Hosts, and
Ports. Direct maps to direct, Block maps to block, and proxy or chain actions
map to proxy with a rewritten Ferry node ID. A Default or enabled full-wildcard
rule becomes a normal Ferry catch-all rule before the fixed builtin-default
rule. A rule comment is informational and does not block import; an independent
comment item is skipped.

## Chain Order

Proxifier order is client -> first listed proxy -> ... -> last listed proxy ->
target. Ferry detours are therefore generated in the reverse reference
direction: hop 2 detours through hop 1, hop 3 through hop 2, and the rule
targets the final hop. Every imported chain receives private cloned nodes, so
the original single-hop proxy remains safe for rules that use it directly.

## Security Boundary

The parser accepts at most 1 MiB (routing.MaxImportBytes), 20 XML levels,
20,000 elements, 50,000 decoder tokens, and 64 KiB of text. DTDs, external
entities, processing instructions other than the XML declaration, namespaces,
duplicate attributes, and malformed structure are rejected. Parsing never
performs DNS resolution or network access. Literal loopback, private, link-local,
CGNAT, and unspecified proxy endpoints are rejected to prevent SSRF. Private
literal addresses in rule targets remain valid routing conditions because the
endpoint check applies only to ProxyList.

## Commit Contract

Rules.CommitPPXImport validates the token, 15-minute TTL, current session
revision, one-time commit state, selected IDs, and all dependencies while the
session transaction is locked. It assigns fresh Ferry IDs, validates the full
RunSpec, and calls the existing applyConfig path once. A failed validation,
persistence, core application, or cancellation leaves the configuration and
token unchanged. A successful commit consumes the token and emits
nodes:updated when nodes were added and rules:applied for the imported rules.
