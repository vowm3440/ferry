# Subscription Fixture Corpus

All files in this directory are synthetic, sanitized fixtures. They contain no
live subscription data. Domains are RFC 2606 names, public IPv4 addresses use
RFC 5737 documentation ranges, and IPv6 examples use RFC 3849. WireGuard tunnel
addresses and loopback listeners are private examples, not server endpoints.
Passwords and key material use `FIXTURE-*` labels or repeated-character values.
Group probe URLs use only `https://cp.example.com/generate_204`.

## Files

| File | Style and coverage |
| --- | --- |
| `v2rayn.txt` | V2RayN links: VLESS Reality (+ `spx`), VMess WS early data, SS2022, Trojan gRPC. |
| `3xui.txt` | 3x-ui links: VLESS WS, Trojan Reality, Hysteria2 port hopping. |
| `substore.yaml` | Sub-Store Clash YAML: SS2022, Hysteria2 hopping, WireGuard, nested groups and rules. |
| `mihomo.yaml` | Mihomo YAML: HTTPUpgrade, TUIC, and an unsupported SSR entry. |
| `shadowrocket.txt` | Shadowrocket-style Trojan, Hysteria2 obfs, and TUIC links. |
| `hiddify.json` | Hiddify/sing-box JSON: selector, URL test, TLS fragment, and Hysteria2. |
| `corpus/base64_mixed_uri.txt` | Base64 subscription: VLESS Reality Vision + `spx`, VMess WS, Trojan gRPC, SS2022, Hysteria2 hopping/obfs/bandwidth, TUIC, AnyTLS, SOCKS5 auth, and WireGuard. |
| `corpus/plain_uri_edge_cases.txt` | Repeated parameters, encoded Unicode/Emoji labels, odd Reality `sid`, padded `pbk`, raw TCP, gRPC mode, Hysteria2 flags, and two locally skipped legacy/unsupported links. |
| `corpus/sip008_ss.json` | SIP008 with SS2022, legacy AEAD, and an unsupported plugin entry. |
| `corpus/clash_full_airport.yaml` | Clash airport export with Reality (+ `spider-x`), WS/gRPC, SS2022 UOT, Hysteria2 hopping, TUIC, WireGuard, 2-hop `dialer-proxy` detours, select/url-test/fallback/AdBlock groups, rules, and one skipped legacy SSR entry. |
| `corpus/singbox_full_bundle.json` | sing-box 1.14-style bundle with detours, WireGuard endpoints, selector/URL-test groups, direct/block outbounds, OMHY node, route, and inbound documentation fields. |
| `corpus/omhy_hysteria2_corpus.txt` | Native Hysteria2 versus oh-my-hysteria hopping and option boundaries. |

## Export Contract

| Format | Preserved subset | Expected downgrades / explicit refusals |
| --- | --- | --- |
| sing-box JSON | Imported outbound fields, WireGuard endpoints, detours, OMHY nodes, and select/URL-test group type, members, URL, interval, and tolerance. | Clash `fallback` groups map to `urltest` on sing-box export (documented downgrade). |
| Clash YAML | Clash-representable protocols, `dialer-proxy` chains, Reality, WS/gRPC, Hysteria2 hopping/options, WireGuard reserved/MTU/keepalive, and supported group probe fields. | `oh-my-hysteria`, SOCKS4, unsupported TLS details (such as non-Hy2 `alpn`/`fragment`/`ech`), or unsupported transport options (`httpupgrade`) are explicitly refused. |
| URI | Supported VLESS/VMess/Trojan/SS/Hysteria2/TUIC/AnyTLS/SOCKS5/WireGuard and OMHY share-link fields (Xray-only `spx` is accepted on import and omitted on export since sing-box does not use it). | Detour chains, unsupported OMHY options, custom HTTP headers, SOCKS4/HTTP, SS `udp_over_tcp`, and multi-peer WireGuard data are explicitly refused. |
| Base64 | The same URI subset, wrapped as a standard padded Base64 subscription. | The same limitations as URI apply. |
| Portable Backup (`ferry-portable-v1`) | Full-state encrypted export/restore of all nodes, outbounds, detours, groups, rules, and settings (verified in `internal/app/corpus_portable_roundtrip_test.go`). | Wrong passphrase or tampered archive rejected cleanly without mutating live config. |
