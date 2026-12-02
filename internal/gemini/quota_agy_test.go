package gemini

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const sampleAGYUsage = `{
  "conversation_id":"", "status":"SUCCESS", "response":"", "duration_seconds":0, "num_turns":0,
  "command":{"name":"usage","data":{"description":"","groups":[
    {"name":"Gemini Models","buckets":[
      {"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.9323641657829285,"reset_time":"2026-12-08T06:03:55Z"},
      {"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.7691792845726013,"reset_time":"2026-12-01T11:03:55Z"}]},
    {"name":"Claude and GPT models","buckets":[
      {"id":"3p-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":1,"reset_time":"1970-01-01T00:00:00Z"},
      {"id":"3p-5h","name":"Five Hour Limit Remaining","window":"5h","disabled":true}]},
    {"name":"Gemini 4 Argon","buckets":[
      {"id":"gemini-argon-wtu-weekly","name":"Weekly Limit Remaining","window":"weekly","reset_time":"2026-12-08T06:03:55Z"}]}
  ]}}}`

func TestParseAGYQuota(t *testing.T) {
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	snapshot, err := parseAGYQuota([]byte(sampleAGYUsage), now)
	if err != nil || snapshot.Source != SourceAGY || snapshot.Tier.Kind != TierUnknown || !snapshot.UpdatedAt.Equal(now) {
		t.Fatalf("snapshot = %+v, err = %v", snapshot, err)
	}
	buckets := snapshot.Buckets
	if len(buckets) != 4 {
		t.Fatalf("buckets = %+v", buckets)
	}
	target := time.Date(2026, 12, 8, 6, 3, 55, 0, time.UTC)
	if bucket := buckets[0]; bucket.Family != FamilyGemini || bucket.Window != WindowWeekly || bucket.Group != "Gemini Models" ||
		bucket.DisplayName != "Weekly Limit Remaining" || bucket.RemainingFraction != 0.9323641657829285 ||
		bucket.ResetAt == nil || !bucket.ResetAt.Equal(target) {
		t.Fatalf("Gemini weekly bucket = %+v", bucket)
	}
	if buckets[1].Window != WindowFiveHour || buckets[2].Family != FamilyClaude || buckets[2].ResetAt != nil ||
		buckets[3].Family != FamilyArgon || buckets[3].RemainingFraction != 0 {
		t.Fatalf("5-hour, Claude, or exhausted Argon bucket was misread: %+v", buckets)
	}
}

func TestParseAGYQuotaRejectsInvalidResults(t *testing.T) {
	for name, tc := range map[string]struct {
		raw string
		err error
	}{
		"invalid JSON":      {`{"unfinished":`, ErrQuotaParse},
		"model response":    {`{"status":"SUCCESS","num_turns":1,"response":"57%"}`, ErrQuotaParse},
		"no quota":          {`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[]}}}`, ErrQuotaParse},
		"negative fraction": {strings.Replace(sampleAGYUsage, `0.9323641657829285`, `-1`, 1), ErrQuotaParse},
		"bad reset time":    {strings.Replace(sampleAGYUsage, `2026-12-08T06:03:55Z`, `tomorrow`, 1), ErrQuotaParse},
		"authentication":    {`{"status":"ERROR","error":"Authentication required"}`, ErrAuthenticationRequired},
		"generic error":     {`{"status":"ERROR","error":"token=private"}`, ErrAGYQuota},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseAGYQuota([]byte(tc.raw), time.Time{})
			if !errors.Is(err, tc.err) {
				t.Fatalf("error = %v, want %v", err, tc.err)
			}
		})
	}
}

