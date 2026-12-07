// theme-sync is a development tool; it is not part of the launcher runtime.
package main

import (
	"fmt"
	"os"

	"runix/internal/themesync"
)

func main() {
	if err := themesync.NewCommand(os.Stdout).Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
