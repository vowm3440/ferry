//go:build windows

package ipc

import (
	"context"
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const ServiceOutcomeUnknownExit = 3

var maintenancePhases = [...]string{"ready", "apply", "applied", "commit", "abort", "committed", "rolled-back"}

const (
	phaseReady = iota
	phaseApply
	phaseApplied
	phaseCommit
	phaseAbort
	phaseCommitted
	phaseRolledBack
)

// The GUI supplies only a random rendezvous identifier. The helper chooses
// all privileged paths itself. An abandoned request rolls back after timeout.
type MaintenanceSignals struct {
	events  [len(maintenancePhases)]windows.Handle
	process windows.Handle
}

func maintenanceEvents(id string, create bool) (*MaintenanceSignals, error) {
	if !hex64Pattern.MatchString(id) {
		return nil, errors.New("服务维护标识无效")
	}
	sid, err := CurrentUserSID()
	if err != nil {
		return nil, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;" + sid + ")")
	if err != nil {
		return nil, err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	m := &MaintenanceSignals{}
	for i, phase := range maintenancePhases {
		name, _ := windows.UTF16PtrFromString(`Local\Ferry.Maintenance.` + id + "." + phase)
		if create {
			m.events[i], err = windows.CreateEvent(&sa, 1, 0, name)
		} else {
			m.events[i], err = windows.OpenEvent(windows.EVENT_MODIFY_STATE|windows.SYNCHRONIZE, false, name)
		}
		if err != nil {
			m.Close()
			return nil, err
		}
	}
	return m, nil
}

func (m *MaintenanceSignals) Close() {
	for i, h := range m.events {
		if h != 0 {
			_ = windows.CloseHandle(h)
			m.events[i] = 0
		}
	}
	if m.process != 0 {
		_ = windows.CloseHandle(m.process)
		m.process = 0
	}
}

func BeginElevatedMaintenance(ctx context.Context, exe string, args []string) (ServiceTransaction, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id, err := GenerateServiceToken()
	if err != nil {
		return nil, err
	}
	m, err := maintenanceEvents(id, true)
	if err != nil {
		return nil, err
	}
	m.process, err = launchElevated(exe, append(args, "--maintenance-id", id))
	if err != nil {
		m.Close()
		return nil, err
	}
	if err := m.await(ctx, phaseReady); err != nil {
		return nil, errors.Join(err, m.Finish(false))
	}
	return m, nil
}

func (m *MaintenanceSignals) await(ctx context.Context, phase int) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		result, err := windows.WaitForMultipleObjects([]windows.Handle{m.process, m.events[phase]}, false, 100)
		if err != nil {
			return ErrServiceOutcomeUnknown
		}
		switch result {
		case windows.WAIT_OBJECT_0:
			if err := m.confirmExit(waitElevatedExit(m.process)); err != nil {
				return err
			}
			return errors.New("提权助手提前结束")
		case windows.WAIT_OBJECT_0 + 1:
			return nil
		case uint32(windows.WAIT_TIMEOUT):
		default:
			return ErrServiceOutcomeUnknown
		}
	}
	return ctx.Err()
}

func (m *MaintenanceSignals) Apply(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := windows.SetEvent(m.events[phaseApply]); err != nil {
		return err
	}
	return m.await(ctx, phaseApplied)
}

func (m *MaintenanceSignals) Finish(commit bool) error {
	defer m.Close()
	phase := phaseAbort
	if commit {
		phase = phaseCommit
	}
	if err := windows.SetEvent(m.events[phase]); err != nil {
		return ErrServiceOutcomeUnknown
	}
	err := m.confirmExit(waitElevatedExit(m.process))
	if !commit {
		if err == nil || errors.Is(err, ErrServiceOutcomeUnknown) {
			return ErrServiceOutcomeUnknown
		}
		return nil // The helper explicitly confirmed rollback.
	}
	return err
}

// A terminated process can have the same exit code as a handled failure.
// Publish the final state only after native compensation and cleanup return.
func (m *MaintenanceSignals) ReportOutcome(result error) error {
	if errors.Is(result, ErrServiceOutcomeUnknown) {
		return result
	}
	phase := phaseCommitted
	if result != nil {
		phase = phaseRolledBack
	}
	if err := windows.SetEvent(m.events[phase]); err != nil {
		return errors.Join(result, ErrServiceOutcomeUnknown)
	}
	return result
}

func (m *MaintenanceSignals) confirmExit(result error) error {
	if errors.Is(result, ErrServiceOutcomeUnknown) {
		return result
	}
	want, other := phaseCommitted, phaseRolledBack
	if result != nil {
		want, other = other, want
	}
	ok, err := windows.WaitForSingleObject(m.events[want], 0)
	contrary, checkErr := windows.WaitForSingleObject(m.events[other], 0)
	if err != nil || checkErr != nil || ok != windows.WAIT_OBJECT_0 || contrary != uint32(windows.WAIT_TIMEOUT) {
		return ErrServiceOutcomeUnknown
	}
	return result
}

func OpenMaintenanceSignals(id string) (*MaintenanceSignals, error) {
	return maintenanceEvents(id, false)
}
func (m *MaintenanceSignals) Prepared() error { return m.checkpoint(phaseReady, phaseApply) }
func (m *MaintenanceSignals) Applied() error  { return m.checkpoint(phaseApplied, phaseCommit) }

func (m *MaintenanceSignals) checkpoint(signal, wait int) error {
	if err := windows.SetEvent(m.events[signal]); err != nil {
		return err
	}
	result, err := windows.WaitForMultipleObjects([]windows.Handle{m.events[phaseAbort], m.events[wait]}, false, 90_000)
	if err != nil || result != windows.WAIT_OBJECT_0+1 {
		return errors.New("服务维护已取消或超时")
	}
	return nil
}
