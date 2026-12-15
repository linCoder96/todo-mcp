//go:build !windows

package guiweb

import "errors"

// restartProcess 非 Windows 桩：不自动重启，由用户手动重开应用。
func restartProcess(func()) error {
	return errors.New("当前平台请手动重启应用")
}
