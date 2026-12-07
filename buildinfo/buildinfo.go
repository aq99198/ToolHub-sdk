package buildinfo

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
)

// Build-time injectable metadata via -ldflags.
var (
	AppID     = "toolhub-applet"
	AppName   = "ToolHub Applet"
	Version   = "0.1.0"
	Commit    = "dev"
	BuildTime = "unknown"
)

type Info struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"build_time"`
	GoVersion string `json:"go_version"`
	Platform  string `json:"platform"`
}

func Current(id, name, version string) Info {
	if id == "" {
		id = AppID
	}
	if name == "" {
		name = AppName
	}
	if version == "" {
		version = Version
	}
	return Info{
		ID:        id,
		Name:      name,
		Version:   version,
		Commit:    Commit,
		BuildTime: BuildTime,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
}

func (i Info) FormatText() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s)\n", i.Name, i.ID)
	fmt.Fprintf(&b, "Version:    %s\n", i.Version)
	fmt.Fprintf(&b, "Commit:     %s\n", i.Commit)
	fmt.Fprintf(&b, "BuildTime:  %s\n", i.BuildTime)
	fmt.Fprintf(&b, "GoVersion:  %s (%s)\n", i.GoVersion, i.Platform)
	return b.String()
}

func (i Info) FormatJSON() string {
	b, _ := json.MarshalIndent(i, "", "  ")
	return string(b) + "\n"
}

// HandleVersionFlag checks os.Args for -version / --version / -V (with optional -json).
// Works even for -H=windowsgui executables by attaching to the parent console when needed.
func HandleVersionFlag(id, name, version string) bool {
	wantVersion := false
	wantJSON := false
	for _, arg := range os.Args[1:] {
		switch arg {
		case "-version", "--version", "-V":
			wantVersion = true
		case "-json", "--json":
			wantJSON = true
		}
	}
	if !wantVersion {
		return false
	}

	info := Current(id, name, version)
	out := info.FormatText()
	if wantJSON {
		out = info.FormatJSON()
	}
	writeConsoleOutput(out)
	return true
}
