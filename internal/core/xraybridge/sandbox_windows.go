//go:build windows

package xraybridge

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	advapi32DLL               = windows.NewLazySystemDLL("advapi32.dll")
	procCreateRestrictedToken = advapi32DLL.NewProc("CreateRestrictedToken")
)

const (
	tokenDisableMaxPrivilege = 0x1
	tokenLUAToken            = 0x4
	tokenWriteRestricted     = 0x8
	xrayProcessMemoryLimit   = 64 << 20
)

type tokenMandatoryLabel struct {
	Label windows.SIDAndAttributes
}

type sandboxHandle struct {
	job windows.Handle
}

type sandboxIdentityOps struct {
	system func() (bool, error)
	create func() (windows.Token, error)
	verify func(windows.Token) error
}

func configureSandboxCmd(cmd *exec.Cmd, binPath string, cfgJSON []byte, serviceMode bool) error {
	return configureWithIdentity(cmd, binPath, cfgJSON, serviceMode, sandboxIdentityOps{isSystemProcess, createLowIntegrityRestrictedToken, verifySandboxToken})
}

func configureWithIdentity(cmd *exec.Cmd, binPath string, cfgJSON []byte, serviceMode bool, ops sandboxIdentityOps) error {
	attr := &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED,
	}
	system, err := ops.system()
	if err != nil {
		return err
	}
	if serviceMode || system {
		token, err := ops.create()
		if err != nil {
			return err
		}
		if token == 0 {
			return errors.New("Xray 沙箱令牌无效")
		}
		if err := ops.verify(token); err != nil {
			token.Close()
			return err
		}
		attr.Token = syscall.Token(token)
	}
	cmd.SysProcAttr = attr
	cmd.Stdin = bytes.NewReader(cfgJSON)
	cmd.Dir = filepath.Dir(binPath)
	env := []string{
		"XRAY_LOCATION_ASSET=" + filepath.Dir(binPath),
		"GOMEMLIMIT=16MiB",
		"GOGC=30",
	}
	if sysRoot := os.Getenv("SystemRoot"); sysRoot != "" {
		env = append(env, "SystemRoot="+sysRoot)
	}
	cmd.Env = env
	return nil
}

func closeSandboxCmdToken(cmd *exec.Cmd) {
	if cmd != nil && cmd.SysProcAttr != nil && cmd.SysProcAttr.Token != 0 {
		_ = windows.Token(cmd.SysProcAttr.Token).Close()
		cmd.SysProcAttr.Token = 0
	}
}

func isSystemProcess() (bool, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return false, errors.New("无法确定 Xray 沙箱进程身份")
	}
	return user.User.Sid.IsWellKnown(windows.WinLocalSystemSid), nil
}

func verifySandboxToken(token windows.Token) error {
	restricted, err := token.IsRestricted()
	if err != nil || !restricted {
		return errors.New("Xray 沙箱令牌权限未受限")
	}
	var buf [256]byte
	var used uint32
	if err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, &buf[0], uint32(len(buf)), &used); err != nil || used < uint32(unsafe.Sizeof(windows.Tokenmandatorylabel{})) {
		return errors.New("无法验证 Xray 沙箱完整性级别")
	}
	label := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&buf[0]))
	if label.Label.Sid == nil || !label.Label.Sid.IsWellKnown(windows.WinLowLabelSid) {
		return errors.New("Xray 沙箱未处于低完整性级别")
	}
	return nil
}

func createLowIntegrityRestrictedToken() (windows.Token, error) {
	var baseTok windows.Token
	access := uint32(windows.TOKEN_DUPLICATE | windows.TOKEN_ADJUST_DEFAULT | windows.TOKEN_QUERY | windows.TOKEN_ASSIGN_PRIMARY)
	if err := windows.OpenProcessToken(windows.CurrentProcess(), access, &baseTok); err != nil {
		return 0, errors.New("无法打开当前进程令牌进行沙箱降权")
	}
	defer baseTok.Close()
	// Restrict writes to locations also writable by Restricted Code. Read and
	// execute access still use the child account and its mandatory Low label.
	rc, err := windows.CreateWellKnownSid(windows.WinRestrictedCodeSid)
	if err != nil {
		return 0, err
	}
	group := windows.SIDAndAttributes{Sid: rc}
	var restricted windows.Token
	r1, _, _ := procCreateRestrictedToken.Call(
		uintptr(baseTok),
		tokenDisableMaxPrivilege|tokenLUAToken|tokenWriteRestricted,
		0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&group)),
		uintptr(unsafe.Pointer(&restricted)),
	)
	if r1 == 0 || restricted == 0 {
		return 0, errors.New("无法创建受限 Xray 沙箱令牌")
	}
	lowSID, err := windows.StringToSid("S-1-16-4096")
	if err != nil {
		_ = restricted.Close()
		return 0, errors.New("无法构造低完整性安全标识")
	}
	tml := tokenMandatoryLabel{
		Label: windows.SIDAndAttributes{Sid: lowSID, Attributes: windows.SE_GROUP_INTEGRITY},
	}
	infoLen := uint32(unsafe.Sizeof(tml)) + uint32(lowSID.Len())
	if err := windows.SetTokenInformation(restricted, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&tml)), infoLen); err != nil {
		_ = restricted.Close()
		return 0, errors.New("无法降低 Xray 沙箱完整性级别")
	}
	return restricted, nil
}

