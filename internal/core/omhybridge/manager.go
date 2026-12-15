package omhybridge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"

	"ferry/internal/core/auxbridge"
	"ferry/internal/spec"
)

// Process owns the full client batch. A partially started batch is never published.
type Process struct {
	children []*auxbridge.Process
	dir      *runDir
	once     sync.Once
	err      error
}

func Start(ctx context.Context, cfg spec.XrayBridgeConfig, nodes []spec.ParsedNode, serviceMode bool) (*Process, map[string]Endpoint, error) {
	if !cfg.Enabled || len(nodes) == 0 {
		return nil, nil, nil
	}
	if len(nodes) > maxClients {
		return nil, nil, errors.New("单次运行最多支持 16 个 oh-my-hysteria 桥接节点")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	binary, err := auxbridge.LockBinary(cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("oh-my-hysteria %w", err)
	}
	defer binary.Close()
	restricted, err := auxbridge.IsRestricted(serviceMode)
	if err != nil {
		return nil, nil, err
	}
	eps, byID, err := auxbridge.AllocateEndpoints(nodes)
	if err != nil {
		return nil, nil, err
	}
	dir, err := newRunDir(restricted)
	if err != nil {
		return nil, nil, err
	}
	p := &Process{dir: dir, children: make([]*auxbridge.Process, len(eps))}
	if err = p.prepare(ctx, nodes, eps); err == nil {
		err = p.launch(ctx, binary.FinalPath(), eps, serviceMode)
	}
	if err != nil {
		return nil, nil, errors.Join(err, p.Close())
	}
	return p, byID, nil
}

func (p *Process) prepare(ctx context.Context, nodes []spec.ParsedNode, eps []Endpoint) error {
	for i, node := range nodes {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := buildClientConfig(node.ID, node.Detour, node.Fields, eps[i])
		if err != nil {
			return err
		}
		if _, err = p.dir.write(i, data); err != nil {
			return err
		}
	}
	return nil
}

func (p *Process) launch(ctx context.Context, binary string, eps []Endpoint, serviceMode bool) error {
	batch, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	for i, ep := range eps {
		wg.Go(func() {
			if batch.Err() != nil {
				return
			}
			path := configPath(p.dir.path, i)
			child, err := auxbridge.Launch(binary, []string{"client", "-c", path, "-l", "error"}, nil, serviceMode)
			if err != nil {
				cancel(err)
				return
			}
			p.children[i] = child
			if err = child.WaitReady(batch, []Endpoint{ep}); err != nil {
				cancel(err)
				return
			}
			if err = os.Remove(path); err != nil {
				cancel(errCleanup)
				return
			}
			// Keep watching early arrivals while slower siblings are starting.
			go func() {
				select {
				case <-batch.Done():
				case <-child.Done():
					cancel(child.CheckRunning())
				}
			}()
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := context.Cause(batch); err != nil {
		return fmt.Errorf("oh-my-hysteria 启动失败：%w", err)
	}
	return nil
}

// BinaryPath is the shared pinned image used to start every client.
func (p *Process) BinaryPath() string { return p.children[0].BinaryPath() }

// PIDs returns the OS process IDs of the launched oh-my-hysteria children.
func (p *Process) PIDs() []int {
	if p == nil {
		return nil
	}
	pids := make([]int, 0, len(p.children))
	for _, child := range p.children {
		if pid := child.PID(); pid > 0 {
			pids = append(pids, pid)
		}
	}
	return pids
}

// Watch reports every client independently. A failed client does not silence
// other clients in the batch. The host cancels and joins this before Close.
func (p *Process) Watch(ctx context.Context, report func(detail string, exited bool)) {
	var wg sync.WaitGroup
	for _, child := range p.children {
		wg.Go(func() { child.Watch(ctx, report) })
	}
	wg.Wait()
}

// CheckRunning verifies the whole batch at handoff.
func (p *Process) CheckRunning() error {
	if len(p.children) == 0 {
		return errors.New("辅核尚未启动")
	}
	for _, child := range p.children {
		if err := child.CheckRunning(); err != nil {
			return err
		}
	}
	return nil
}

func (p *Process) Close() error {
	if p == nil {
		return nil
	}
	p.once.Do(func() { p.err = errors.Join(auxbridge.CloseAll(p.children), p.dir.close()) })
	return p.err
}
