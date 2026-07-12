package main

import (
	"os"

	"github.com/rehomesnap/tfwhy/cmd"
)

func main() {
	if err := cmd.Execute(); err != nil {
		os.Exit(1)
	}
}
