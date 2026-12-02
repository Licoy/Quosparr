package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/licoy/quosparr/internal/platform"
)

const (
	// SourceAGY identifies a snapshot from Antigravity CLI's usage command.
	SourceAGY = "agy"

	// 1.1.11 added read-only print-mode /usage. Require the session settings
	// override verified since 1.5.8 to keep /usage out of model prompts.
	// 1.5.22 added a dedicated subcommand with the same output.
	agyPrintUsageVersion = "1.5.8"
	agyUsageVersion      = "1.5.22"
	agyOutputLimit       = 128 << 10
)

var (
	// ErrAGYUnavailable means a supported agy binary could not be invoked.
	ErrAGYUnavailable = errors.New("gemini: Antigravity CLI is missing or does not support quota lookup")
	// ErrAGYQuota means the CLI failed to read quota.
	ErrAGYQuota = errors.New("gemini: Antigravity CLI quota lookup failed")
)

var agyVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// AGYPath finds the installed Antigravity CLI independently of the GUI PATH.
func AGYPath(home string) string {
	paths := []string{filepath.Join(home, ".local", "bin", "agy")}
	name := "agy"
	if runtime.GOOS == "windows" {
		local := firstNonEmpty(os.Getenv("LOCALAPPDATA"), filepath.Join(home, "AppData", "Local"))
		name = "agy.exe"
		paths = []string{filepath.Join(local, "agy", "bin", name)}
	} else {
		paths = append(paths, "/usr/local/bin/agy")
		if runtime.GOOS == "darwin" {
			paths = append(paths, "/opt/homebrew/bin/agy")
		}
	}
	paths = append(paths, name)
	for _, candidate := range paths {
		path, err := exec.LookPath(candidate)
		if err == nil && filepath.IsAbs(path) && (runtime.GOOS != "windows" || strings.EqualFold(filepath.Ext(path), ".exe")) {
			return path
		}
	}
	return ""
}

// ReadAGYQuota reads quota from the CLI using its existing official login.
func ReadAGYQuota(ctx context.Context, path string, now time.Time) (QuotaSnapshot, error) {
	if !filepath.IsAbs(path) {
		return QuotaSnapshot{}, ErrAGYUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, quotaTimeout)
	defer cancel()
	raw, err := runAGY(ctx, path, "--version")
	if err != nil {
		return QuotaSnapshot{}, err
	}
	version := strings.TrimPrefix(strings.TrimSpace(string(raw)), "v")
	if !agyVersionPattern.MatchString(version) || compareVersions(version, agyPrintUsageVersion) < 0 {
		return QuotaSnapshot{}, ErrAGYUnavailable
	}
	args := []string{"usage", "--output-format", "json"}
	if compareVersions(version, agyUsageVersion) < 0 {
		// Explicitly enable slash commands for this invocation, including when
		// the persisted setting turns them off. Unsupported flags fail at startup.
		args = []string{"--settings", `{"disableSlashCommands":false}`, "-p", "/usage", "--output-format", "json"}
	}
	raw, err = runAGY(ctx, path, args...)
	if err != nil {
		return QuotaSnapshot{}, err
	}
	return parseAGYQuota(raw, now)
}

func runAGY(ctx context.Context, path string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	platform.HideConsoleWindow(cmd)
	cmd.WaitDelay = time.Second
	cmd.Env = slices.DeleteFunc(cmd.Environ(), agyAuthEnv)
	var stdout, stderr agyOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if agyAuthRequired(stderr.data.String()) || agyAuthRequired(stdout.data.String()) {
		return nil, ErrAuthenticationRequired
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
			return nil, ErrAGYUnavailable
		}
		// A failing process can still emit the standard JSON error envelope.
		var result agyQuotaResult
		if json.Unmarshal(stdout.data.Bytes(), &result) == nil && result.Status == "ERROR" && agyAuthRequired(result.Error) {
			return nil, ErrAuthenticationRequired
		}
		return nil, ErrAGYQuota
	}
	return stdout.data.Bytes(), nil
}

// The quota is attributed to the saved Google sign-in. Avoid letting process
// environment overrides select a different account or move its credential store.
func agyAuthEnv(variable string) bool {
	name, _, _ := strings.Cut(variable, "=")
	switch strings.ToUpper(name) {
	case "AGY_ADC_AUTH", "GEMINI_API_KEY", "ANTIGRAVITY_GEMINI_DIR":
		return true
	}
	return false
}

func agyAuthRequired(message string) bool {
	for line := range strings.Lines(message) {
		line = strings.TrimPrefix(strings.TrimSpace(line), "Error: ")
		if line == "Authentication required" || line == "authentication required. Run 'agy' to log in, then retry." ||
			strings.HasPrefix(line, "Authentication required. Please visit the URL to log in:") {
			return true
		}
	}
	return false
}

type agyOutput struct{ data bytes.Buffer }

func (b *agyOutput) Write(p []byte) (int, error) {
	if len(p) > agyOutputLimit-b.data.Len() {
		return 0, ErrAGYQuota
	}
	return b.data.Write(p)
}

type agyQuotaResult struct {
	Status   string `json:"status"`
	Error    string `json:"error"`
	NumTurns int    `json:"num_turns"`
	Command  struct {
		Name string `json:"name"`
		Data struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					ID                string  `json:"id"`
					Name              string  `json:"name"`
					Window            string  `json:"window"`
					RemainingFraction float64 `json:"remaining_fraction"`
					ResetTime         string  `json:"reset_time"`
					Disabled          bool    `json:"disabled"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func parseAGYQuota(data []byte, now time.Time) (QuotaSnapshot, error) {
	var result agyQuotaResult
	if json.Unmarshal(data, &result) != nil {
		return QuotaSnapshot{}, ErrQuotaParse
	}
	if result.Status == "ERROR" {
		if agyAuthRequired(result.Error) {
			return QuotaSnapshot{}, ErrAuthenticationRequired
		}
		return QuotaSnapshot{}, ErrAGYQuota
	}
	if result.Status != "SUCCESS" || result.Command.Name != "usage" || result.NumTurns != 0 {
		return QuotaSnapshot{}, ErrQuotaParse
	}
	snapshot := QuotaSnapshot{Tier: Tier{Kind: TierUnknown}, Source: SourceAGY, UpdatedAt: now}
	for _, group := range result.Command.Data.Groups {
		for _, item := range group.Buckets {
			if item.Disabled {
				continue
			}
			id := trimSpace(item.ID)
			if id == "" || item.RemainingFraction < 0 || item.RemainingFraction > 1 {
				return QuotaSnapshot{}, ErrQuotaParse
			}
			reset := parseResetTime(item.ResetTime)
			if item.ResetTime != "" && reset == nil {
				return QuotaSnapshot{}, ErrQuotaParse
			}
			if reset != nil && reset.Unix() == 0 {
				reset = nil // agy uses the Unix epoch when there is no active reset timer.
			}
			bucket := bucketFrom(id, trimSpace(group.Name), trimSpace(item.Name), item.RemainingFraction, reset)
			bucket.Window = firstNonEmpty(item.Window, bucket.Window)
			snapshot.Buckets = append(snapshot.Buckets, bucket)
		}
	}
	if len(snapshot.Buckets) == 0 {
		return QuotaSnapshot{}, ErrQuotaParse
	}
	return snapshot, nil
}
