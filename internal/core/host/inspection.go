package host

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	include "ferry/internal/core/boxinclude"
	"ferry/internal/core/compile"
	"ferry/internal/telemetry"
	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/protocol/group"
	N "github.com/sagernet/sing/common/network"
)

// A cold probe pays for two handshakes (to the node, then through it to the
// test site); 2 s reported working long-haul nodes as timed out. 5 s is what
// Clash-family clients use. The HTTP client must outlast the probe itself.
const (
	latencyProbeMs      = 5000
	latencyProbeWorkers = 16 // 32 nodes per IPC batch => at most 2 rounds, well inside the 20 s IPC limit
	latencyProbeURL     = "https://www.gstatic.com/generate_204"
)

var connectionID = regexp.MustCompile(`^[a-fA-F0-9-]{36}$`)

func (h *Host) LatencyTest(ctx context.Context, ids []string) (map[string]int, error) {
	i := h.active()
	if i == nil {
		return nil, errStopped
	}
	if ctx.Err() != nil {
		return nil, errCanceled
	}
	if len(ids) == 0 || len(ids) > 128 {
		return nil, userError("每批测速须选择 1 到 128 个节点")
	}
	for _, id := range ids {
		if !i.nodes[id] {
			return nil, userError("测速节点不存在")
		}
	}
	result := make(map[string]int, len(ids))
	var mu sync.Mutex
	var workers sync.WaitGroup
	slots := make(chan struct{}, latencyProbeWorkers)
	for _, id := range ids {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			workers.Wait()
			return result, errCanceled
		}
		workers.Add(1)
		go func(id string) {
			defer workers.Done()
			defer func() { <-slots }()
			delay := i.probeNodeLatency(ctx, id)
			mu.Lock()
			result[id] = delay
			mu.Unlock()
		}(id)
	}
	workers.Wait()
	if ctx.Err() != nil {
		return result, errCanceled
	}
	return result, nil
}

func (i *instance) probeNodeLatency(ctx context.Context, id string) int {
	probeCtx, cancel := context.WithTimeout(ctx, latencyProbeMs*time.Millisecond)
	defer cancel()
	delay, err := i.measureNodeLatency(probeCtx, id)
	if err != nil || delay == 0 {
		return -1
	}
	return int(delay)
}

func (i *instance) measureNodeLatency(ctx context.Context, id string) (uint16, error) {
	var out adapter.Outbound
	delay, err := i.measureOutbound(ctx, id, &out)
	tag := id
	if out != nil {
		tag = group.RealTag(out, N.NetworkTCP)
	}
	i.updateLatencyHistory(tag, delay, err)
	i.updateURLTestGroups(tag)
	return delay, err
}

func (i *instance) measureOutbound(ctx context.Context, id string, out *adapter.Outbound) (uint16, error) {
	if i.probeLatency != nil {
		return i.probeLatency(ctx, id)
	}
	if i.box == nil || i.box.Outbound() == nil {
		return 0, errors.New("outbound manager unavailable")
	}
	var loaded bool
	*out, loaded = i.box.Outbound().Outbound(id)
	if !loaded {
		return 0, errors.New("outbound not found")
	}
	return include.ProbeURLTest(ctx, i.resolvers, *out, latencyProbeURL)
}

func (i *instance) updateLatencyHistory(tag string, delay uint16, err error) {
	if i.history == nil || tag == "" {
		return
	}
	if err != nil || delay == 0 {
		i.history.DeleteURLTestHistory(tag)
		return
	}
	i.history.StoreURLTestHistory(tag, &adapter.URLTestHistory{Time: time.Now(), Delay: delay})
}

func (i *instance) updateURLTestGroups(realTag string) {
	if i.box == nil || i.box.Outbound() == nil || realTag == "" {
		return
	}
	manager := i.box.Outbound()
	for _, out := range manager.Outbounds() {
		urlGroup, ok := out.(adapter.URLTestGroup)
		if ok && outboundGroupContains(manager, urlGroup, realTag, map[string]bool{out.Tag(): true}) {
			urlGroup.PerformUpdateCheck()
		}
	}
}

