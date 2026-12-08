package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/licoy/quosparr/internal/netx"
	"github.com/licoy/quosparr/internal/platform"
)

const (
	agyTierTimeout   = 15 * time.Second
	agyTierExitGrace = 3 * time.Second

	acpMethodPersonal = "oauth-personal"
	acpMethodBusiness = "oauth-business"
)

// ErrAGYTierUnsupported means the CLI's ACP server does not report a plan.
var ErrAGYTierUnsupported = errors.New("gemini: Antigravity CLI does not report the plan")

// ReadAGYTier asks the CLI's ACP server ("agy acp") which plan its saved
// sign-in has: initialize, then authenticate with method, whose response
// carries the plan in _meta.antigravity.tier. The server must announce that
// capability in its initialize response, otherwise nothing is authenticated.
func ReadAGYTier(ctx context.Context, path, method string) (Tier, error) {
	if !filepath.IsAbs(path) || method == "" {
		return Tier{}, ErrAGYUnavailable
	}
	network, err := netx.Resolve(ctx)
	if err != nil {
		return Tier{}, err
	}
	parentCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, agyTierTimeout)
	defer cancel()
	bridge, err := network.StartProxyBridge(ctx)
	if err != nil {
		return Tier{}, err
	}
	defer func() { _ = bridge.Close() }()
	cmd := exec.Command(path, "acp")
	platform.HideConsoleWindow(cmd)
	cmd.WaitDelay = time.Second
	cmd.Env = agyEnv(cmd.Environ(), bridge.Env())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return Tier{}, ErrAGYUnavailable
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return Tier{}, ErrAGYUnavailable
	}
	proc, err := startAGYProcess(ctx, cmd)
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		if ctx.Err() != nil {
			return Tier{}, ctx.Err()
		}
		return Tier{}, ErrAGYUnavailable
	}
	tier, err := acpTierExchange(stdin, json.NewDecoder(io.LimitReader(stdout, agyOutputLimit)), method)
	// Closing stdin ends the server; one that lingers is stopped shortly after.
	_ = stdin.Close()
	stop := time.AfterFunc(agyTierExitGrace, proc.Kill)
	_ = proc.Wait()
	stop.Stop()
	if ctx.Err() != nil {
		if parentCtx.Err() == nil {
			if proxyErr := bridge.Err(); proxyErr != nil {
				return Tier{}, proxyErr
			}
		}
		return Tier{}, ctx.Err()
	}
	if err != nil && parentCtx.Err() == nil && !errors.Is(err, ErrAuthenticationRequired) && !errors.Is(err, ErrAGYTierUnsupported) && !errors.Is(err, ErrAGYUnavailable) {
		if proxyErr := bridge.Err(); proxyErr != nil {
			return Tier{}, proxyErr
		}
	}
	return tier, err
}

type acpMessage struct {
	ID     *int            `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func acpTierExchange(w io.Writer, r *json.Decoder, method string) (Tier, error) {
	ready, err := acpCall(w, r, 1, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}})
	if err != nil {
		return Tier{}, err
	}
	var caps struct {
		AgentCapabilities struct {
			Meta struct {
				Antigravity struct {
					Tier bool `json:"tier"`
				} `json:"antigravity"`
			} `json:"_meta"`
		} `json:"agentCapabilities"`
	}
	if json.Unmarshal(ready, &caps) != nil {
		return Tier{}, ErrQuotaParse
	}
	if !caps.AgentCapabilities.Meta.Antigravity.Tier {
		return Tier{}, ErrAGYTierUnsupported
	}
	auth, err := acpCall(w, r, 2, "authenticate", map[string]any{"methodId": method})
	if err != nil {
		return Tier{}, err
	}
	var result struct {
		Meta struct {
			Antigravity struct {
				Tier *struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"tier"`
			} `json:"antigravity"`
		} `json:"_meta"`
	}
	if json.Unmarshal(auth, &result) != nil {
		return Tier{}, ErrQuotaParse
	}
	reported := result.Meta.Antigravity.Tier
	if reported == nil || trimSpace(reported.ID) == "" {
		return Tier{}, ErrAGYTierUnsupported
	}
	return ResolveTier(reported.ID, reported.Name, "", ""), nil
}

// acpCall sends one JSON-RPC request and returns its result, skipping the
// server's notifications. Error messages never leave this function.
func acpCall(w io.Writer, r *json.Decoder, id int, method string, params any) (json.RawMessage, error) {
	request, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(append(request, '\n')); err != nil {
		return nil, ErrAGYQuota
	}
	for {
		var message acpMessage
		if err := r.Decode(&message); err != nil {
			return nil, ErrAGYQuota
		}
		if message.ID == nil || *message.ID != id || message.Method != "" {
			continue
		}
		if message.Error != nil {
			if agyAuthRequired(message.Error.Message) {
				return nil, ErrAuthenticationRequired
			}
			return nil, ErrAGYQuota
		}
		return message.Result, nil
	}
}

// agyACPMethod picks the ACP sign-in method for the plan request without
// changing the CLI's saved ACP choice: a saved Google method is reused, any
// other saved method means the plan would not describe the official login,
// and with nothing saved a consumer login uses the personal method. "" means
// the plan is not requested.
func agyACPMethod(geminiHome, authMethod string) string {
	if geminiHome == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(geminiHome, "antigravity-cli", "cache", "acp-auth-state.json"))
	if err == nil {
		var state struct {
			MethodID string `json:"methodId"`
		}
		if json.Unmarshal(data, &state) != nil {
			return ""
		}
		switch state.MethodID {
		case acpMethodPersonal, acpMethodBusiness:
			return state.MethodID
		}
		return ""
	}
	if !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if method := trimSpace(authMethod); method == "" || method == authMethodConsumer {
		return acpMethodPersonal
	}
	return ""
}
