// Command attestlab prints its version.
package main

import (
	"fmt"
	"runtime/debug"
)

func main() {
	info, _ := debug.ReadBuildInfo()
	fmt.Println("attestlab", info.Main.Version)
}
// feat: say the version
// fix: print a newline
// ci: simplify the workflows
// feat!: rename the output
// ci: refuse tags off the default branch
// race
// ci: add canary builds
// fix: after a canary
// ci: add canary builds from main
// ci: keep the newest canaries
// feat: release without npm packages of others
// ci: use the final release command