func outboundGroupContains(manager adapter.OutboundManager, current adapter.OutboundGroup, tag string, visited map[string]bool) bool {
	for _, memberTag := range current.All() {
		if memberTag == tag {
			return true
		}
		member, ok := manager.Outbound(memberTag)
		if !ok {
			continue
		}
		if group.RealTag(member, N.NetworkTCP) == tag {
			return true
		}
		memberGroup, ok := member.(adapter.OutboundGroup)
		if ok && !visited[memberTag] {
			visited[memberTag] = true
			if outboundGroupContains(manager, memberGroup, tag, visited) {
				return true
			}
		}
	}
	return false
}

type rawConnection struct {
	ID       string `json:"id"`
	Metadata struct {
		Network         string `json:"network"`
		Host            string `json:"host"`
		DestinationIP   string `json:"destinationIP"`
		DestinationPort uint16 `json:"destinationPort"`
		ProcessPath     string `json:"processPath"`
		InboundName     string `json:"inboundName"`
		SourceInbound   string `json:"sourceInbound"`
		Type            string `json:"type"`
	} `json:"metadata"`
	Upload   int64        `json:"upload"`
	Download int64        `json:"download"`
	Start    time.Time    `json:"start"`
	Chains   []string     `json:"chains"`
	Rule     adapter.Rule `json:"-"`
}

func (h *Host) Connections(ctx context.Context) ([]telemetry.Connection, error) {
	i := h.active()
	if i == nil {
		return []telemetry.Connection{}, nil
	}
	payload, err := h.fetchRawConnections(ctx, i)
	if err != nil {
		return nil, err
	}
	if payload.active > 10000 {
		return nil, userError("连接数量超过显示限制")
	}
	return payload.projectedConnections(i.ruleLookup)
}

type connectionProjection struct {
	once       sync.Once
	jsonOnce   sync.Once
	items      []telemetry.Connection
	chainArena []string
	jsonBytes  []byte
	err        error
	jsonErr    error
}

func (payload *rawConnectionsPayload) projectedConnections(lookup map[adapter.Rule]compile.RuleMeta) ([]telemetry.Connection, error) {
	projection := payload.ensureProjection(lookup)
	if projection.err != nil {
		return nil, projection.err
	}
	result := slices.Clone(projection.items)
	chainArena := slices.Clone(projection.chainArena)
	chainIndex := 0
	for index := range result {
		chainLen := len(result[index].Chain)
		if chainLen == 0 {
			result[index].Chain = []string{}
			continue
		}
		result[index].Chain = chainArena[chainIndex : chainIndex+chainLen : chainIndex+chainLen]
		chainIndex += chainLen
	}
	return result, nil
}

func (payload *rawConnectionsPayload) ensureProjection(lookup map[adapter.Rule]compile.RuleMeta) *connectionProjection {
	projection := payload.projection
	projection.once.Do(func() {
		projection.items, projection.chainArena, projection.err = payload.mapConnections(lookup)
	})
	return projection
}

func (payload *rawConnectionsPayload) mapConnections(lookup map[adapter.Rule]compile.RuleMeta) ([]telemetry.Connection, []string, error) {
	chainCount := 0
	for _, connection := range payload.connections {
		if connection.metadata != nil && connection.metadata.OutboundType != C.TypeDNS {
			chainCount += len(connection.metadata.Chain)
		}
	}
	result := make([]telemetry.Connection, 0, payload.active)
	chainArena := make([]string, 0, chainCount)
	for _, connection := range payload.connections {
		if connection.metadata == nil || connection.metadata.OutboundType == C.TypeDNS {
			continue
		}
		chainStart := len(chainArena)
		chainArena = append(chainArena, connection.metadata.Chain...)
		item, err := mapRawConnectionWithChain(rawConnectionFromTracker(connection.metadata, connection.upload, connection.download), lookup, chainArena[chainStart:])
		if err != nil {
			return nil, nil, err
		}
		result = append(result, item)
	}
	return result, chainArena, nil
}

