package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/licoy/quosparr/internal/netx"
)

// fakeACP answers initialize and authenticate the way agy's ACP server does.
// It records the authenticate request in <dir>/auth when dir is set.
func fakeACP(t *testing.T, dir, initResult, authReply string) string {
	t.Helper()
	return fakeAGY(t, `
[ "$*" = "acp" ] || exit 2
[ -z "${AGY_ADC_AUTH}${GEMINI_API_KEY}${ANTIGRAVITY_GEMINI_DIR}" ] || exit 3
[ "${AGY_CLI_DISABLE_AUTO_UPDATE}" = "true" ] || exit 3
IFS= read -r line || exit 4
printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{}}'
printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":`+initResult+`}'
IFS= read -r line || exit 0
[ -z "`+dir+`" ] || printf '%s' "$line" > "`+dir+`/auth"
printf '%s\n' '`+authReply+`'
IFS= read -r line
exit 0`)
}

const (
	acpInitWithTier    = `{"protocolVersion":1,"agentCapabilities":{"_meta":{"antigravity":{"tier":true}}}}`
	acpInitWithoutTier = `{"protocolVersion":1,"agentCapabilities":{}}`
	acpAuthUltra       = `{"jsonrpc":"2.0","id":2,"result":{"_meta":{"antigravity":{"tier":{"name":"Google AI Ultra","id":"g1-ultra-tier","upgradeUri":""}}}}}`
)

func TestReadAGYTierReadsPlanFromAuthenticate(t *testing.T) {
	t.Setenv("AGY_ADC_AUTH", "true")
	t.Setenv("GEMINI_API_KEY", "synthetic-value")
	t.Setenv("ANTIGRAVITY_GEMINI_DIR", t.TempDir())
	t.Setenv("agy_cli_disable_auto_update", "false")
	dir := t.TempDir()
	path := fakeACP(t, dir, acpInitWithTier, acpAuthUltra)
	tier, err := ReadAGYTier(context.Background(), path, acpMethodBusiness)
	if err != nil || tier != (Tier{Kind: TierUltra, ID: "g1-ultra-tier", Name: "Google AI Ultra"}) {
		t.Fatalf("tier = %+v, err = %v", tier, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "auth"))
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params struct {
			MethodID string `json:"methodId"`
		} `json:"params"`
	}
	if json.Unmarshal(raw, &request) != nil || request.ID != 2 || request.Method != "authenticate" || request.Params.MethodID != acpMethodBusiness {
		t.Fatalf("authenticate request = %s", raw)
	}
}

func TestReadAGYTierWithoutCapabilityDoesNotAuthenticate(t *testing.T) {
	dir := t.TempDir()
	path := fakeACP(t, dir, acpInitWithoutTier, acpAuthUltra)
	if _, err := ReadAGYTier(context.Background(), path, acpMethodPersonal); !errors.Is(err, ErrAGYTierUnsupported) {
		t.Fatalf("error = %v, want ErrAGYTierUnsupported", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "auth")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("authenticate was sent: %v", err)
	}
}

func TestReadAGYTierFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		reply string
		err   error
	}{
		"no plan":        {`{"jsonrpc":"2.0","id":2,"result":{}}`, ErrAGYTierUnsupported},
		"sign in":        {`{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"Authentication required"}}`, ErrAuthenticationRequired},
		"generic error":  {`{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"token=private"}}`, ErrAGYQuota},
		"not JSON":       {`token=private`, ErrAGYQuota},
		"malformed plan": {`{"jsonrpc":"2.0","id":2,"result":{"_meta":{"antigravity":{"tier":"ultra"}}}}`, ErrQuotaParse},
	} {
		t.Run(name, func(t *testing.T) {
			path := fakeACP(t, "", acpInitWithTier, tc.reply)
			_, err := ReadAGYTier(context.Background(), path, acpMethodPersonal)
			if !errors.Is(err, tc.err) || strings.Contains(err.Error(), "private") {
				t.Fatalf("error = %v, want %v", err, tc.err)
			}
		})
	}
	t.Run("relative path or no method", func(t *testing.T) {
		if _, err := ReadAGYTier(context.Background(), "agy", acpMethodPersonal); !errors.Is(err, ErrAGYUnavailable) {
			t.Fatalf("error = %v", err)
		}
		if _, err := ReadAGYTier(context.Background(), fakeACP(t, "", acpInitWithTier, acpAuthUltra), ""); !errors.Is(err, ErrAGYUnavailable) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("context deadline", func(t *testing.T) {
		path := fakeAGY(t, `exec /bin/sleep 5`)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if _, err := ReadAGYTier(ctx, path, acpMethodPersonal); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want context.DeadlineExceeded", err)
		}
	})
	t.Run("lingering server", func(t *testing.T) {
		path := fakeAGY(t, `
IFS= read -r line
printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":`+acpInitWithTier+`}'
IFS= read -r line
printf '%s\n' '`+acpAuthUltra+`'
exec /bin/sleep 30`)
		started := time.Now()
		tier, err := ReadAGYTier(context.Background(), path, acpMethodPersonal)
		if err != nil || tier.Kind != TierUltra || time.Since(started) > agyTierTimeout {
			t.Fatalf("tier = %+v, err = %v after %s", tier, err, time.Since(started))
		}
	})
}

