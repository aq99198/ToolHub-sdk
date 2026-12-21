package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/aq99198/ToolHub-sdk/bindiff"
	"github.com/aq99198/ToolHub-sdk/manifest"
	"github.com/aq99198/ToolHub-sdk/updater"
)

type releaseFeedManifest struct {
	ToolID    string                         `json:"tool_id"`
	Version   string                         `json:"version"`
	Changelog string                         `json:"changelog,omitempty"`
	Notes     string                         `json:"notes,omitempty"`
	UpdatedAt string                         `json:"updated_at"`
	Platforms map[string]updater.ReleaseInfo `json:"platforms"`
}

func runRelease(args []string) error {
	fs := flag.NewFlagSet("release", flag.ExitOnError)
	dir := fs.String("dir", ".", "项目目录（包含 toolhub.json）")
	outDir := fs.String("out", "./release-feed", "静态更新源输出目录（存放 latest.json、全量包与差分补丁）")
	platformFlag := fs.String("platform", "", "仅构建发布指定平台（默认本机平台；传 all 构建 toolhub.json 声明的全部平台）")
	baseURL := fs.String("base-url", "", "可选下载基础 URL（留空则使用相对路径，适配任意内网 IP/域名）")
	_ = fs.Parse(args)

	m, err := manifest.Load(*dir)
	if err != nil {
		return err
	}

	onlyPlat := strings.TrimSpace(*platformFlag)
	if strings.EqualFold(onlyPlat, "all") {
		onlyPlat = ""
	} else if onlyPlat == "" && m.Type != "web" {
		hostPlat := runtime.GOOS + "/" + runtime.GOARCH
		if m.HasPlatform(hostPlat) {
			onlyPlat = hostPlat
		} else {
			onlyPlat = m.Platforms[0]
		}
	}

	results, err := buildProjectForPlatforms(*dir, m, onlyPlat)
	if err != nil {
		return err
	}

	absOut, err := filepath.Abs(*outDir)
	if err != nil {
		return err
	}
	return publishFeedArtifacts(m, results, absOut, *baseURL)
}