func mapRawConnection(c rawConnection, lookup map[adapter.Rule]compile.RuleMeta) (telemetry.Connection, error) {
	return mapRawConnectionWithChain(c, lookup, slices.Clone(c.Chains))
}

func mapRawConnectionWithChain(c rawConnection, lookup map[adapter.Rule]compile.RuleMeta, chain []string) (telemetry.Connection, error) {
	port := int(c.Metadata.DestinationPort)
	inbound := c.Metadata.InboundName
	if inbound == "" {
		inbound = c.Metadata.SourceInbound
	}
	ruleDetail := trackerRule(c.Rule)
	item := telemetry.Connection{
		ID: c.ID, ProcessPath: c.Metadata.ProcessPath, Host: c.Metadata.Host, Port: port,
		Network: c.Metadata.Network, Inbound: inbound, RuleName: ruleDetail, Action: "proxy",
		Chain: chain, Up: c.Upload, Down: c.Download, StartAt: c.Start.UnixMilli(),
	}
	if attr, ok := lookup[c.Rule]; ok {
		item.RuleID, item.RuleName, item.RuleDetail = attr.RuleID, attr.RuleName, ruleDetail
	}
	if item.ProcessPath != "" {
		item.Process = filepath.Base(item.ProcessPath)
	}
	if item.Host == "" {
		item.Host = c.Metadata.DestinationIP
	}
	if item.Chain == nil {
		item.Chain = []string{}
	}
	if len(c.Chains) > 0 {
		item.OutboundTag = c.Chains[0]
	}
	if item.OutboundTag == "__direct" || item.OutboundTag == "DIRECT" {
		item.Action = "direct"
	}
	if item.OutboundTag == "REJECT" || item.OutboundTag == "__block" {
		item.Action = "block"
	}
	return item, nil
}

func (h *Host) ConnectionsJSON(ctx context.Context) ([]byte, error) {
	i := h.active()
	if i == nil {
		return []byte("[]"), nil
	}
	payload, err := h.fetchRawConnections(ctx, i)
	if err != nil {
		return nil, err
	}
	if payload.active > 10000 {
		return nil, userError("连接数量超过显示限制")
	}
	projection := payload.ensureProjection(i.ruleLookup)
	if projection.err != nil {
		return nil, projection.err
	}
	projection.jsonOnce.Do(func() { projection.jsonBytes, projection.jsonErr = json.Marshal(projection.items) })
	if projection.jsonErr != nil {
		return nil, projection.jsonErr
	}
	return slices.Clone(projection.jsonBytes), nil
}

func (h *Host) CloseConnection(ctx context.Context, id string) error {
	if ctx.Err() != nil {
		return errCanceled
	}
	i := h.active()
	if i == nil {
		return errStopped
	}
	if i.traffic == nil {
		return errors.New("traffic manager unavailable")
	}
	var err error
	if id != "" {
		if !connectionID.MatchString(id) {
			return userError("连接标识无效")
		}
		parsed, parseErr := uuid.FromString(id)
		if parseErr != nil {
			return userError("杩炴帴鏍囪瘑鏃犳晥")
		}
		if connection := i.traffic.Connection(parsed); connection != nil {
			err = connection.Close()
		}
	} else {
		i.traffic.CloseAllConnections()
		if i.network != nil {
			i.network.ResetNetwork(ctx)
		}
	}
	if err == nil {
		h.mu.Lock()
		if h.current == i {
			h.invalidateConnectionsLocked()
		}
		h.mu.Unlock()
	}
	return err
}
