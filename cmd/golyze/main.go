// Command golyze stands in for golyze: it prints its version.
package main

import (
	"fmt"
	"runtime/debug"
)

func main() {
	info, _ := debug.ReadBuildInfo()
	fmt.Println("golyze", info.Main.Version)
}
