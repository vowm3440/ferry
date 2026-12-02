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

type sandboxHandle struct {
	job windows.Handle
}

func configureSandboxCmd(cmd *exec.Cmd, binPath string, cfgJSON []byte) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED,
	}
	cmd.Stdin = bytes.NewReader(cfgJSON)
	cmd.Dir = filepath.Dir(binPath)
	env := []string{"XRAY_LOCATION_ASSET=" + filepath.Dir(binPath)}
	if sysRoot := os.Getenv("SystemRoot"); sysRoot != "" {
		env = append(env, "SystemRoot="+sysRoot)
	}
	cmd.Env = env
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
	ext.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS
	ext.BasicLimitInformation.ActiveProcessLimit = 1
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
	for {
		if te.OwnerProcessID == pid {
			if h, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, te.ThreadID); err == nil {
				_, _ = windows.ResumeThread(h)
				_ = windows.CloseHandle(h)
			}
		}
		if err := windows.Thread32Next(snap, &te); err != nil {
			break
		}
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
