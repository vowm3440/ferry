package host

import (
	"errors"
	"reflect"
	"testing"
)

func TestCloseRuntimeOrdersConnectionsCoreAndTunDNSFlush(t *testing.T) {
	for _, test := range []struct {
		name string
		tun  bool
		core error
		want []string
	}{
		{name: "proxy", want: []string{"connections", "core"}},
		{name: "tun", tun: true, want: []string{"connections", "core", "dns"}},
		{name: "failed core", tun: true, core: errors.New("core close failed"), want: []string{"connections", "core"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls []string
			err := closeRuntime(func() error {
				calls = append(calls, "connections")
				return nil
			}, func() error {
				calls = append(calls, "core")
				return test.core
			}, test.tun, func() { calls = append(calls, "dns") })
			if !reflect.DeepEqual(calls, test.want) || !errors.Is(err, test.core) {
				t.Fatalf("calls=%v want=%v err=%v", calls, test.want, err)
			}
		})
	}
}
