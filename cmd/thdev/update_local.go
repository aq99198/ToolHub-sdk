package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/aq99198/ToolHub-sdk/buildinfo"
	"github.com/aq99198/ToolHub-sdk/bundleupdate"
)

func runLocalUpdate(args []string) error {
	flags := flag.NewFlagSet("update-local", flag.ContinueOnError)
	zipPath := flags.String("package", "", "Windows 单飞 ZIP（旁边保留原名 .zip.sha256）")
	exePath := flags.String("exe", "", "已安装且已退出的应用 EXE")
	start := flags.Bool("start", false, "更新完成后启动程序，-- 后可传入启动参数")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	if *zipPath == "" || *exePath == "" {
		return errors.New("请指定 --package 和 --exe")
	}
	exe, err := filepath.Abs(*exePath)
	if err != nil {
		return err
	}
	if err := bundleupdate.CheckClosed(exe); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, exe, "-version", "-json").Output()
	if err != nil {
		return fmt.Errorf("读取已安装程序版本: %w", err)
	}
	var current buildinfo.Info
	if err := json.Unmarshal(data, &current); err != nil {
		return fmt.Errorf("解析已安装程序版本: %w", err)
	}
	prepared, err := bundleupdate.Prepare(*zipPath, exe, current.ID, current.Version)
	if err != nil {
		return err
	}
	defer prepared.Cleanup()
	if err := bundleupdate.CheckClosed(exe); err != nil {
		return err
	}
	backup, err := prepared.Install()
	if err != nil {
		return fmt.Errorf("更新失败（备份目录 %s）: %w", backup, err)
	}
	fmt.Printf("已从 v%s 更新到 v%s，备份目录 %s\n", current.Version, prepared.Version, backup)
	if *start {
		cmd := exec.Command(exe, flags.Args()...)
		cmd.Dir = filepath.Dir(exe)
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("版本已更新，请手动打开程序: %w", err)
		}
		_ = cmd.Process.Release()
	}
	return nil
}
