package main

import (
	"fmt"
	"os"

	"github.com/schuettc/timewalk-cli/internal/cmd"
)

func main() {
	if err := cmd.Run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "timewalk:", err)
		os.Exit(1)
	}
}
