package main

import (
	"os"

	"github.com/karthikmeduri91/tfwhy/cmd"
)

func main() {
	if err := cmd.Execute(); err != nil {
		os.Exit(1)
	}
}
