package host

import (
	"context"

	"github.com/sagernet/sing-box/adapter"
)

// CurrentSelections reads the direct member of every running manual selector.
// Holding the operation slot keeps the box alive until the read finishes.
func (h *Host) CurrentSelections(ctx context.Context) (map[string]string, error) {
	var selected map[string]string
	err := h.operate(ctx, func() error {
		running := h.active()
		if running == nil || running.box == nil {
			return errStopped
		}
		selected = make(map[string]string, len(running.groups))
		for id, members := range running.groups {
			out, _ := running.box.Outbound().Outbound(id)
			group, ok := out.(adapter.OutboundGroup)
			if !ok {
				return userError("无法读取运行中的手动选择分组")
			}
			member := group.Selected("tcp")
			if member == nil || !members[member.Tag()] {
				return userError("无法确认手动选择分组的当前节点")
			}
			selected[id] = member.Tag()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return selected, nil
}
