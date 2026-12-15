package host

import (
	"errors"
	"net"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestExitProbeWindowsOversizeUDP(t *testing.T) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// One byte over the maximum IPv4 UDP payload, addressed to our own socket.
	_, err = conn.WriteToUDP(make([]byte, 65508), conn.LocalAddr().(*net.UDPAddr))
	if !errors.Is(err, windows.WSAEMSGSIZE) {
		t.Fatalf("unexpected Winsock result: %v", err)
	}
	if got := exitFailureReason(err); !strings.Contains(got, "MTU") {
		t.Errorf("missing MTU diagnostic: %q", got)
	}
	if got := exitFailureReason(windows.WSAECONNREFUSED); !strings.Contains(got, "连接被拒绝") {
		t.Errorf("refused: %q", got)
	}
}
