package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	EnvGatewayURL = "TOOLHUB_GATEWAY_URL"
	EnvDevToken   = "TOOLHUB_DEV_TOKEN"
	DefaultProfile = "default"
)

type Profile struct {
	GatewayURL string `json:"gateway_url"`
	Token      string `json:"token"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

type Store map[string]Profile

// DefaultPath returns ~/.toolhub/credentials.json (cross-platform).
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("无法定位用户主目录: %w", err)
	}
	return filepath.Join(home, ".toolhub", "credentials.json"), nil
}

func LoadFile(path string) (Store, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Store{}, nil
		}
		return nil, err
	}
	st := Store{}
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("解析凭证文件失败: %w", err)
	}
	return st, nil
}

func SaveProfile(path, profileName string, p Profile) error {
	if strings.TrimSpace(profileName) == "" {
		profileName = DefaultProfile
	}
	p.GatewayURL = strings.TrimRight(strings.TrimSpace(p.GatewayURL), "/")
	p.Token = strings.TrimSpace(p.Token)
	p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	st, err := LoadFile(path)
	if err != nil {
		st = Store{}
	}
	st[profileName] = p

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func DeleteProfile(path, profileName string) error {
	if strings.TrimSpace(profileName) == "" {
		profileName = DefaultProfile
	}
	st, err := LoadFile(path)
	if err != nil {
		return err
	}
	delete(st, profileName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// Resolve returns credentials in priority order:
// explicit flags > environment variables > ~/.toolhub/credentials.json[profile].
func Resolve(profileName, flagGateway, flagToken string) (Profile, string, error) {
	if strings.TrimSpace(profileName) == "" {
		profileName = DefaultProfile
	}
	var out Profile
	source := "credentials.json"

	if path, err := DefaultPath(); err == nil {
		if st, err := LoadFile(path); err == nil {
			if p, ok := st[profileName]; ok {
				out = p
			}
		}
	}

	if envGW := strings.TrimSpace(os.Getenv(EnvGatewayURL)); envGW != "" {
		out.GatewayURL = envGW
		source = "env"
	}
	if envTok := strings.TrimSpace(os.Getenv(EnvDevToken)); envTok != "" {
		out.Token = envTok
		source = "env"
	}
	if strings.TrimSpace(flagGateway) != "" {
		out.GatewayURL = flagGateway
		source = "flag"
	}
	if strings.TrimSpace(flagToken) != "" {
		out.Token = flagToken
		source = "flag"
	}

	out.GatewayURL = strings.TrimRight(strings.TrimSpace(out.GatewayURL), "/")
	out.Token = strings.TrimSpace(out.Token)
	if out.GatewayURL == "" || out.Token == "" {
		return out, source, errors.New("未配置开发者授权码：请在 ToolHub PC 端「开发者模式」点击一键配置到本机 CLI，或运行 `thdev auth --gateway <URL> --token thdev_xxx`")
	}
	return out, source, nil
}
