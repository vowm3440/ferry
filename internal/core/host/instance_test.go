package host

import (
	"errors"
	"testing"
)

func TestSEC5ControllerPortRetryRetriesOnlyOnControllerBindCollision(t *testing.T) {
	attempts := 0
	inst, err := startWithControllerRetry(3, func() (*instance, string, error) {
		attempts++
		if attempts == 1 {
			return nil, "127.0.0.1:45678", errors.New("listen tcp 127.0.0.1:45678: bind: Only one usage of each socket address")
		}
		return &instance{address: "127.0.0.1:45679"}, "127.0.0.1:45679", nil
	})
	if err != nil || inst == nil || attempts != 2 || inst.address != "127.0.0.1:45679" {
		t.Fatalf("expected single retry on controller port collision: attempts=%d inst=%+v err=%v", attempts, inst, err)
	}

	// User inbound port conflict must NOT be retried.
	attempts = 0
	_, err = startWithControllerRetry(3, func() (*instance, string, error) {
		attempts++
		return nil, "127.0.0.1:45680", errors.New("listen tcp 127.0.0.1:7890: bind: address already in use")
	})
	if err == nil || attempts != 1 {
		t.Fatalf("expected no retry for non-controller port conflict: attempts=%d err=%v", attempts, err)
	}
}
