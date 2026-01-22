package main

import (
	"fmt"
	"os"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "quill-desktop: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	fmt.Println("Quill Desktop — not implemented yet")
	return nil
}
