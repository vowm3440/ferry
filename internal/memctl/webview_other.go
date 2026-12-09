//go:build !windows

package memctl

type noWebViewProcesses struct{}

func (noWebViewProcesses) tree() (ProcessEntry, []ProcessEntry) { return ProcessEntry{}, nil }
func (noWebViewProcesses) open(uint32, bool) webViewProcess     { return nil }
func NewWebViewTree() *webViewTree                              { return &webViewTree{os: noWebViewProcesses{}} }
