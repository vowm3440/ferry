//go:build windows

package netmon

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modUser32                   = windows.NewLazySystemDLL("user32.dll")
	procRegisterClassExW        = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW         = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow           = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW          = modUser32.NewProc("DefWindowProcW")
	procGetMessageW             = modUser32.NewProc("GetMessageW")
	procDispatchMessageW        = modUser32.NewProc("DispatchMessageW")
	procPostMessageW            = modUser32.NewProc("PostMessageW")
	procPostQuitMessage         = modUser32.NewProc("PostQuitMessage")
	procRegisterSuspendResume   = modUser32.NewProc("RegisterSuspendResumeNotification")
	procUnregisterSuspendResume = modUser32.NewProc("UnregisterSuspendResumeNotification")
	procNotifyIfaceChange       = modIphlpAPI.NewProc("NotifyIpInterfaceChange")
	procNotifyRouteChange2      = modIphlpAPI.NewProc("NotifyRouteChange2")
	procCancelMibNotify2        = modIphlpAPI.NewProc("CancelMibChangeNotify2")
	procConvertLuidToAlias      = modIphlpAPI.NewProc("ConvertInterfaceLuidToAlias")
	modKernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGetModuleHandleW        = modKernel32.NewProc("GetModuleHandleW")
	procRtlMoveMemory           = modKernel32.NewProc("RtlMoveMemory")
)

const (
	wmClose                  = 0x0010
	wmPowerBroadcast         = 0x0218
	pbtApmResumeSuspend      = 0x0007
	pbtApmResumeAutomatic    = 0x0012
	wsExToolWindow           = 0x00000080
	deviceNotifyWindowHandle = 0
	// MIB_IPINTERFACE_ROW: Family (uint16) + 6 bytes padding -> InterfaceLuid at offset 8.
	mibIPInterfaceLuidOffset = 8
	// MIB_IPFORWARD_ROW2: InterfaceLuid is the first field at offset 0.
	mibIPForwardLuidOffset = 0
)

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type winMsg struct {
	Hwnd    windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

var (
	powerEmitMu sync.RWMutex
	powerSink   = map[windows.Handle]chan Event{}
	powerClass  sync.Once
	powerWndCb  uintptr

	ipSinkMu     sync.RWMutex
	ipSinks      = map[uintptr]chan Event{}
	ipNextToken  atomic.Uintptr
	ipNotifyOnce sync.Once
	ipIfaceCb    uintptr
	ipRouteCb    uintptr

	tunLuidMu    sync.RWMutex
	ferryTunLuid = map[uint64]struct{}{}
)

// Monitor starts Windows power-resume and IP interface/route change listeners.
func Monitor(ctx context.Context) <-chan Event {
	ch := make(chan Event, 32)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); watchIPChanges(ctx, ch) }()
	go func() { defer wg.Done(); watchPowerBroadcast(ctx, ch) }()
	go func() {
		wg.Wait()
		close(ch)
	}()
	return ch
}

func emitEvent(ch chan Event, reason string) {
	select {
	case ch <- Event{Reason: reason, At: time.Now()}:
	default:
	}
}

func ensureIPCallbacks() (uintptr, uintptr) {
	ipNotifyOnce.Do(func() {
		ipIfaceCb = syscall.NewCallback(ipInterfaceCallback)
		ipRouteCb = syscall.NewCallback(ipRouteCallback)
	})
	return ipIfaceCb, ipRouteCb
}

func ipInterfaceCallback(callerCtx, row, _ uintptr) uintptr {
	if isFerryTunRow(row, mibIPInterfaceLuidOffset) {
		return 0
	}
	dispatchIPEvent(callerCtx, ReasonInterfaceChange)
	return 0
}

func ipRouteCallback(callerCtx, row, _ uintptr) uintptr {
	if isFerryTunRow(row, mibIPForwardLuidOffset) {
		return 0
	}
	dispatchIPEvent(callerCtx, ReasonRouteChange)
	return 0
}

func dispatchIPEvent(token uintptr, reason string) {
	ipSinkMu.RLock()
	ch := ipSinks[token]
	ipSinkMu.RUnlock()
	if ch != nil {
		emitEvent(ch, reason)
	}
}

func readRowLuid(row, luidOffset uintptr) uint64 {
	var luid uint64
	if row == 0 {
		return 0
	}
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&luid)), row+luidOffset, unsafe.Sizeof(luid))
	return luid
}

