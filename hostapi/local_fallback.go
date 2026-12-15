package hostapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const (
	localMaxDocs     = 500
	localMaxDocBytes = 512 * 1024
)

type localKVFile struct {
	Docs map[string]KVDoc `json:"docs"`
}

type localKVStore struct {
	dir  string
	mu   sync.Mutex
	docs map[string]KVDoc
	init bool
}

func newLocalKVStore(dir string) *localKVStore {
	return &localKVStore{dir: dir}
}

func (s *localKVStore) filePath() string {
	return filepath.Join(s.dir, "host_db.json")
}

func (s *localKVStore) ensureLoadedLocked() {
	if s.init {
		return
	}
	s.init = true
	s.docs = make(map[string]KVDoc)
	if raw, err := os.ReadFile(s.filePath()); err == nil {
		var f localKVFile
		if json.Unmarshal(raw, &f) == nil && f.Docs != nil {
			s.docs = f.Docs
		}
	}
}

func (s *localKVStore) saveLocked() error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(localKVFile{Docs: s.docs}, "", "  ")
	if err != nil {
		return err
	}
	target := s.filePath()
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

func validateKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 128 {
		return errors.New("key 长度需在 1 ~ 128 字符之间")
	}
	for _, r := range key {
		if r < 0x20 || r == 0x7f {
			return errors.New("key 不能包含控制字符")
		}
	}
	return nil
}

func (s *localKVStore) Put(key string, value json.RawMessage) (KVDoc, error) {
	key = strings.TrimSpace(key)
	if err := validateKey(key); err != nil {
		return KVDoc{}, err
	}
	if len(value) == 0 || !json.Valid(value) {
		return KVDoc{}, errors.New("value 必须是合法的 JSON 数据")
	}
	if len(value) > localMaxDocBytes {
		return KVDoc{}, fmt.Errorf("单条记录超过 %d KB 限制", localMaxDocBytes/1024)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	prev, existed := s.docs[key]
	if !existed && len(s.docs) >= localMaxDocs {
		return KVDoc{}, fmt.Errorf("本地数据库条数已达上限 (%d)", localMaxDocs)
	}
	valCopy := make(json.RawMessage, len(value))
	copy(valCopy, value)
	doc := KVDoc{
		Key:       key,
		Value:     valCopy,
		Rev:       prev.Rev + 1,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	s.docs[key] = doc
	if err := s.saveLocked(); err != nil {
		return KVDoc{}, err
	}
	return doc, nil
}

func (s *localKVStore) Get(key string) (KVDoc, bool, error) {
	key = strings.TrimSpace(key)
	if err := validateKey(key); err != nil {
		return KVDoc{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	doc, ok := s.docs[key]
	return doc, ok, nil
}

func (s *localKVStore) Delete(key string) (bool, error) {
	key = strings.TrimSpace(key)
	if err := validateKey(key); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	if _, ok := s.docs[key]; !ok {
		return false, nil
	}
	delete(s.docs, key)
	if err := s.saveLocked(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *localKVStore) List(prefix string) []KVDoc {
	prefix = strings.TrimSpace(prefix)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked()
	out := make([]KVDoc, 0, len(s.docs))
	for k, doc := range s.docs {
		if prefix == "" || strings.HasPrefix(k, prefix) {
			out = append(out, doc)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func localStandaloneInfo(appID, gatewayURL string) *HostInfo {
	caps := []string{"info", "db"}
	if mygo.App.IsReady() {
		caps = append(caps, "notify", "clipboard", "dialog", "shell")
	}
	return &HostInfo{
		APIVersion:   "v1",
		AppID:        appID,
		HostVersion:  "standalone",
		HubName:      "ToolHub Standalone",
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		Theme:        "light",
		DesktopMode:  mygo.App.IsReady(),
		GatewayURL:   gatewayURL,
		Capabilities: caps,
		Hosted:       false,
	}
}

func requireMygoReady() error {
	if !mygo.App.IsReady() {
		return errors.New("当前处于非桌面无窗口模式且未连接 ToolHub 宿主，无法调用系统原生能力")
	}
	return nil
}

func localNotify(n Notification) error {
	if err := requireMygoReady(); err != nil {
		return err
	}
	return mygo.NewNotification(mygo.NotificationOptions{
		ID:       n.ID,
		Title:    n.Title,
		Subtitle: n.Subtitle,
		Body:     n.Body,
		Silent:   n.Silent,
	}).Show()
}

func localClipboardReadText() (string, error) {
	if err := requireMygoReady(); err != nil {
		return "", err
	}
	return mygo.Clipboard.ReadText(), nil
}

func localClipboardWriteText(text string) error {
	if err := requireMygoReady(); err != nil {
		return err
	}
	mygo.Clipboard.WriteText(text)
	return nil
}

func localClipboardReadImage() ([]byte, error) {
	if err := requireMygoReady(); err != nil {
		return nil, err
	}
	return mygo.Clipboard.ReadImage(), nil
}

func localClipboardWriteImage(pngBytes []byte) error {
	if err := requireMygoReady(); err != nil {
		return err
	}
	return mygo.Clipboard.WriteImage(pngBytes)
}

func toLocalFilters(fs []FileFilter) []mygo.FileFilter {
	if len(fs) == 0 {
		return nil
	}
	out := make([]mygo.FileFilter, len(fs))
	for i, f := range fs {
		out[i] = mygo.FileFilter{Name: f.Name, Extensions: f.Extensions}
	}
	return out
}

func localDialogOpen(opts OpenDialogOptions) ([]string, error) {
	if err := requireMygoReady(); err != nil {
		return nil, err
	}
	return mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:       opts.Title,
		DefaultPath: opts.DefaultPath,
		ButtonLabel: opts.ButtonLabel,
		Directory:   opts.Directory,
		Multiple:    opts.Multiple,
		Filters:     toLocalFilters(opts.Filters),
	})
}

func localDialogSave(opts SaveDialogOptions) (string, error) {
	if err := requireMygoReady(); err != nil {
		return "", err
	}
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       opts.Title,
		DefaultPath: opts.DefaultPath,
		ButtonLabel: opts.ButtonLabel,
		Filters:     toLocalFilters(opts.Filters),
	})
}

func localDialogMessage(opts MessageDialogOptions) (int, error) {
	if err := requireMygoReady(); err != nil {
		return -1, err
	}
	mt := mygo.MessageInfo
	switch strings.ToLower(strings.TrimSpace(opts.Type)) {
	case "none":
		mt = mygo.MessageNone
	case "warning", "warn":
		mt = mygo.MessageWarning
	case "error":
		mt = mygo.MessageError
	case "question":
		mt = mygo.MessageQuestion
	}
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:    mt,
		Title:   opts.Title,
		Message: opts.Message,
		Detail:  opts.Detail,
		Buttons: opts.Buttons,
	})
	if err != nil {
		return -1, err
	}
	return res.Button, nil
}

func localShellOpenExternal(rawURL string) error {
	if err := requireMygoReady(); err != nil {
		return err
	}
	return mygo.Shell.OpenExternal(rawURL)
}

func localShellOpenPath(path string) error {
	if err := requireMygoReady(); err != nil {
		return err
	}
	return mygo.Shell.OpenPath(path)
}

func localShellShowInFolder(path string) error {
	if err := requireMygoReady(); err != nil {
		return err
	}
	mygo.Shell.ShowItemInFolder(path)
	return nil
}

func localShellTrash(path string) error {
	if err := requireMygoReady(); err != nil {
		return err
	}
	return mygo.Shell.TrashItem(path)
}
