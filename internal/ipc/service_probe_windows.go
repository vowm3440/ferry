//go:build windows

package ipc

type serviceProbeKind uint8

const (
	probeUncertain serviceProbeKind = iota
	probeAbsent
	probeStopped
	probeMatched
	probeForeignGUI
	probeForeignBinary
)

type serviceProbe struct {
	kind  serviceProbeKind
	info  ServiceInfo
	paths InstallPaths
	auth  ClientAuth
}

func (r *Router) find() serviceProbe {
	if r.findService != nil {
		return r.findService()
	}
	info, err := QueryServiceStatus(ServiceName)
	return probeRegistration(info, err, ServicePaths, currentGUIFingerprint)
}

// Only a valid Ferry registration can prove that a different GUI owns it.
// Keep all incomplete evidence at the zero value, probeUncertain.
func probeRegistration(info ServiceInfo, queryErr error, paths func() (InstallPaths, error), fingerprint func() (string, string, bool)) serviceProbe {
	p := serviceProbe{info: info}
	if queryErr != nil || info.unconfirmed {
		return p
	}
	if !info.Installed {
		if info.knownAbsent {
			p.kind = probeAbsent
		}
		return p
	}
	var err error
	p.paths, err = paths()
	if err != nil {
		return p
	}
	if !ServiceBinaryMatches(info.BinaryPath, p.paths.ServiceCorePath) {
		p.kind = probeForeignBinary
		return p
	}
	p.auth, err = ReadClientAuth(p.paths.ClientAuthPath)
	if err != nil {
		return p
	}
	path, digest, ok := fingerprint()
	if !ok {
		return p
	}
	switch compareGUIAuth(p.auth, path, digest) {
	case guiDifferent:
		p.kind = probeForeignGUI
	case guiSame:
		if !info.Running {
			p.kind = probeStopped
		} else if info.PID != 0 {
			p.kind = probeMatched
		}
	}
	return p
}

// Only an explicit GUI mismatch warrants the repair prompt. A transient
// failure leaves the UI in the retry state without suggesting elevation.
func (p serviceProbe) inspect(dial func(uint32, InstallPaths, ClientAuth) (*Client, error)) (bool, error) {
	switch p.kind {
	case probeAbsent, probeStopped:
		return false, nil
	case probeForeignGUI:
		return true, nil
	case probeForeignBinary:
		return false, NewUserError("同名系统服务指向其他程序，无法管理")
	case probeMatched:
		client, err := dial(p.info.PID, p.paths, p.auth)
		if err == nil {
			client.Close()
			return false, nil
		}
	}
	return false, errUnconfirmedService
}
