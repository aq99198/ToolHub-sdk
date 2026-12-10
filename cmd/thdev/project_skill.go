package main

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/aq99198/ToolHub-sdk/manifest"
)

const skillDir = ".agents/skills/toolhub-applet-dev"
const skillPath = skillDir + "/SKILL.md"
const skillURL = "https://raw.githubusercontent.com/aq99198/ToolHub-sdk/main/cmd/thdev/skills/toolhub-applet-dev/SKILL.md"

//go:embed skills/toolhub-applet-dev/SKILL.md
var bundledSkill []byte

func runInstall(args []string) error {
	flags := flag.NewFlagSet("install", flag.ContinueOnError)
	dir := flags.String("dir", "", "同步 Skill 的 ToolHub 项目目录（默认检查当前目录）")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("用法: thdev install [--dir 项目目录]")
	}
	project := *dir
	if project == "" {
		project = "."
	}
	_, err := manifest.Load(project)
	inProject := err == nil
	if err != nil && (*dir != "" || !errors.Is(err, os.ErrNotExist)) {
		return err
	}
	version := releasedSDKVersion()
	if version == "" {
		return errors.New("请执行 go run github.com/aq99198/ToolHub-sdk/cmd/thdev@latest install 安装发行版")
	}
	install := exec.Command("go", "install", sdkModulePath+"/cmd/thdev@"+version)
	install.Stdout, install.Stderr = os.Stdout, os.Stderr
	if err := install.Run(); err != nil {
		return fmt.Errorf("安装 thdev %s 失败: %w", version, err)
	}
	fmt.Println("已安装 thdev", version)
	if inProject {
		return syncProjectSkill(project)
	}
	fmt.Println("在开发项目运行 thdev dev 或创建项目时，脚手架会同步项目 Skill。")
	return nil
}

func runSkills(args []string) error {
	if len(args) == 0 || args[0] != "sync" {
		return errors.New("用法: thdev skills sync [--dir 项目目录]")
	}
	flags := flag.NewFlagSet("skills sync", flag.ContinueOnError)
	dir := flags.String("dir", ".", "开发项目目录")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("用法: thdev skills sync [--dir 项目目录]")
	}
	if _, err := manifest.Load(*dir); err != nil {
		return err
	}
	return syncProjectSkill(*dir)
}

func fetchSkill(url string) ([]byte, error) {
	client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	const maxBytes = 1 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, errors.New("官方 Skill 文档超出大小限制")
	}
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	header, body, ok := bytes.Cut(data, []byte("\n---\n"))
	if !utf8.Valid(data) || !ok ||
		!bytes.HasPrefix(header, []byte("---\n")) || !bytes.Contains(data[:len(header)+1], []byte("\nname: toolhub-applet-dev\n")) || len(bytes.TrimSpace(body)) == 0 {
		return nil, errors.New("官方 Skill 文档格式无效")
	}
	return data, nil
}

func syncProjectSkill(dir string) error {
	doc, err := fetchSkill(skillURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "未能取得在线 Skill，使用项目已有或 CLI 随附的副本。", err)
	}
	status, err := writeProjectSkill(dir, doc)
	if err != nil {
		return fmt.Errorf("写入项目 %s 失败，可在项目可写后运行 thdev skills sync: %w", skillPath, err)
	}
	fmt.Printf("项目 Skill%s  %s\n", status, filepath.Join(dir, filepath.FromSlash(skillPath)))
	return nil
}

func writeProjectSkill(dir string, latest []byte) (string, error) {
	project, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer project.Close()
	if err := project.MkdirAll(skillDir, 0o755); err != nil {
		return "", err
	}
	root, err := project.OpenRoot(skillDir)
	if err != nil {
		return "", err
	}
	defer root.Close()

	const name = "SKILL.md"
	info, err := root.Lstat(name)
	mode := os.FileMode(0o644)
	var backup string
	if err == nil {
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%s 应为普通文件", name)
		}
		if latest == nil {
			return "已沿用", nil
		}
		current, err := root.ReadFile(name)
		if err != nil {
			return "", err
		}
		if bytes.Equal(bytes.ReplaceAll(current, []byte("\r\n"), []byte("\n")), latest) {
			return "已是最新", nil
		}
		mode = info.Mode().Perm()
		if mode&0o222 == 0 {
			return "", os.ErrPermission
		}
		backup = name + "." + rand.Text() + ".bak"
		if err := writeSkillFile(root, backup, current, mode); err != nil {
			return "", err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	source := "已同步"
	if latest == nil {
		latest = bundledSkill
		source = "已从 CLI 副本安装"
	}
	stage := ".skill-" + rand.Text()
	if err := writeSkillFile(root, stage, latest, mode); err != nil {
		return "", err
	}
	defer root.Remove(stage)
	if err := root.Rename(stage, name); err != nil {
		return "", err
	}
	if backup != "" {
		source += "，原文件已备份为 " + backup
	}
	return source, nil
}

func writeSkillFile(root *os.Root, name string, data []byte, mode os.FileMode) error {
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		_ = root.Remove(name)
		return err
	}
	return nil
}
