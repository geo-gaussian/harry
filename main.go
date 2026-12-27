package main

import (
	"os"

	"github.com/geo-gaussian/harry/command"
	"github.com/geo-gaussian/harry/internal/helper"
)

func main() {
	if code, ok := helper.RunSourceProbeChild(os.Args[1:]); ok {
		os.Exit(code)
	}
	command.Execute()
}
