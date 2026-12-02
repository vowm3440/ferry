//go:build !windows

package netmon

import "context"

func DetectVirtualAdapters() ([]VirtualAdapter, error) {
	return []VirtualAdapter{}, nil
}

func HasActiveTunAdapter() bool { return true }

func ListPhysicalLANInterfaces() ([]LANInterface, error) { return []LANInterface{}, nil }

func DiscoverDHCPIntranet() ([]DHCPIntranetInfo, error) { return []DHCPIntranetInfo{}, nil }

func CurrentFingerprint() NetworkFingerprint {
	return NetworkFingerprint{Subnets: []string{}, Gateways: []string{}, Hash: ComputeFingerprintHash("", nil, nil)}
}

func Monitor(ctx context.Context) <-chan Event {
	ch := make(chan Event)
	go func() {
		<-ctx.Done()
		close(ch)
	}()
	return ch
}
