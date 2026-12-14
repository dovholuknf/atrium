package main

import (
	"os"

	"github.com/dovholuknf/atrium/internal/base/rolebin"
	"github.com/dovholuknf/atrium/internal/cli"
)

func main() {
	rolebin.Executable = os.Executable
	os.Exit(cli.Execute())
}
