package sysproxy

import "errors"

// SuspendOwned returns a rollback action only for the exact proxy Ferry owns.
// Unlike an installation handoff, this short transaction needs no persistent
// resume marker. A crash leaves the user's original settings in place.
func (m *Manager) SuspendOwned() (func() error, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.state.Active {
		return nil, nil
	}
	current, err := m.registry.Read()
	if err != nil || current != m.state.Applied {
		return nil, err
	}
	active := m.state
	if err = m.disable(false); err != nil {
		observed, readErr := m.registry.Read()
		if readErr == nil {
			restored := restoreOwned(observed, record{Applied: active.Original, Original: active.Applied})
			if restored != observed {
				readErr = m.registry.Write(restored)
			}
		}
		return nil, errors.Join(err, readErr)
	}
	m.intent++
	intent, paused := m.intent, m.state
	return func() error { return m.resumeOwned(active, paused, intent) }, nil
}

func (m *Manager) resumeOwned(active, paused record, intent uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.intent != intent || m.state != paused {
		return nil
	}
	current, err := m.registry.Read()
	if err != nil || current != active.Original {
		return err
	}
	if err = m.save(active); err != nil {
		return err
	}
	if err = m.registry.Write(active.Applied); err != nil {
		return errors.Join(err, m.registry.Write(current), m.save(paused))
	}
	m.state = active
	return nil
}
