package applet

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"sync"

	"github.com/aq99198/ToolHub-sdk/bundleupdate"
	"github.com/egoist/mygo"
)

// LocalBundleUpdateGuard opts a standalone applet into Windows bundle updates.
// BeginLocalBundleUpdate must reject busy work and reserve the app until it exits.
// The returned function releases the reservation if scheduling the update fails.
type LocalBundleUpdateGuard interface {
	BeginLocalBundleUpdate() (release func(), err error)
}

type localBundleUpdate struct {
	guard LocalBundleUpdateGuard
	meta  Meta
	exe   string
	mu    sync.Mutex
}

func newLocalBundleUpdate(app Applet, meta Meta, exe string, webMode bool) *localBundleUpdate {
	guard, ok := app.(LocalBundleUpdateGuard)
	if !ok || webMode || exe == "" || runtime.GOOS != "windows" || runtime.GOARCH != "amd64" || os.Getenv("TOOLHUB_CORE_URL") != "" {
		return nil
	}
	return &localBundleUpdate{guard: guard, meta: meta, exe: exe}
}

func (u *localBundleUpdate) serve(ctx *Context) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeBundleResponse(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if !u.mu.TryLock() {
			writeBundleResponse(w, http.StatusConflict, map[string]string{"error": "已有本地更新正在处理"})
			return
		}
		keep := false
		defer func() {
			if !keep {
				u.mu.Unlock()
			}
		}()

		ctx.mu.RLock()
		parent := ctx.win
		ctx.mu.RUnlock()
		if parent == nil {
			writeBundleResponse(w, http.StatusConflict, map[string]string{"error": "桌面窗口没有就绪"})
			return
		}
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: parent, Title: "选择 ToolHub 单飞更新包",
			Filters: []mygo.FileFilter{{Name: "Windows 单飞包", Extensions: []string{"zip"}}},
		})
		if err != nil {
			writeBundleResponse(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if len(paths) == 0 || r.Context().Err() != nil {
			writeBundleResponse(w, http.StatusOK, map[string]bool{"cancelled": true})
			return
		}
		prepared, err := bundleupdate.Prepare(paths[0], u.exe, u.meta.ID, u.meta.Version)
		if err != nil {
			writeBundleResponse(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		defer func() {
			if !keep {
				prepared.Cleanup()
			}
		}()
		choice, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent: parent, Type: mygo.MessageQuestion, Title: "确认本地更新",
			Message: fmt.Sprintf("将 %s 从 v%s 更新到 v%s？", u.meta.Name, u.meta.Version, prepared.Version),
			Detail:  "确认后程序将重新打开。请先保存正在编辑的内容。",
			Buttons: []string{"更新并重启", "取消"}, DefaultButton: 1, CancelButton: 1,
		})
		if err != nil || choice.Button != 0 || r.Context().Err() != nil {
			writeBundleResponse(w, http.StatusOK, map[string]bool{"cancelled": true})
			return
		}
		release, err := u.guard.BeginLocalBundleUpdate()
		if err != nil {
			writeBundleResponse(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		if err := prepared.ScheduleRestart(os.Args[1:]); err != nil {
			if release != nil {
				release()
			}
			writeBundleResponse(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		keep = true
		writeBundleResponse(w, http.StatusAccepted, map[string]string{"version": prepared.Version})
		_ = http.NewResponseController(w).Flush()
		mygo.App.Quit()
	}
}

func writeBundleResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