func publishFeedArtifacts(m *manifest.Manifest, results []*buildResult, absOut, baseURL string) error {
	if err := os.MkdirAll(absOut, 0o755); err != nil {
		return fmt.Errorf("创建发布目录失败: %w", err)
	}

	feedPath := filepath.Join(absOut, "latest.json")
	feed := loadReleaseFeed(feedPath)
	feed.ToolID = m.ID
	feed.Version = m.Version
	feed.Changelog = m.Changelog
	feed.Notes = m.Notes
	feed.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if feed.Platforms == nil {
		feed.Platforms = map[string]updater.ReleaseInfo{}
	}

	urlPrefix := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	makeURL := func(relSlash string) string {
		relSlash = strings.TrimLeft(relSlash, "/")
		if urlPrefix != "" {
			return urlPrefix + "/" + relSlash
		}
		return relSlash
	}

	for _, res := range results {
		platSlug := strings.ReplaceAll(res.TargetPlatform, "/", "-")
		pkgDir := filepath.Join(absOut, "packages", platSlug)
		patchDir := filepath.Join(absOut, "patches", platSlug)
		cacheDir := filepath.Join(absOut, ".raw-cache", platSlug)
		for _, d := range []string{pkgDir, patchDir, cacheDir} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				return err
			}
		}

		// Copy built artifact into feed/packages/<plat>/<filename>
		dstPkgName := filepath.Base(res.UploadFile)
		dstPkgPath := filepath.Join(pkgDir, dstPkgName)
		if err := copyReleaseFile(res.UploadFile, dstPkgPath); err != nil {
			return fmt.Errorf("复制构建产物失败: %w", err)
		}

		// Cache uncompressed binary for computing delta patches against the next version
		rawCachePath := filepath.Join(cacheDir, res.RawSHA256+".bin")
		rawSize, err := ensureRawCached(res.UploadFile, res.Compressed == "gzip", rawCachePath)
		if err != nil {
			return fmt.Errorf("缓存原始二进制失败: %w", err)
		}

		prevSlot := feed.Platforms[res.TargetPlatform]
		patches := append([]updater.PatchInfo(nil), prevSlot.Patches...)

		// If previous version raw binary is cached and differs from current SHA256, generate THDIFF01 delta patch!
		var generatedPatch *updater.PatchInfo
		prevSHA := strings.ToLower(strings.TrimSpace(prevSlot.SHA256))
		if prevSHA != "" && prevSHA != strings.ToLower(res.RawSHA256) {
			prevRawPath := filepath.Join(cacheDir, prevSHA+".bin")
			if _, statErr := os.Stat(prevRawPath); statErr == nil {
				patchName := fmt.Sprintf("%s-%s-to-%s.patch", m.ID, sanitizeSlug(prevSlot.Version), sanitizeSlug(m.Version))
				patchFullPath := filepath.Join(patchDir, patchName)
				var patchBytes int64
				var diffErr error
				if res.PackageType == "deskapp" || res.PackageType == "zip" {
					patchBytes, diffErr = bindiff.DiffZip(prevRawPath, rawCachePath, patchFullPath, res.Entry)
				} else {
					patchBytes, diffErr = bindiff.DiffFile(prevRawPath, rawCachePath, patchFullPath)
				}
				if diffErr != nil {
					fmt.Fprintf(os.Stderr, "  ! 生成差分补丁失败 (%s -> %s): %v（将回退全量包）\n", prevSlot.Version, m.Version, diffErr)
				} else {
					pi := updater.PatchInfo{
						FromVersion: prevSlot.Version,
						FromSHA256:  prevSHA,
						ToVersion:   m.Version,
						ToSHA256:    strings.ToLower(res.RawSHA256),
						URL:         makeURL(fmt.Sprintf("patches/%s/%s", platSlug, patchName)),
						Size:        patchBytes,
					}
					filtered := make([]updater.PatchInfo, 0, len(patches)+1)
					for _, oldP := range patches {
						if strings.EqualFold(oldP.FromSHA256, pi.FromSHA256) && strings.EqualFold(oldP.ToSHA256, pi.ToSHA256) {
							continue
						}
						filtered = append(filtered, oldP)
					}
					filtered = append(filtered, pi)
					if len(filtered) > 8 {
						filtered = filtered[len(filtered)-8:]
					}
					patches = filtered
					generatedPatch = &pi
				}
			}
		}

		relPkgURL := makeURL(fmt.Sprintf("packages/%s/%s", platSlug, dstPkgName))
		slot := updater.ReleaseInfo{
			ToolID:      m.ID,
			Platform:    res.TargetPlatform,
			Version:     m.Version,
			Changelog:   m.Changelog,
			Notes:       m.Notes,
			URL:         relPkgURL,
			Compression: res.Compressed,
			SHA256:      strings.ToLower(res.RawSHA256),
			Size:        rawSize,
			Patches:     patches,
			UpdatedAt:   feed.UpdatedAt,
		}
		if res.Compressed == "gzip" {
			slot.GzipURL = relPkgURL
			slot.GzipSize = res.UploadSize
		}
		feed.Platforms[res.TargetPlatform] = slot

		fmt.Printf("\n✓ [%s] v%s 已发布至静态更新源\n", res.TargetPlatform, m.Version)
		fmt.Printf("  全量包: %s (%.2f MB)\n", dstPkgPath, float64(res.UploadSize)/(1024*1024))
		if generatedPatch != nil {
			ratio := 0.0
			if res.UploadSize > 0 {
				ratio = float64(generatedPatch.Size) * 100.0 / float64(res.UploadSize)
			}
			fmt.Printf("  差分包: %s -> %s (%.1f KB, 仅为全量包的 %.1f%%，保留 %d 跳补丁链)\n",
				generatedPatch.FromVersion, generatedPatch.ToVersion,
				float64(generatedPatch.Size)/1024.0, ratio, len(patches))
		} else {
			fmt.Printf("  差分包: 首次基线版本（下次发版将自动生成增量差分补丁）\n")
		}
	}

	b, err := json.MarshalIndent(feed, "", "  ")
	if err != nil {
		return err
	}
	tmpFeed := feedPath + ".tmp"
	if err := os.WriteFile(tmpFeed, append(b, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpFeed, feedPath); err != nil {
		return err
	}
	fmt.Printf("  更新清单: %s\n", feedPath)
	return nil
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dir := fs.String("dir", "./release-feed", "静态更新源目录（包含 latest.json）")
	listen := fs.String("listen", "127.0.0.1:19090", "监听地址（局域网共享可填 0.0.0.0:19090）")
	_ = fs.Parse(args)

	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return err
	}

	fmt.Printf("静态增量更新源已启动: http://%s/latest.json (目录: %s)\n", *listen, absDir)
	srv := &http.Server{
		Addr:              *listen,
		Handler:           newReleaseFeedHandler(absDir),
		ReadHeaderTimeout: 10 * time.Second,
	}
	return srv.ListenAndServe()
}

func newReleaseFeedHandler(absDir string) http.Handler {
	fileServer := http.FileServer(http.Dir(absDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Never expose internal .raw-cache directory over HTTP
		if strings.Contains(r.URL.Path, "/.raw-cache") || strings.HasPrefix(r.URL.Path, "/.") {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(strings.ToLower(r.URL.Path), ".json") {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		} else if strings.Contains(r.URL.Path, "/patches/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		fileServer.ServeHTTP(w, r)
	})
}

func loadReleaseFeed(path string) releaseFeedManifest {
	raw, err := os.ReadFile(path)
	if err != nil {
		return releaseFeedManifest{Platforms: map[string]updater.ReleaseInfo{}}
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var f releaseFeedManifest
	if err := json.Unmarshal(raw, &f); err != nil {
		return releaseFeedManifest{Platforms: map[string]updater.ReleaseInfo{}}
	}
	return f
}

func copyReleaseFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func ensureRawCached(uploadFile string, isGzip bool, cachePath string) (int64, error) {
	if fi, err := os.Stat(cachePath); err == nil && fi.Size() > 0 {
		return fi.Size(), nil
	}
	in, err := os.Open(uploadFile)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	var r io.Reader = in
	if isGzip {
		gz, err := gzip.NewReader(in)
		if err != nil {
			return 0, err
		}
		defer gz.Close()
		r = gz
	}
	tmp := cachePath + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, r)
	if err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return 0, err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	return n, os.Rename(tmp, cachePath)
}

func sanitizeSlug(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "unknown"
	}
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, v)
}
