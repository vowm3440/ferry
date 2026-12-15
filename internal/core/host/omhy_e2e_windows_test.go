//go:build windows && with_quic && with_clash_api && with_utls

package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"ferry/internal/ipc"
	"ferry/internal/spec"
	"ferry/internal/xraypin"
	"golang.org/x/sys/windows"
	"gopkg.in/yaml.v3"
)

var (
	psapiDLL                  = windows.NewLazySystemDLL("psapi.dll")
	procGetProcessMemoryInfo  = psapiDLL.NewProc("GetProcessMemoryInfo")
)

type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func locateOMHYBinary(t *testing.T) (string, string) {
	t.Helper()
	candidates := []string{os.Getenv("FERRY_TEST_OMHY")}
	if candidates[0] == "" {
		candidates = []string{
			filepath.Join("..", "..", "..", "bin", "oh-my-hysteria.exe"),
			filepath.Join("..", "..", "..", "..", "bin", "oh-my-hysteria.exe"),
		}
	}
	var found string
	for _, c := range candidates {
		if c == "" {
			continue
		}
		abs, err := filepath.Abs(c)
		if err != nil {
			continue
		}
		if st, err := os.Stat(abs); err == nil && !st.IsDir() {
			found = abs
			break
		}
	}
	if found == "" {
		if os.Getenv("FERRY_REQUIRE_REAL_E2E") == "1" {
			t.Fatalf("oh-my-hysteria.exe not found (FERRY_REQUIRE_REAL_E2E=1)")
		}
		t.Skip("oh-my-hysteria.exe not present; skipping real OMHY E2E test")
	}
	info, err := xraypin.InspectBinary(found)
	if err != nil {
		t.Fatalf("InspectBinary(%s): %v", found, err)
	}
	return info.Path, info.SHA256
}

func isolateOMHYTemp(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	for _, k := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(k, base)
	}
	return base
}

func startOMHYServer(t *testing.T, bin string, cert e2eCert, password string, obfs map[string]any) *net.UDPAddr {
	t.Helper()
	port := e2eFreeUDPPort(t)
	cfg := map[string]any{
		"listen": net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
		"tls":    map[string]any{"cert": cert.certPath, "key": cert.keyPath},
		"auth":   map[string]any{"type": "password", "password": password},
		"obfs":   obfs,
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "omhy-server.yaml")
	if err := os.WriteFile(cfgPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return launchOMHYServerCmd(t, bin, cfgPath, port)
}

func launchOMHYServerCmd(t *testing.T, bin, cfgPath string, port int) *net.UDPAddr {
	t.Helper()
	var logs syncBuffer
	cmd := exec.Command(bin, "server", "-c", cfgPath)
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start oh-my-hysteria server: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-done
		if t.Failed() {
			t.Logf("oh-my-hysteria server logs:\n%s", logs.String())
		}
	})
	waitOMHYServerReady(t, done, &logs)
	return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
}

func waitOMHYServerReady(t *testing.T, done <-chan error, logs *syncBuffer) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	minReady := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("oh-my-hysteria server exited early (%v):\n%s", err, logs.String())
		default:
		}
		out := strings.ToLower(logs.String())
		if strings.Contains(out, "server up and running") || strings.Contains(out, "listening") {
			return
		}
		if time.Now().After(minReady) {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func queryProcessMemory(pid int) (processMemoryCounters, error) {
	access := uint32(windows.PROCESS_QUERY_INFORMATION | windows.PROCESS_VM_READ)
	h, err := windows.OpenProcess(access, false, uint32(pid))
	if err != nil {
		h, err = windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			return processMemoryCounters{}, err
		}
	}
	defer windows.CloseHandle(h)
	var mem processMemoryCounters
	mem.CB = uint32(unsafe.Sizeof(mem))
	r1, _, callErr := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mem)), uintptr(mem.CB))
	if r1 == 0 {
		return processMemoryCounters{}, callErr
	}
	return mem, nil
}