func isFerryTunRow(row, luidOffset uintptr) bool {
	if row == 0 {
		return false
	}
	luid := readRowLuid(row, luidOffset)
	var buf [257]uint16
	r1, _, _ := procConvertLuidToAlias.Call(row+luidOffset, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r1 != 0 {
		if luid == 0 {
			return false
		}
		tunLuidMu.RLock()
		_, cached := ferryTunLuid[luid]
		tunLuidMu.RUnlock()
		return cached
	}
	matched := strings.Contains(strings.ToLower(windows.UTF16ToString(buf[:])), "ferrytun")
	if luid != 0 {
		tunLuidMu.Lock()
		if matched {
			ferryTunLuid[luid] = struct{}{}
		} else {
			delete(ferryTunLuid, luid)
		}
		tunLuidMu.Unlock()
	}
	return matched
}

func watchIPChanges(ctx context.Context, ch chan Event) {
	ifaceCb, routeCb := ensureIPCallbacks()
	token := ipNextToken.Add(1)
	ipSinkMu.Lock()
	ipSinks[token] = ch
	ipSinkMu.Unlock()
	defer func() {
		ipSinkMu.Lock()
		delete(ipSinks, token)
		ipSinkMu.Unlock()
	}()
	var hIface, hRoute windows.Handle
	if r1, _, _ := procNotifyIfaceChange.Call(0, ifaceCb, token, 0, uintptr(unsafe.Pointer(&hIface))); r1 != 0 {
		hIface = 0
	}
	if r2, _, _ := procNotifyRouteChange2.Call(0, routeCb, token, 0, uintptr(unsafe.Pointer(&hRoute))); r2 != 0 {
		hRoute = 0
	}
	<-ctx.Done()
	if hIface != 0 {
		procCancelMibNotify2.Call(uintptr(hIface))
	}
	if hRoute != 0 {
		procCancelMibNotify2.Call(uintptr(hRoute))
	}
}

func watchPowerBroadcast(ctx context.Context, ch chan Event) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hwnd := createPowerWindow()
	if hwnd == 0 {
		<-ctx.Done()
		return
	}
	powerEmitMu.Lock()
	powerSink[hwnd] = ch
	powerEmitMu.Unlock()
	regHandle := registerPowerNotify(hwnd)
	defer func() {
		unregisterPowerNotify(regHandle)
		powerEmitMu.Lock()
		delete(powerSink, hwnd)
		powerEmitMu.Unlock()
		procDestroyWindow.Call(uintptr(hwnd))
	}()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			procPostMessageW.Call(uintptr(hwnd), wmClose, 0, 0)
		case <-done:
		}
	}()
	runPowerMessageLoop()
}

func registerPowerNotify(hwnd windows.Handle) uintptr {
	if procRegisterSuspendResume.Find() != nil {
		return 0
	}
	h, _, _ := procRegisterSuspendResume.Call(uintptr(hwnd), deviceNotifyWindowHandle)
	return h
}

func unregisterPowerNotify(handle uintptr) {
	if handle != 0 && procUnregisterSuspendResume.Find() == nil {
		procUnregisterSuspendResume.Call(handle)
	}
}

func runPowerMessageLoop() {
	var msg winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			return
		}
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func createPowerWindow() windows.Handle {
	className, _ := windows.UTF16PtrFromString("FerryPowerMonitorWnd")
	hInst, _, _ := procGetModuleHandleW.Call(0)
	powerClass.Do(func() {
		powerWndCb = syscall.NewCallback(powerWindowProc)
		wc := wndClassExW{
			Size:      uint32(unsafe.Sizeof(wndClassExW{})),
			WndProc:   powerWndCb,
			Instance:  windows.Handle(hInst),
			ClassName: className,
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})
	// Hidden top-level tool window (parent=0, not WS_VISIBLE) receives both legacy S3
	// WM_POWERBROADCAST messages and RegisterSuspendResumeNotification S0ix notifications.
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExToolWindow, uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	return windows.Handle(hwnd)
}

func powerWindowProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	if msg == wmClose {
		procPostQuitMessage.Call(0)
		return 0
	}
	if msg == wmPowerBroadcast && (wParam == pbtApmResumeAutomatic || wParam == pbtApmResumeSuspend) {
		powerEmitMu.RLock()
		ch := powerSink[windows.Handle(hwnd)]
		powerEmitMu.RUnlock()
		if ch != nil {
			emitEvent(ch, ReasonPowerResume)
		}
		return 1
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}
