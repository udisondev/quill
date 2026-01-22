package main

import (
	"fmt"
	"os"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "quill-tui: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	fmt.Println("Quill TUI — not implemented yet")
	return nil
}