func TestAGYPathFindsDefaultInstallWithoutPATH(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", "")
	t.Setenv("LOCALAPPDATA", "")
	path := filepath.Join(home, ".local", "bin", "agy")
	if runtime.GOOS == "windows" {
		path = filepath.Join(home, "AppData", "Local", "agy", "bin", "agy.exe")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if found := AGYPath(home); found != path {
		t.Fatalf("AGYPath = %q, want %q", found, path)
	}
}

func TestReadAGYQuotaUsesReadOnlyCommand(t *testing.T) {
	t.Setenv("AGY_ADC_AUTH", "true")
	t.Setenv("GEMINI_API_KEY", "synthetic-value")
	t.Setenv("ANTIGRAVITY_GEMINI_DIR", t.TempDir())
	for _, tc := range []struct {
		version string
		args    string
	}{
		{"1.5.21", `--settings {"disableSlashCommands":false} -p /usage --output-format json`},
		{"1.5.22", `usage --output-format json`},
	} {
		t.Run(tc.version, func(t *testing.T) {
			path := fakeAGY(t, `
if [ "$#" -eq 1 ] && [ "$1" = "--version" ]; then
  printf '%s\n' '`+tc.version+`'
  exit 0
fi
if [ "$*" != '`+tc.args+`' ] || [ -n "${AGY_ADC_AUTH}${GEMINI_API_KEY}${ANTIGRAVITY_GEMINI_DIR}" ]; then
  exit 1
fi
/bin/cat <<'JSON'
`+sampleAGYUsage+`
JSON`)
			snapshot, err := ReadAGYQuota(context.Background(), path, time.Now())
			if err != nil || len(snapshot.Buckets) != 4 {
				t.Fatalf("snapshot = %+v, err = %v", snapshot, err)
			}
		})
	}
}

func TestReadAGYQuotaRejectsOldVersionBeforeUsage(t *testing.T) {
	for _, version := range []string{"1.1.10", "1.1.11", "1.5.7"} {
		t.Run(version, func(t *testing.T) {
			path := fakeAGY(t, `
if [ "$#" -eq 1 ] && [ "$1" = "--version" ]; then
  printf '%s\n' '`+version+`'
  exit 0
fi
exit 9`)
			if _, err := ReadAGYQuota(context.Background(), path, time.Now()); !errors.Is(err, ErrAGYUnavailable) {
				t.Fatalf("error = %v, want ErrAGYUnavailable", err)
			}
		})
	}
}

func TestReadAGYQuotaBoundsAndSanitizesCLI(t *testing.T) {
	t.Run("context deadline", func(t *testing.T) {
		path := fakeAGY(t, `exec /bin/sleep 5`)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if _, err := ReadAGYQuota(ctx, path, time.Now()); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want context.DeadlineExceeded", err)
		}
	})
	t.Run("output limit", func(t *testing.T) {
		path := fakeAGY(t, `exec /usr/bin/head -c 262144 /dev/zero`)
		if _, err := ReadAGYQuota(context.Background(), path, time.Now()); !errors.Is(err, ErrAGYQuota) {
			t.Fatalf("error = %v, want ErrAGYQuota", err)
		}
	})
	t.Run("CLI error", func(t *testing.T) {
		path := fakeAGY(t, `printf '%s\n' 'token=private' >&2; exit 1`)
		if _, err := ReadAGYQuota(context.Background(), path, time.Now()); !errors.Is(err, ErrAGYQuota) || strings.Contains(err.Error(), "private") {
			t.Fatalf("error = %v, want sanitized ErrAGYQuota", err)
		}
	})
	t.Run("sign in required", func(t *testing.T) {
		path := fakeAGY(t, `
if [ "$1" = "--version" ]; then
  printf '1.5.21\n'
  exit 0
fi
printf '%s\n' "Error: authentication required. Run 'agy' to log in, then retry." >&2
exit 1`)
		if _, err := ReadAGYQuota(context.Background(), path, time.Now()); !errors.Is(err, ErrAuthenticationRequired) {
			t.Fatalf("error = %v, want ErrAuthenticationRequired", err)
		}
	})
}

func fakeAGY(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake agy uses a POSIX executable script")
	}
	path := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}