func assertLowIntegrityRestrictedChild(t *testing.T, pid int) {
	t.Helper()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatalf("OpenProcess(%d) for token check: %v", pid, err)
	}
	defer windows.CloseHandle(h)
	var tok windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok); err != nil {
		t.Fatalf("OpenProcessToken(%d): %v", pid, err)
	}
	defer tok.Close()
	restricted, err := tok.IsRestricted()
	if err != nil || !restricted {
		t.Fatalf("expected restricted token on child PID %d: restricted=%v err=%v", pid, restricted, err)
	}
	var buf [32]uintptr // pointer-aligned for TOKEN_MANDATORY_LABEL
	var used uint32
	if err := windows.GetTokenInformation(tok, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&buf[0])), uint32(unsafe.Sizeof(buf)), &used); err != nil {
		t.Fatalf("GetTokenInformation(TokenIntegrityLevel): %v", err)
	}
	label := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&buf[0]))
	if label.Label.Sid == nil || !label.Label.Sid.IsWellKnown(windows.WinLowLabelSid) {
		t.Fatalf("child PID %d is not running at Low Integrity level", pid)
	}
}

func assertOMHYMemoryAndCleanup(t *testing.T, h *Host, tempBase string, expectRestricted bool) {
	t.Helper()
	if h.current == nil || h.current.omhyBridge == nil {
		t.Fatal("missing running omhyBridge")
	}
	pids := h.current.omhyBridge.PIDs()
	if len(pids) != 1 {
		t.Fatalf("expected 1 running oh-my-hysteria child PID, got %v", pids)
	}
	pid := pids[0]
	if expectRestricted {
		assertLowIntegrityRestrictedChild(t, pid)
	}
	syncHandle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatalf("OpenProcess(SYNCHRONIZE, %d): %v", pid, err)
	}
	defer windows.CloseHandle(syncHandle)
	mem, err := queryProcessMemory(pid)
	if err != nil {
		t.Fatalf("GetProcessMemoryInfo(%d): %v", pid, err)
	}
	const mib = 1024.0 * 1024.0
	t.Logf("oh-my-hysteria.exe (pid=%d, restricted=%v): WorkingSet=%.2f MiB, PeakWorkingSet=%.2f MiB, Pagefile=%.2f MiB, PeakPagefile=%.2f MiB",
		pid, expectRestricted, float64(mem.WorkingSetSize)/mib, float64(mem.PeakWorkingSetSize)/mib,
		float64(mem.PagefileUsage)/mib, float64(mem.PeakPagefileUsage)/mib)
	if mem.PeakPagefileUsage >= 256<<20 {
		t.Fatalf("PeakPagefileUsage %d bytes exceeds 256 MiB limit", mem.PeakPagefileUsage)
	}
	if err := h.Stop(t.Context()); err != nil {
		t.Fatalf("host.Stop failed: %v", err)
	}
	state, err := windows.WaitForSingleObject(syncHandle, 3000)
	if err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatalf("oh-my-hysteria.exe child PID %d leaked after Stop: state=%v err=%v", pid, state, err)
	}
	checkHostTempClean(t, tempBase)
}

func TestOMHYRealE2E(t *testing.T) {
	bin, sha := locateOMHYBinary(t)
	cert := generateE2ECert(t)
	tcpSrv, tcpHits := startTCPEchoServer(t)
	udpAddr, udpHits := startUDPEchoServer(t)
	bridgeCfg := spec.XrayBridgeConfig{Enabled: true, BinaryPath: bin, SHA256: sha}

	t.Run("Scenario1_PrestoPinSHA256", func(t *testing.T) {
		runOMHYPrestoScenario(t, bin, bridgeCfg, cert, tcpSrv.URL, tcpHits, udpAddr, udpHits)
	})
	t.Run("Scenario2_SalamanderPortHopping", func(t *testing.T) {
		runOMHYSalamanderHopScenario(t, bin, bridgeCfg, cert, tcpSrv.URL, tcpHits, udpAddr, udpHits)
	})
	t.Run("Scenario3_BundledCoreIPCAutoActivation", func(t *testing.T) {
		runOMHYBundledCoreIPCScenario(t, bin, cert, tcpSrv.URL, tcpHits, udpAddr, udpHits)
	})
}

