// Command hbdl downloads Humble Bundle purchases via humble-cli.
package main

import (
	"os"

	"humblebundle-dl/internal/hbdl"
)

func main() {
	os.Exit(hbdl.Run(os.Args[1:], os.Stdout))
}
