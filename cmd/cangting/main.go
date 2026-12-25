// Command cangting starts the Cangting AI sales workbench server.
package main

import (
	"fmt"
	"os"

	_ "github.com/wax0629/eri/pkg/core"
	_ "github.com/wax0629/eri/pkg/tools"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println("cangting-agent v0.1.0-dev")
		return
	}
	fmt.Println("cangting-agent server scaffold ready")
}
