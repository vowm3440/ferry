package main

import (
	"fmt"
	"os"

	"ferry/internal/core/rulesets"
)

func main() {
	if len(os.Args) != 3 {
		fail("usage: compile-adlist <input.txt> <output.srs>")
	}
	content, err := os.ReadFile(os.Args[1])
	if err != nil {
		fail(err.Error())
	}
	preview, compiled, err := rulesets.CompileAdList(content)
	if err != nil {
		fail(err.Error())
	}
	if err = os.WriteFile(os.Args[2], compiled, 0600); err != nil {
		fail(err.Error())
	}
	fmt.Printf("blocks=%d allows=%d ignored=%d rejected=%d bytes=%d\n", preview.BlockImported, preview.AllowImported, preview.Ignored, preview.Rejected, len(compiled))
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
