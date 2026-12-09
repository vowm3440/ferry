//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"ferry/internal/ipc"
)

const serviceDiagnosticFlag = "--ferry-service-diagnostic-v1"

func runDiagnosticIfRequested(args []string) {
	if len(args) == 0 || args[0] != serviceDiagnosticFlag {
		return
	}
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "service diagnostic takes no additional arguments")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	result, err := ipc.ReadServiceDiagnostic(ctx)
	cancel()
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(result)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}
