package applet

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/aq99198/ToolHub-sdk/hostapi"
)

const frameworkToolHubJS = `(function(){
  if (window.toolhub) return;
  async function call(path, body, method) {
    const m = method || (body !== undefined ? 'POST' : 'GET');
    const opts = { method: m, headers: {} };
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    const res = await fetch('/_framework/host' + path, opts);
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || ('HTTP ' + res.status));
    return data;
  }
  window.toolhub = {
    info: () => call('/info', undefined, 'GET'),
    notify: (opts) => call('/notify', typeof opts === 'string' ? { title: opts } : opts),
    clipboard: {
      readText: async () => (await call('/clipboard/text', undefined, 'GET')).text || '',
      writeText: (text) => call('/clipboard/text', { text: String(text ?? '') }),
      readImage: () => call('/clipboard/image', undefined, 'GET'),
      writeImage: (png_base64) => call('/clipboard/image', { png_base64 })
    },
    db: {
      put: (key, value) => call('/db/put', { key, value }),
      get: async (key) => {
        const r = await call('/db/get', { key });
        return r.found ? r.doc : null;
      },
      delete: (key) => call('/db/delete', { key }),
      list: async (prefix) => (await call('/db/list', { prefix: prefix || '' })).docs || []
    },
    dialog: {
      open: (opts) => call('/dialog/open', opts || {}),
      save: (opts) => call('/dialog/save', opts || {}),
      message: (opts) => call('/dialog/message', opts || {})
    },
    shell: {
      openURL: (url) => call('/shell/open-url', { url }),
      openPath: (path) => call('/shell/open-path', { path }),
      showInFolder: (path) => call('/shell/show-in-folder', { path }),
      trash: (path) => call('/shell/trash', { path })
    },
    window: {
      showHost: () => call('/window/show', {}),
      hideHost: () => call('/window/hide', {}),
      toggleQuick: () => call('/window/toggle-quick', {})
    },
    apps: {
      list: async () => (await call('/apps', undefined, 'GET')).apps || [],
      open: (id, force_new) => call('/apps/open', { id, force_new: !!force_new })
    },
    cloudSync: {
      status: () => call('/cloudsync/status', undefined, 'GET'),
      list: (namespace) => call('/cloudsync/list', { namespace }),
      get: (namespace, id) => call('/cloudsync/get', { namespace, id }),
      put: (namespace, id, payload) => call('/cloudsync/put', { namespace, id, ...(payload || {}) }),
      delete: (namespace, id) => call('/cloudsync/delete', { namespace, id }),
      revisions: (namespace, id) => call('/cloudsync/revisions', { namespace, id })
    }
  };
})();
`

