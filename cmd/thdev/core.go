package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/aq99198/ToolHub-sdk/internal/coreclient"
)

const coreTag = "core-v1.1.0"

type coreAsset struct{ archiveSHA, binarySHA string }

// Digests come from the binary release paired with this SDK.
var coreAssets = map[string]coreAsset{
	"darwin-amd64":  {"2c4cb4d731eee1625b5260d417bee8f87e63902b93c411270a6652c5cad0d468", "fd481ee3a72b8c2732db7b5b360b6e0087b5a2c1264fcaf53e69f483fd06e2bc"},
	"darwin-arm64":  {"4d78fecf3dea629a3f545593b975a358567f0d4e70cbdd3ca341ccf4869b882a", "7c1030811cc8a04bef97e722b31789081ae197739f1bb37543c09b0777c68cd1"},
	"linux-amd64":   {"c24bbc738d88debd4dce12f8155a26813e65b08747b583acf250d1d0bfc16af7", "288f3afdf7af0c4998d940d211409d1abd1e97c6f8c0d5de9e09c8c1749ce9b1"},
	"windows-amd64": {"9de57eebd407d919cc656d75cf73543fab563e57d72ed4c54d42e17ac922f2e5", "891756777178a970649b6de20296c6b825b92b534b5283bb3ef756cce0bff375"},
}

func hostCore(profile string) (string, error) {
	platform := runtime.GOOS + "-" + runtime.GOARCH
	asset, ok := coreAssets[platform]
	if !ok {
		return "", fmt.Errorf("未发布 %s 的 Core；仅调试原生功能可用 thdev dev --no-core", platform)
	}
	return cachedCore(coreTag, platform, asset, profile)
}

func cachedCore(tag, platform string, asset coreAsset, profile string) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	name := "toolhub-core"
	if strings.HasPrefix(platform, "windows-") {
		name += ".exe"
	}
	cache := filepath.Join(dir, "ToolHub", "core", tag, platform)
	if tag != coreTag {
		cache = filepath.Join(cache, asset.archiveSHA)
	}
	return ensureCore(cache, name, "toolhub-core-"+platform+".zip", asset, func(dir, archive string) (string, error) {
		fmt.Printf("正在获取 %s 的 %s…\n", tag, archive)
		return downloadCore(dir, tag, archive, asset.archiveSHA, profile)
	})
}

func downloadCore(dir, tag, archive, digest, profile string) (string, error) {
	cli, _, err := resolveClient(profile, "", "")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	endpoint := cli.BaseURL + "/api/dev/core/" + tag + "/" + digest + "/" + archive
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	if req.URL.User != nil || (req.URL.Scheme != "https" && !(req.URL.Scheme == "http" && (req.URL.Hostname() == "127.0.0.1" || req.URL.Hostname() == "localhost" || req.URL.Hostname() == "::1"))) {
		return "", errors.New("Core 下载需要 HTTPS 或本机回环地址")
	}
	req.Header.Set("Authorization", "Bearer "+cli.Token)
	download := *cli.HTTPClient
	download.Timeout = 5 * time.Minute
	download.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := download.Do(req)
	if err != nil {
		return "", fmt.Errorf("从 ToolHub 下载 Core: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var detail struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&detail)
		return "", fmt.Errorf("ToolHub 下载 Core 失败（HTTP %d）%s", res.StatusCode, detail.Error)
	}
	const maxArchive = 64 << 20
	if res.ContentLength > maxArchive {
		return "", errors.New("Core 下载包超过大小限制")
	}
	dest := filepath.Join(dir, archive)
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
	if err != nil {
		return "", err
	}
	n, copyErr := io.Copy(f, io.LimitReader(res.Body, maxArchive+1))
	if err := errors.Join(copyErr, f.Close()); err != nil {
		return "", err
	}
	if n > maxArchive {
		return "", errors.New("Core 下载包超过大小限制")
	}
	return dest, nil
}

func ensureCore(dir, name, archive string, asset coreAsset, fetch func(string, string) (string, error)) (string, error) {
	path := filepath.Join(dir, name)
	if digest, err := fileSHA256(path); err == nil && digest == asset.binarySHA {
		return path, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(dir, ".install-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	zipPath, err := fetch(tmp, archive)
	if err != nil {
		return "", err
	}
	sum, err := fileSHA256(zipPath)
	if err != nil {
		return "", err
	}
	if sum != asset.archiveSHA {
		return "", fmt.Errorf("%s 的 ZIP SHA256 校验失败", archive)
	}
	z, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer z.Close()
	if len(z.File) != 1 || z.File[0].Name != name || !z.File[0].Mode().IsRegular() || z.File[0].UncompressedSize64 > 64<<20 {
		return "", fmt.Errorf("%s 的 Core 文件无效", archive)
	}
	src, err := z.File[0].Open()
	if err != nil {
		return "", err
	}
	defer src.Close()
	stage := filepath.Join(tmp, name)
	f, err := os.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(src, (64<<20)+1))
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != asset.binarySHA {
		return "", fmt.Errorf("%s 的运行时 SHA256 校验失败", archive)
	}
	if err = os.Rename(stage, path); err != nil {
		if sum, e := fileSHA256(path); e != nil || sum != asset.binarySHA {
			return "", err
		}
	}
	return path, nil
}

func devCoreEnv(profile string) (env []string, stop func(), err error) {
	ep := coreclient.FromEnv()
	stop = func() {}
	if ep == (coreclient.Endpoint{}) {
		path, err := hostCore(profile)
		if err != nil {
			return nil, nil, err
		}
		ep, stop, err = coreclient.Start(path)
		if err != nil {
			return nil, nil, err
		}
	}
	client, err := coreclient.Connect(ep)
	if err != nil {
		stop()
		return nil, nil, err
	}
	client.Close()
	return append(os.Environ(), "TOOLHUB_CORE_URL="+ep.URL, "TOOLHUB_CORE_TOKEN="+ep.Token), stop, nil
}
