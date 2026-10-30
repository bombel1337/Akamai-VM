// Package proc starts the helper programs gofast runs (node, python, wred) without a console window of their
// own. On Windows a console child of a process that has no console (pm2, a service, an IDE, a hidden start)
// otherwise opens a window for every request.
package proc

import "os/exec"

// Hidden returns cmd set to run without a window. Elsewhere than Windows it changes nothing.
func Hidden(cmd *exec.Cmd) *exec.Cmd {
	hide(cmd)
	return cmd
}
