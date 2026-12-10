package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/aq99198/ToolHub-sdk/manifest"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"
)

// SDK distributors that build the CLI from a checkout can inject the corresponding release.
var sdkReleaseVersion string

func releasedSDKVersion() string {
	if semver.IsValid(sdkReleaseVersion) {
		return sdkReleaseVersion
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Path == sdkModulePath && semver.IsValid(info.Main.Version) {
		return info.Main.Version
	}
	return ""
}

func defaultSDKVersion() string {
	if version := releasedSDKVersion(); version != "" {
		return version
	}
	return "v0.2.2"
}

func runSDK(args []string) error {
	if len(args) == 0 || args[0] != "upgrade" {
		return errors.New("用法: thdev sdk upgrade [--dir 项目目录] [--version SDK版本]")
	}
	flags := flag.NewFlagSet("sdk upgrade", flag.ContinueOnError)
	dir := flags.String("dir", ".", "项目目录")
	target := flags.String("version", releasedSDKVersion(), "确定的 SDK 发行版本")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if !semver.IsValid(*target) || flags.NArg() != 0 {
		return errors.New("请使用带 SDK 发行版本的 thdev，或通过 --version 指定确切版本")
	}
	root, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	m, err := manifest.Load(root)
	if err != nil {
		return err
	}
	if m.Type != "go-web" && m.Type != "go-native" {
		return fmt.Errorf("%s 项目不使用 Go SDK 依赖升级", m.Type)
	}
	message, err := upgradeSDK(root, m.Go.MainPkg, *target)
	if err != nil {
		return err
	}
	if message == "" {
		message = "SDK 已达到目标版本"
	}
	fmt.Println(message)
	return syncProjectSkill(root)
}

func upgradeSDK(dir, mainPackage, target string) (string, error) {
	modPath := filepath.Join(dir, "go.mod")
	originalMod, err := os.ReadFile(modPath)
	if err != nil {
		return "", err
	}
	mod, err := modfile.Parse(modPath, originalMod, nil)
	if err != nil {
		return "", err
	}
	current := ""
	for _, req := range mod.Require {
		if req.Mod.Path == sdkModulePath {
			current = req.Mod.Version
			break
		}
	}
	if current == "" {
		return "项目未声明 ToolHub Go SDK 依赖", nil
	}
	for _, replace := range mod.Replace {
		if replace.Old.Path == sdkModulePath {
			return "已保留项目的 SDK replace 配置", nil
		}
	}
	if semver.Compare(current, target) >= 0 {
		return "", nil
	}
	workspace, err := sdkGo(dir, false, "env", "GOWORK")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(workspace) != "" && strings.TrimSpace(workspace) != "off" {
		resolved, err := sdkGo(dir, false, "list", "-m", "-json", sdkModulePath)
		if err != nil {
			return "", err
		}
		var selected struct {
			Main    bool
			Replace *json.RawMessage
		}
		if err := json.Unmarshal([]byte(resolved), &selected); err != nil {
			return "", err
		}
		if selected.Main || selected.Replace != nil {
			return "已保留 Go 工作区提供的 SDK", nil
		}
	}

	sumPath := filepath.Join(dir, "go.sum")
	originalSum, err := readSDKSum(sumPath)
	if err != nil {
		return "", err
	}
	// Keep the alternate modfile at the module root so relative replacements still resolve.
	modFile, err := os.CreateTemp(dir, ".thdev-sdk-*.mod")
	if err != nil {
		return "", err
	}
	stageMod := modFile.Name()
	stageSum := strings.TrimSuffix(stageMod, ".mod") + ".sum"
	defer os.Remove(stageMod)
	defer os.Remove(stageSum)
	_, writeErr := modFile.Write(originalMod)
	closeErr := modFile.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return "", err
	}
	if originalSum != nil {
		if err := os.WriteFile(stageSum, originalSum, 0o644); err != nil {
			return "", err
		}
	}
	modFlag := "-modfile=" + stageMod
	if _, err := sdkGo(dir, true, "get", modFlag, sdkModulePath+"@"+target); err != nil {
		return "", err
	}
	buildDir, err := os.MkdirTemp("", "thdev-sdk-build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(buildDir)
	if _, err := sdkGo(dir, true, "build", "-mod=mod", modFlag, "-o", filepath.Join(buildDir, "applet"), mainPackage); err != nil {
		return "", err
	}
	updatedSum, err := readSDKSum(stageSum)
	if err != nil {
		return "", err
	}
	if err := saveSDKUpgrade(dir, modPath, sumPath, stageMod, stageSum, originalMod, originalSum, updatedSum); err != nil {
		return "", err
	}
	return fmt.Sprintf("ToolHub SDK 已升级: %s → %s", current, target), nil
}

func saveSDKUpgrade(dir, modPath, sumPath, stageMod, stageSum string, originalMod, originalSum, updatedSum []byte) error {
	lockPath := filepath.Join(dir, ".thdev-sdk-upgrade.lock")
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("无法锁定 SDK 升级: %w", err)
	}
	_ = lock.Close()
	defer os.Remove(lockPath)
	currentMod, err := os.ReadFile(modPath)
	if err != nil {
		return err
	}
	currentSum, err := readSDKSum(sumPath)
	if err != nil {
		return err
	}
	if !bytes.Equal(currentMod, originalMod) || !bytes.Equal(currentSum, originalSum) {
		return errors.New("升级期间项目依赖已变化，请重试")
	}
	info, err := os.Stat(modPath)
	if err != nil {
		return err
	}
	if err := os.Chmod(stageMod, info.Mode().Perm()); err != nil {
		return err
	}
	sumChanged := updatedSum != nil && !bytes.Equal(originalSum, updatedSum)
	if sumChanged {
		if err := os.Rename(stageSum, sumPath); err != nil {
			return err
		}
	}
	if err := os.Rename(stageMod, modPath); err != nil {
		if sumChanged {
			if originalSum == nil {
				return errors.Join(err, os.Remove(sumPath))
			}
			return errors.Join(err, os.WriteFile(sumPath, originalSum, 0o644))
		}
		return err
	}
	return nil
}

func readSDKSum(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	return data, err
}

func sdkGo(dir string, standalone bool, args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	if standalone {
		cmd.Env = append(os.Environ(), "GOWORK=off")
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("go %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