func runOMHYPrestoScenario(t *testing.T, bin string, bridgeCfg spec.XrayBridgeConfig, cert e2eCert, originURL string, tcpHits *atomic.Int64, udpAddr *net.UDPAddr, udpHits *atomic.Int64) {
	const prestoPW = "presto-test-secret-password-at-least-43-bytes!"
	obfs := map[string]any{"type": "presto", "presto": map[string]any{"password": prestoPW}}
	srvAddr := startOMHYServer(t, bin, cert, "omhy-test-password", obfs)
	link := fmt.Sprintf(
		"hy2://omhy-test-password@127.0.0.1:%d?obfs=presto&obfs-password=%s&sni=127.0.0.1&insecure=1&pinSHA256=%s",
		srvAddr.Port, prestoPW, cert.pinSHA256,
	)
	node := importSingleNode(t, link)

	t.Run("UserMode", func(t *testing.T) {
		runOMHYPrestoMode(t, node, bridgeCfg, false, originURL, tcpHits, udpAddr, udpHits)
	})
	t.Run("ServiceSandboxMode", func(t *testing.T) {
		runOMHYPrestoMode(t, node, bridgeCfg, true, originURL, tcpHits, udpAddr, udpHits)
	})
}

func runOMHYPrestoMode(t *testing.T, node spec.Node, bridgeCfg spec.XrayBridgeConfig, serviceMode bool, originURL string, tcpHits *atomic.Int64, udpAddr *net.UDPAddr, udpHits *atomic.Int64) {
	tempBase := isolateOMHYTemp(t)
	h, mixedPort := startFerryHost(t, node, bridgeCfg, serviceMode)
	beforeTCP, beforeUDP := tcpHits.Load(), udpHits.Load()
	assertHTTPProxyEcho(t, mixedPort, originURL, "/omhy-presto")
	assertSOCKS5UDPEcho(t, mixedPort, udpAddr, "omhy-presto-udp")
	assertEchoAndSnapshot(t, h, tcpHits.Load()-beforeTCP, udpHits.Load()-beforeUDP)
	assertOMHYMemoryAndCleanup(t, h, tempBase, serviceMode)
}

func runOMHYSalamanderHopScenario(t *testing.T, bin string, bridgeCfg spec.XrayBridgeConfig, cert e2eCert, originURL string, tcpHits *atomic.Int64, udpAddr *net.UDPAddr, udpHits *atomic.Int64) {
	obfs := map[string]any{"type": "salamander", "salamander": map[string]any{"password": "salamander-test-pw"}}
	srvAddr := startOMHYServer(t, bin, cert, "omhy-test-password", obfs)
	fwd := startUDPHopForwarder(t, srvAddr, 6)
	link := fmt.Sprintf(
		"hy2://omhy-test-password@127.0.0.1:%d?mport=%s&obfs=salamander&obfs-password=salamander-test-pw&hop-interval=5s&sni=127.0.0.1&insecure=1&pinSHA256=%s",
		fwd.basePort, fwd.RangeString(), cert.pinSHA256,
	)
	node := importSingleNode(t, link)
	tempBase := isolateOMHYTemp(t)
	h, mixedPort := startFerryHost(t, node, bridgeCfg, false)

	beforeTCP, beforeUDP := tcpHits.Load(), udpHits.Load()
	assertHTTPProxyEcho(t, mixedPort, originURL, "/omhy-hop-init")
	assertSOCKS5UDPEcho(t, mixedPort, udpAddr, "omhy-hop-init")
	assertLivePortHopping(t, fwd, mixedPort, originURL, udpAddr)
	assertEchoAndSnapshot(t, h, tcpHits.Load()-beforeTCP, udpHits.Load()-beforeUDP)
	assertOMHYMemoryAndCleanup(t, h, tempBase, false)
}

