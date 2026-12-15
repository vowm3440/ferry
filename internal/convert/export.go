package convert

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ferry/internal/spec"
	"ferry/internal/spec/policy"
	"gopkg.in/yaml.v3"
)

func Export(nodes []spec.Node, groups []spec.Group, format string) (string, error) {
	config := spec.Default()
	config.Nodes = nodes
	config.Groups = groups
	parsed, err := config.ValidateAndParse()
	if err != nil || len(parsed.Nodes) == 0 {
		if format == "uri" || format == "base64" {
			for _, node := range nodes {
				if target, err := node.EffectiveDetour(); (target != "" || err != nil) && policy.NodeBridge(node.Outbound) == "omhy" {
					return "", errors.New("oh-my-hysteria 不支持前置代理，请移除前置代理后使用 JSON 导出")
				}
			}
		}
		return "", errors.New("没有可导出的有效节点")
	}
	var result []byte
	if format == "uri" || format == "base64" {
		lines := make([]string, 0, len(parsed.Nodes))
		for _, node := range parsed.Nodes {
			link, err := exportURI(node)
			if err != nil {
				return "", err
			}
			lines = append(lines, link)
		}
		result = []byte(strings.Join(lines, "\n"))
		if format == "base64" {
			result = []byte(base64.StdEncoding.EncodeToString(result))
		}
	} else if format == "singbox" || format == "clash" {
		document, buildErr := exportDocument(parsed.Nodes, groups, format)
		if buildErr != nil {
			return "", buildErr
		}
		if format == "clash" {
			result, err = yaml.Marshal(document)
		} else {
			result, err = json.MarshalIndent(document, "", "  ")
		}
	} else {
		return "", errors.New("不支持此导出格式")
	}
	if err != nil || len(result) > MaxBytes {
		return "", errors.New("导出内容无法编码或超过 1 MiB")
	}
	return string(result), nil
}

func exportNames(nodes []spec.ParsedNode, groups []spec.Group) map[string]string {
	names := map[string]string{"__direct": "DIRECT", "__block": "REJECT"}
	used := map[string]bool{"DIRECT": true, "REJECT": true}
	add := func(id, name string) {
		if used[name] {
			name += " [" + id + "]"
		}
		for used[name] {
			name += "_"
		}
		used[name] = true
		names[id] = name
	}
	for _, node := range nodes {
		add(node.ID, node.Tag)
	}
	for _, group := range groups {
		add(group.ID, group.Name)
	}
	return names
}

func exportDocument(nodes []spec.ParsedNode, groups []spec.Group, format string) (map[string]any, error) {
	names := exportNames(nodes, groups)
	outbounds, endpoints, err := exportDocumentNodes(nodes, format, names)
	if err != nil {
		return nil, err
	}
	groupItems := exportDocumentGroups(groups, format, names)
	if format == "clash" {
		return map[string]any{"proxies": outbounds, "proxy-groups": groupItems}, nil
	}
	outbounds = append(outbounds, groupItems...)
	outbounds = append(outbounds, map[string]any{"type": "direct", "tag": "DIRECT"})
	if groupsReference(groups, "__block") {
		outbounds = append(outbounds, map[string]any{"type": "block", "tag": "REJECT"})
	}
	doc := map[string]any{"outbounds": outbounds}
	if len(endpoints) > 0 {
		doc["endpoints"] = endpoints
	}
	return doc, nil
}

func exportDocumentNodes(nodes []spec.ParsedNode, format string, names map[string]string) ([]any, []any, error) {
	outbounds, endpoints := []any{}, []any{}
	for _, node := range nodes {
		value, isEndpoint, err := exportNodeEntry(node, format, names)
		if err != nil {
			return nil, nil, err
		}
		if isEndpoint {
			endpoints = append(endpoints, value)
		} else {
			outbounds = append(outbounds, value)
		}
	}
	return outbounds, endpoints, nil
}

func exportDocumentGroups(groups []spec.Group, format string, names map[string]string) []any {
	groupItems := []any{}
	for _, group := range groups {
		members := make([]string, 0, len(group.Members))
		for _, id := range group.Members {
			members = append(members, names[id])
		}
		value := map[string]any{}
		if format == "clash" {
			kind := group.Type
			if kind == "urltest" {
				kind = "url-test"
			}
			value["name"], value["type"], value["proxies"] = names[group.ID], kind, members
		} else {
			kind := group.Type
			if kind == "select" {
				kind = "selector"
			} else if kind == "fallback" {
				kind = "urltest"
			}
			value["tag"], value["type"], value["outbounds"] = names[group.ID], kind, members
		}
		if group.TestURL != "" {
			value["url"] = group.TestURL
		}
		if group.Interval != "" {
			if format == "clash" {
				duration, _ := time.ParseDuration(group.Interval)
				value["interval"] = int(duration.Seconds())
			} else {
				value["interval"] = group.Interval
			}
		}
		if group.Tolerance > 0 {
			value["tolerance"] = group.Tolerance
		}
		groupItems = append(groupItems, value)
	}
	return groupItems
}

func groupsReference(groups []spec.Group, memberID string) bool {
	for _, g := range groups {
		for _, m := range g.Members {
			if m == memberID {
				return true
			}
		}
	}
	return false
}

func exportNodeEntry(node spec.ParsedNode, format string, names map[string]string) (map[string]any, bool, error) {
	value := node.Fields
	name := names[node.ID]
	detourName := names[node.Detour]
	delete(value, "detour")
	if format == "clash" {
		mapped, err := exportClash(value)
		if err != nil {
			return nil, false, err
		}
		mapped["name"] = name
		if detourName != "" {
			mapped["dialer-proxy"] = detourName
		}
		return mapped, false, nil
	}
	if node.Kind == "wireguard" {
		return exportWireGuardSingbox(value, name, detourName), true, nil
	}
	value["tag"] = name
	if detourName != "" {
		value["detour"] = detourName
	}
	return value, false, nil
}

func scalar(value any) string {
	if value == nil {
		return ""
	}
	// JSON numbers such as the maximum bandwidth must round-trip as decimals.
	if n, ok := value.(float64); ok {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return fmt.Sprint(value)
}
