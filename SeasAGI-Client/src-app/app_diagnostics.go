package main

import (
	"os"
	"os/exec"
	goruntime "runtime"
)

// OpenLogsDirectory opens the folder that contains the persisted request logs
// in the platform file manager, so users can attach logs to a bug report
// without hunting for the path (C8).
func (a *App) OpenLogsDirectory() error {
	dir := a.logSvc.Dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch goruntime.GOOS {
	case "darwin":
		cmd = exec.Command("open", dir)
	case "windows":
		cmd = exec.Command("explorer", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	return cmd.Start()
}