func TestAGYACPMethodKeepsSavedChoice(t *testing.T) {
	write := func(t *testing.T, content string) string {
		t.Helper()
		home := t.TempDir()
		if content != "" {
			path := filepath.Join(home, "antigravity-cli", "cache", "acp-auth-state.json")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return home
	}
	for name, tc := range map[string]struct {
		state, authMethod, want string
	}{
		"nothing saved, consumer": {"", "consumer", acpMethodPersonal},
		"nothing saved, unset":    {"", "", acpMethodPersonal},
		"nothing saved, other":    {"", "enterprise", ""},
		"saved personal":          {`{"methodId":"oauth-personal"}`, "enterprise", acpMethodPersonal},
		"saved business":          {`{"methodId":"oauth-business"}`, "consumer", acpMethodBusiness},
		"saved API key":           {`{"methodId":"gemini-api-key"}`, "consumer", ""},
		"unreadable state":        {`{`, "consumer", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := agyACPMethod(write(t, tc.state), tc.authMethod); got != tc.want {
				t.Fatalf("method = %q, want %q", got, tc.want)
			}
		})
	}
	if got := agyACPMethod("", "consumer"); got != "" {
		t.Fatalf("method without a data directory = %q", got)
	}
}

func TestReadAGYTierInjectsProxyBridgeAndRespectsBlock(t *testing.T) {
	t.Setenv("https_proxy", "http://127.0.0.1:1")
	t.Setenv("http_proxy", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "socks5://127.0.0.1:1")
	t.Setenv("no_proxy", "*")

	path := fakeAGY(t, `
[ "$*" = "acp" ] || exit 2
[ -z "${https_proxy}${http_proxy}${ALL_PROXY}${no_proxy}" ] || exit 3
case "${HTTPS_PROXY}" in
  http://quosparr:*@127.0.0.1:*) ;;
  *) exit 4 ;;
esac
[ "${HTTP_PROXY}" = "${HTTPS_PROXY}" ] || exit 5
[ "${NO_PROXY}" = "127.0.0.1,localhost,::1" ] || exit 6
IFS= read -r line || exit 7
printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":`+acpInitWithTier+`}'
IFS= read -r line || exit 8
printf '%s\n' '`+acpAuthUltra+`'
IFS= read -r line
exit 0`)

	tier, err := ReadAGYTier(context.Background(), path, acpMethodPersonal)
	if err != nil || tier.Kind != TierUltra {
		t.Fatalf("tier = %+v, err = %v", tier, err)
	}

	netx.Block(netx.ErrCredentialsUnavailable)
	defer netx.Configure(netx.SystemContext())
	marker := filepath.Join(t.TempDir(), "ran")
	blockedPath := fakeAGY(t, `printf 'ran' > "`+marker+`"; exit 0`)
	if _, err := ReadAGYTier(context.Background(), blockedPath, acpMethodPersonal); !errors.Is(err, netx.ErrCredentialsUnavailable) {
		t.Fatalf("error = %v, want netx.ErrCredentialsUnavailable", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("agy acp was executed while netx was blocked: %v", err)
	}
}
