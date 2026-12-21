//go:build !windows

package winapps

func ListRunning(string) ([]RunningApp, error) {
	return []RunningApp{}, nil
}
