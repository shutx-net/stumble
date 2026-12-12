// Command stumble checks that documentation stays consistent with the
// repository it describes.
package main

import (
	"fmt"
	"os"

	"github.com/shutx-net/stumble/internal/cli"
)

func main() {
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "stumble: %v\n", err)
		os.Exit(2)
	}
	os.Exit(cli.Run(cli.Env{Dir: dir, Stdout: os.Stdout, Stderr: os.Stderr}, os.Args[1:]))
}
