// Command gopherlens analyzes Go packages for correctness, concurrency,
// error-handling and style issues that are easy to miss in review.
package main

import (
	"os"

	"github.com/ayushsarode/gopherlens/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