func registerFrameworkHostBridge(mux *http.ServeMux, actx *Context) {
	writeJSON := func(w http.ResponseWriter, status int, payload any) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(payload)
	}
	writeErr := func(w http.ResponseWriter, status int, err error) {
		msg := "请求失败"
		if err != nil {
			msg = err.Error()
		}
		writeJSON(w, status, map[string]string{"error": msg})
	}

	mux.HandleFunc("/_framework/toolhub.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(frameworkToolHubJS))
	})

	host := actx.Host
	if host == nil {
		return
	}

	mux.HandleFunc("/_framework/host/info", func(w http.ResponseWriter, r *http.Request) {
		info, err := host.Info(r.Context())
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, info)
	})

	mux.HandleFunc("/_framework/host/notify", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req hostapi.Notification
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := host.Notify(r.Context(), req); err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/_framework/host/clipboard/text", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			text, err := host.Clipboard.ReadText(r.Context())
			if err != nil {
				writeErr(w, http.StatusBadGateway, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]string{"text": text})
		case http.MethodPost:
			var req struct{ Text string `json:"text"` }
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			if err := host.Clipboard.WriteText(r.Context(), req.Text); err != nil {
				writeErr(w, http.StatusBadGateway, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST required"})
		}
	})

	mux.HandleFunc("/_framework/host/clipboard/image", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			data, err := host.Clipboard.ReadImage(r.Context())
			if err != nil {
				writeErr(w, http.StatusBadGateway, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"png_base64": base64.StdEncoding.EncodeToString(data),
				"has_image":  len(data) > 0,
			})
		case http.MethodPost:
			var req struct{ PNGBase64 string `json:"png_base64"` }
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 12<<20)).Decode(&req); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.PNGBase64))
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			if err := host.Clipboard.WriteImage(r.Context(), raw); err != nil {
				writeErr(w, http.StatusBadGateway, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST required"})
		}
	})

	mux.HandleFunc("/_framework/host/db/put", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		doc, err := host.DB.PutRaw(r.Context(), req.Key, req.Value)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "doc": doc})
	})

	mux.HandleFunc("/_framework/host/db/get", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req struct{ Key string `json:"key"` }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		doc, found, err := host.DB.GetDoc(r.Context(), req.Key)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if !found {
			writeJSON(w, http.StatusOK, map[string]any{"found": false})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"found": true, "doc": doc})
	})

	mux.HandleFunc("/_framework/host/db/delete", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req struct{ Key string `json:"key"` }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		deleted, err := host.DB.Delete(r.Context(), req.Key)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": deleted})
	})

	mux.HandleFunc("/_framework/host/db/list", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Prefix string `json:"prefix"` }
		if r.Method == http.MethodPost && r.Body != nil && r.ContentLength != 0 {
			_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req)
		} else {
			req.Prefix = r.URL.Query().Get("prefix")
		}
		docs, err := host.DB.List(r.Context(), req.Prefix)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"docs": docs})
	})

	mux.HandleFunc("/_framework/host/cloudsync/status", func(w http.ResponseWriter, r *http.Request) {
		st, err := host.CloudSync.Status(r.Context())
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, st)
	})

	mux.HandleFunc("/_framework/host/cloudsync/list", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Namespace string `json:"namespace"` }
		if r.Method == http.MethodPost && r.Body != nil && r.ContentLength != 0 {
			_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req)
		} else {
			req.Namespace = r.URL.Query().Get("namespace")
		}
		res, err := host.CloudSync.List(r.Context(), req.Namespace)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("/_framework/host/cloudsync/get", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Namespace string `json:"namespace"`
			ID        string `json:"id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		doc, err := host.CloudSync.Get(r.Context(), req.Namespace, req.ID)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, doc)
	})

	mux.HandleFunc("/_framework/host/cloudsync/put", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req struct {
			Namespace string                 `json:"namespace"`
			ID        string                 `json:"id"`
			Entry     hostapi.CloudSyncEntry `json:"entry"`
			Content   json.RawMessage        `json:"content"`
			BaseHash  string                 `json:"base_hash"`
			Force     bool                   `json:"force"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		entry, err := host.CloudSync.Put(r.Context(), req.Namespace, req.ID, hostapi.CloudSyncPutRequest{
			Entry:    req.Entry,
			Content:  req.Content,
			BaseHash: req.BaseHash,
			Force:    req.Force,
		})
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "entry": entry})
	})

	mux.HandleFunc("/_framework/host/cloudsync/delete", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req struct {
			Namespace string `json:"namespace"`
			ID        string `json:"id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := host.CloudSync.Delete(r.Context(), req.Namespace, req.ID); err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	mux.HandleFunc("/_framework/host/cloudsync/revisions", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Namespace string `json:"namespace"`
			ID        string `json:"id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		items, err := host.CloudSync.ListRevisions(r.Context(), req.Namespace, req.ID)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": items})
	})

	mux.HandleFunc("/_framework/host/dialog/open", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req hostapi.OpenDialogOptions
		if r.Body != nil && r.ContentLength != 0 {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		paths, err := host.Dialog.Open(r.Context(), req)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"paths": paths, "canceled": len(paths) == 0})
	})

	mux.HandleFunc("/_framework/host/dialog/save", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req hostapi.SaveDialogOptions
		if r.Body != nil && r.ContentLength != 0 {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		p, err := host.Dialog.Save(r.Context(), req)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"path": p, "canceled": p == ""})
	})

	mux.HandleFunc("/_framework/host/dialog/message", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req hostapi.MessageDialogOptions
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		btn, err := host.Dialog.Message(r.Context(), req)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"button": btn})
	})

	mux.HandleFunc("/_framework/host/shell/open-url", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req struct{ URL string `json:"url"` }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := host.Shell.OpenURL(r.Context(), req.URL); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/_framework/host/shell/open-path", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req struct{ Path string `json:"path"` }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := host.Shell.OpenPath(r.Context(), req.Path); err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/_framework/host/shell/show-in-folder", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req struct{ Path string `json:"path"` }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := host.Shell.ShowInFolder(r.Context(), req.Path); err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/_framework/host/shell/trash", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req struct{ Path string `json:"path"` }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := host.Shell.Trash(r.Context(), req.Path); err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/_framework/host/window/show", func(w http.ResponseWriter, r *http.Request) {
		if err := host.Window.ShowHost(r.Context()); err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/_framework/host/window/hide", func(w http.ResponseWriter, r *http.Request) {
		if err := host.Window.HideHost(r.Context()); err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/_framework/host/window/toggle-quick", func(w http.ResponseWriter, r *http.Request) {
		if err := host.Window.ToggleQuick(r.Context()); err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/_framework/host/apps", func(w http.ResponseWriter, r *http.Request) {
		apps, err := host.Apps.List(r.Context())
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"apps": apps})
	})

	mux.HandleFunc("/_framework/host/apps/open", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		var req struct {
			ID       string `json:"id"`
			ForceNew bool   `json:"force_new"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := host.Apps.Open(r.Context(), req.ID, req.ForceNew); err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
}
