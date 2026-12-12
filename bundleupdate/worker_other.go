//go:build !windows

package bundleupdate

import "errors"

func (*Prepared) ScheduleRestart([]string) error {
	return errors.New("整包自动重启仅在 Windows 上可用")
}

func HandleStartup() (bool, error) { return false, nil }

func CheckClosed(string) error {
	return errors.New("Windows 单飞安装目录只能在 Windows 上更新")
}