func locateCoreBinary(t *testing.T) string {
	t.Helper()
	candidates := []string{os.Getenv("FERRY_TEST_CORE")}
	if candidates[0] == "" {
		candidates = []string{
			filepath.Join("..", "..", "..", "bin", "ferry-core.exe"),
			filepath.Join("..", "..", "..", "..", "bin", "ferry-core.exe"),
		}
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		abs, err := filepath.Abs(c)
		if err == nil {
			if st, err := os.Stat(abs); err == nil && !st.IsDir() {
				return abs
			}
		}
	}
	if os.Getenv("FERRY_REQUIRE_REAL_E2E") == "1" {
		t.Fatal("ferry-core.exe not found (FERRY_REQUIRE_REAL_E2E=1)")
	}
	t.Skip("ferry-core.exe not present; skipping bundled core IPC E2E test")
	return ""
}

func copyBinaryFile(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("open %s: %v", src, err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatalf("create %s: %v", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatalf("copy %s -> %s: %v", src, dst, err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("close %s: %v", dst, err)
	}
}

func runOMHYBundledCoreIPCScenario(t *testing.T, omhyBin string, cert e2eCert, originURL string, tcpHits *atomic.Int64, udpAddr *net.UDPAddr, udpHits *atomic.Int64) {
	coreSrc := locateCoreBinary(t)
	stageDir := t.TempDir()
	coreDst := filepath.Join(stageDir, "ferry-core.exe")
	omhyDst := filepath.Join(stageDir, xraypin.BundledOMHYFilename)
	copyBinaryFile(t, coreSrc, coreDst)
	copyBinaryFile(t, omhyBin, omhyDst)
	tempBase := isolateOMHYTemp(t)

	const prestoPW = "presto-test-secret-password-at-least-43-bytes!"
	obfs := map[string]any{"type": "presto", "presto": map[string]any{"password": prestoPW}}
	srvAddr := startOMHYServer(t, omhyBin, cert, "omhy-test-password", obfs)
	link := fmt.Sprintf("hy2://omhy-test-password@127.0.0.1:%d?obfs=presto&obfs-password=%s&sni=127.0.0.1&insecure=1&pinSHA256=%s", srvAddr.Port, prestoPW, cert.pinSHA256)
	s := spec.Default()
	s.Mode = "global"
	s.Inbound.MixedPort = e2eMixedPort(t)
	s.Nodes = []spec.Node{importSingleNode(t, link)}
	// Zero-config OMHYBridge: ferry-core.exe must auto-discover and SHA-256 verify sibling oh-my-hysteria.exe.
	s.OMHYBridge = spec.XrayBridgeConfig{}
	rawSpec, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	proc := ipc.NewProcess(coreDst, t.TempDir())
	t.Cleanup(func() { _ = proc.Close() })
	if err := proc.Start(t.Context(), rawSpec); err != nil {
		t.Fatalf("bundled ferry-core.exe Start failed with zero-config OMHYBridge: %v", err)
	}
	beforeTCP, beforeUDP := tcpHits.Load(), udpHits.Load()
	assertHTTPProxyEcho(t, s.Inbound.MixedPort, originURL, "/bundled-omhy-ipc")
	assertSOCKS5UDPEcho(t, s.Inbound.MixedPort, udpAddr, "bundled-omhy-ipc-udp")
	if tcpHits.Load()-beforeTCP < 1 || udpHits.Load()-beforeUDP < 1 {
		t.Fatalf("expected >=1 TCP & UDP echo via bundled ferry-core.exe IPC, got tcp=%d udp=%d", tcpHits.Load()-beforeTCP, udpHits.Load()-beforeUDP)
	}
	if err := proc.Stop(t.Context()); err != nil {
		t.Fatalf("bundled ferry-core.exe Stop failed: %v", err)
	}
	if err := proc.Close(); err != nil {
		t.Fatalf("bundled ferry-core.exe Close failed: %v", err)
	}
	checkHostTempClean(t, tempBase)
}
