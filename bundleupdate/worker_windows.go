package bundleupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const workerFile = "bundle-worker.exe"
const workerFlag = "-toolhub-bundle-worker"

type workerJob struct {
	PID         int
	Entry       string
	OriginalSHA string
	Args        []string
	WorkingDir  string
}

// ScheduleRestart starts a helper that owns the staged files once the application exits.
func (p *Prepared) ScheduleRestart(args []string) error {
	workDir, err := os.Getwd()
	if err != nil {
		return err
	}
	job, err := json.Marshal(workerJob{os.Getpid(), p.entry, p.originalSHA, args, workDir})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(p.stage, "job.json"), job, 0o600); err != nil {
		return err
	}
	workerPath := filepath.Join(p.stage, workerFile)
	in, err := os.Open(filepath.Join(filepath.Dir(p.stage), p.entry))
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(workerPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	if err := errors.Join(copyErr, out.Close()); err != nil {
		return err
	}
	cmd := exec.Command(workerPath, workerFlag)
	cmd.Dir = workDir
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

// HandleStartup runs the staged worker or cleans it up after restarting the tool.
func HandleStartup() (bool, error) {
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	if len(os.Args) == 2 && os.Args[1] == workerFlag {
		return true, runWorker(exe)
	}
	if dir := os.Getenv("TOOLHUB_BUNDLE_CLEANUP"); filepath.Dir(dir) == filepath.Dir(exe) && strings.HasPrefix(filepath.Base(dir), stagePrefix) {
		_ = os.Unsetenv("TOOLHUB_BUNDLE_CLEANUP")
		pid, _ := strconv.Atoi(os.Getenv("TOOLHUB_BUNDLE_WORKER_PID"))
		_ = os.Unsetenv("TOOLHUB_BUNDLE_WORKER_PID")
		if waitForExit(pid) == nil {
			for _, name := range []string{workerFile, "job.json", coreName, lockName, filepath.Base(exe)} {
				_ = os.Remove(filepath.Join(dir, name))
			}
			_ = os.Remove(dir)
		}
	}
	return false, nil
}

func runWorker(exe string) error {
	stage := filepath.Dir(exe)
	if filepath.Base(exe) != workerFile || !strings.HasPrefix(filepath.Base(stage), stagePrefix) {
		return errors.New("无效的整包更新工作进程")
	}
	var job workerJob
	file, err := os.Open(filepath.Join(stage, "job.json"))
	if err != nil {
		return err
	}
	err = json.NewDecoder(file).Decode(&job)
	_ = file.Close()
	if err != nil || job.PID <= 0 || filepath.Base(job.Entry) != job.Entry || !strings.EqualFold(filepath.Ext(job.Entry), ".exe") || strings.EqualFold(job.Entry, workerFile) || strings.EqualFold(job.Entry, coreName) {
		return errors.New("无效的整包更新任务")
	}
	if err := waitForExit(job.PID); err != nil {
		return err
	}
	p := &Prepared{stage: stage, entry: job.Entry, originalSHA: job.OriginalSHA}
	backup, upgradeErr := p.Install()
	dir := filepath.Dir(stage)
	if upgradeErr != nil {
		body := []byte(fmt.Sprintf("整包更新失败: %v\n备份目录: %s\n", upgradeErr, backup))
		_ = os.WriteFile(filepath.Join(stage, "update-error.log"), body, 0o600)
	}
	cmd := exec.Command(filepath.Join(dir, job.Entry), job.Args...)
	cmd.Dir = job.WorkingDir
	if upgradeErr == nil {
		cmd.Env = append(os.Environ(), "TOOLHUB_BUNDLE_CLEANUP="+stage, "TOOLHUB_BUNDLE_WORKER_PID="+strconv.Itoa(os.Getpid()))
	}
	if err := cmd.Start(); err != nil {
		_ = os.WriteFile(filepath.Join(stage, "update-error.log"), []byte(fmt.Sprintf("重启失败: %v\n备份目录: %s\n", err, backup)), 0o600)
		return errors.Join(upgradeErr, err)
	}
	_ = cmd.Process.Release()
	return upgradeErr
}

func waitForExit(pid int) error {
	if pid <= 0 {
		return errors.New("无效的进程编号")
	}
	process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil // The old process has already exited.
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(process)
	status, err := windows.WaitForSingleObject(process, 30000)
	if err == nil && status != windows.WAIT_OBJECT_0 {
		return errors.New("等待程序退出超时")
	}
	return err
}

// CheckClosed refuses to update an installation while its executable is running.
func CheckClosed(executable string) error {
	list, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(list)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err := windows.Process32First(list, &entry); ; err = windows.Process32Next(list, &entry) {
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return nil
		}
		if err != nil {
			return err
		}
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), filepath.Base(executable)) {
			continue
		}
		process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			continue
		}
		if err != nil {
			return fmt.Errorf("无法确认同名应用已退出: %w", err)
		}
		path := make([]uint16, 32768)
		size := uint32(len(path))
		err = windows.QueryFullProcessImageName(process, 0, &path[0], &size)
		_ = windows.CloseHandle(process)
		if err != nil {
			return err
		}
		if strings.EqualFold(filepath.Clean(windows.UTF16ToString(path[:size])), filepath.Clean(executable)) {
			return errors.New("请在任务完成后关闭此安装目录中的应用，再执行本地更新")
		}
	}
}
