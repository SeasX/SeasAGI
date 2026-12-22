package main

import (
	"fmt"
	"os"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/cmd"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/logging"
)

func main() {
	if err := cmd.Execute(); err != nil {
		// Mirror startup failures to stderr: the file logger may not be
		// initialized yet, and an operator running the binary must see why
		// it exited instead of a silent exit code 1.
		fmt.Fprintln(os.Stderr, "platform-api: startup failed:", err)
		logging.Fatal(err.Error())
	}
}
