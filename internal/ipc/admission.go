package ipc

import (
	"net/http"
	"time"
)

const requestConcurrencyLimit = 16
const requestQueueWait = 1500 * time.Millisecond

func acquireRequestSlot(slots chan struct{}, r *http.Request) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
	}
	timer := time.NewTimer(requestQueueWait)
	defer timer.Stop()
	select {
	case slots <- struct{}{}:
		return true
	case <-r.Context().Done():
		return false
	case <-timer.C:
		return false
	}
}
