package main

import (
	"github.com/spf13/cobra"

	"github.com/zigai/zgod/internal/cli"
)

func main() {
	cobra.EnableCommandSorting = false

	cli.Execute()
}