// attachSandbox assigns the suspended child process to a restrictive Windows
// Job Object (auto-kill on close, ActiveProcessLimit=1 blocking child forks,
// UI isolation), then resumes the main thread.
func attachSandbox(pid int) (*sandboxHandle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, errors.New("无法创建 Xray 沙箱作业对象")
	}
	if err := applyJobLimits(job); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, errors.New("无法将 Xray 进程加入沙箱")
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.TerminateProcess(proc, 1)
		_ = windows.CloseHandle(job)
		return nil, errors.New("无法绑定 Xray 进程沙箱策略")
	}
	if err := resumeProcessThreads(uint32(pid)); err != nil {
		_ = windows.TerminateProcess(proc, 1)
		_ = windows.CloseHandle(job)
		return nil, err
	}
	return &sandboxHandle{job: job}, nil
}

func applyJobLimits(job windows.Handle) error {
	var ext windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	ext.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE |
		windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS |
		windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
	ext.BasicLimitInformation.ActiveProcessLimit = 1
	ext.ProcessMemoryLimit = xrayProcessMemoryLimit
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&ext)),
		uint32(unsafe.Sizeof(ext)),
	); err != nil {
		return errors.New("无法应用 Xray 进程限制策略")
	}
	ui := uint32(
		windows.JOB_OBJECT_UILIMIT_DESKTOP |
			windows.JOB_OBJECT_UILIMIT_DISPLAYSETTINGS |
			windows.JOB_OBJECT_UILIMIT_EXITWINDOWS |
			windows.JOB_OBJECT_UILIMIT_GLOBALATOMS |
			windows.JOB_OBJECT_UILIMIT_HANDLES |
			windows.JOB_OBJECT_UILIMIT_READCLIPBOARD |
			windows.JOB_OBJECT_UILIMIT_SYSTEMPARAMETERS |
			windows.JOB_OBJECT_UILIMIT_WRITECLIPBOARD,
	)
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectBasicUIRestrictions,
		uintptr(unsafe.Pointer(&ui)),
		uint32(unsafe.Sizeof(ui)),
	); err != nil {
		return errors.New("无法应用 Xray 界面隔离策略")
	}
	return nil
}

func resumeProcessThreads(pid uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return errors.New("无法恢复 Xray 沙箱主线程")
	}
	defer windows.CloseHandle(snap)
	var te windows.ThreadEntry32
	te.Size = uint32(unsafe.Sizeof(te))
	if err := windows.Thread32First(snap, &te); err != nil {
		return errors.New("无法枚举 Xray 沙箱线程")
	}
	resumed := false
	for {
		if te.OwnerProcessID == pid {
			h, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, te.ThreadID)
			if err != nil {
				return errors.New("无法打开 Xray 沙箱线程")
			}
			previous, err := windows.ResumeThread(h)
			_ = windows.CloseHandle(h)
			if err != nil || previous != 1 {
				return errors.New("无法恢复 Xray 沙箱主线程")
			}
			resumed = true
		}
		err := windows.Thread32Next(snap, &te)
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			break
		}
		if err != nil {
			return errors.New("无法枚举 Xray 沙箱线程")
		}
	}
	if !resumed {
		return errors.New("未找到 Xray 沙箱主线程")
	}
	return nil
}

func (s *sandboxHandle) close() {
	if s != nil && s.job != 0 {
		_ = windows.TerminateJobObject(s.job, 0)
		_ = windows.CloseHandle(s.job)
		s.job = 0
	}
}
