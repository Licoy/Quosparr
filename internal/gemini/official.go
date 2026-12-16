package gemini

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/licoy/quosparr/internal/platform"
)

// Official mirror files under the user's home.
const (
	officialDirName     = ".gemini"
	officialTokenFile   = "jetski-standalone-oauth-token"
	officialCLIDirName  = "antigravity-cli"
	officialCLITokenRel = "antigravity-oauth-token"
	officialFilePerm    = 0o600
)

// OfficialFiles lists all credential files for the presence check.
func OfficialFiles(home string) []string {
	return append(legacyOfficialFiles(home), unifiedOfficialFile(home))
}

func unifiedOfficialFile(home string) string {
	return filepath.Join(home, officialDirName, officialCLIDirName, officialCLITokenRel+"-unified")
}

func legacyOfficialFiles(home string) []string {
	dir := filepath.Join(home, officialDirName)
	return []string{
		filepath.Join(dir, officialTokenFile),
		filepath.Join(dir, officialCLIDirName, officialCLITokenRel),
	}
}

// OfficialCredentials selects the official login for each read or write.
type OfficialCredentials struct {
	Keychain func(account string) Keychain
	home     string
	fileOnly bool
}

// DefaultOfficialCredentials is the system keychain plus the files of home.
func DefaultOfficialCredentials(home string) *OfficialCredentials {
	return &OfficialCredentials{Keychain: SystemKeychain, home: home, fileOnly: agyFileStorage()}
}

func agyFileStorage() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE"))) {
	case "1", "true":
		return true
	}
	if runtime.GOOS != "linux" {
		return false
	}
	for _, name := range []string{"WSL_DISTRO_NAME", "WSL_INTEROP", "SSH_CONNECTION", "SSH_TTY", "SSH_CLIENT"} {
		if os.Getenv(name) != "" {
			return true
		}
	}
	if release, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil && strings.Contains(strings.ToLower(string(release)), "microsoft") {
		return true
	}
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return false
	}
	_, err := os.Stat(filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "bus"))
	return errors.Is(err, os.ErrNotExist)
}

// A write keeps its selected targets through verification and rollback,
// even if agy changes its session marker in the meantime.
type officialTarget struct {
	keychain Keychain
	files    []string
}

func (o *OfficialCredentials) target() (officialTarget, error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("AGY_UNIFIED_LOGIN"))) {
	case "", "1", "true", "on":
		unified := unifiedOfficialFile(o.home)
		marker := filepath.Join(o.home, officialDirName, "antigravity-unified-session")
		if o.fileOnly {
			marker = unified + "-session"
		}
		_, err := os.Stat(marker)
		switch {
		case err == nil:
			target := officialTarget{files: []string{unified}}
			if !o.fileOnly {
				target.keychain = o.Keychain(keychainUnifiedAccount)
			}
			return target, nil
		case !errors.Is(err, os.ErrNotExist):
			return officialTarget{}, &AccountIOError{Message: "Unable to check the Antigravity session marker.", Cause: err}
		}
	}
	return officialTarget{keychain: o.Keychain(KeychainAccount), files: legacyOfficialFiles(o.home)}, nil
}

// Load returns the official credential JSON: the keychain item, else the
// first mirror file that exists. When the keychain fails and no file exists,
// the keychain error is returned.
func (o *OfficialCredentials) Load(ctx context.Context) ([]byte, error) {
	target, err := o.target()
	if err != nil {
		return nil, err
	}
	return target.Load(ctx)
}

func (o officialTarget) loadKeychain(ctx context.Context) ([]byte, error) {
	if o.keychain == nil {
		return nil, ErrOfficialCredentialMissing
	}
	return o.keychain.Load(ctx)
}

func (o officialTarget) Load(ctx context.Context) ([]byte, error) {
	data, keyErr := o.loadKeychain(ctx)
	if keyErr == nil {
		return data, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	for _, path := range o.files {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, &AccountIOError{Message: "Unable to read the Antigravity credential file.", Cause: err}
		}
		return bytes.TrimSpace(data), nil
	}
	return nil, keyErr
}

// officialState is the previous content of every official target.
type officialState struct {
	keychain    []byte
	hadKeychain bool
	files       []fileState
}

type fileState struct {
	path string
	data []byte
}

func (o officialTarget) capture(ctx context.Context) (officialState, error) {
	var st officialState
	data, err := o.loadKeychain(ctx)
	switch {
	case err == nil:
		st.keychain, st.hadKeychain = data, true
	case errors.Is(err, ErrOfficialCredentialMissing):
	case errors.Is(err, ErrOfficialCredentialMalformed):
		// An unreadable item is overwritten; it cannot be put back as is.
		st.hadKeychain = false
	default:
		return officialState{}, err
	}
	for _, path := range o.files {
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			st.files = append(st.files, fileState{path: path, data: data})
		case errors.Is(err, os.ErrNotExist):
			continue
		default:
			return officialState{}, &AccountIOError{Message: "Unable to read the Antigravity credential file.", Cause: err}
		}
	}
	if o.keychain == nil && len(st.files) == 0 {
		return officialState{}, ErrOfficialCredentialMissing
	}
	return st, nil
}

// Install writes data to the selected keychain item and existing files,
// and reads each back. On failure everything is restored; a failed restore
// is a *PartialWriteError.
func (o *OfficialCredentials) Install(ctx context.Context, data []byte) error {
	target, err := o.target()
	if err != nil {
		return err
	}
	return target.Install(ctx, data)
}

func (o officialTarget) Install(ctx context.Context, data []byte) error {
	if _, err := ParseCredential(data); err != nil {
		return err
	}
	st, err := o.capture(ctx)
	if err != nil {
		return err
	}
	return o.installOver(ctx, data, st)
}

func (o officialTarget) installOver(ctx context.Context, data []byte, st officialState) error {
	err := o.write(ctx, data, st)
	if err == nil {
		return nil
	}
	if rbErr := o.restore(context.WithoutCancel(ctx), st); rbErr != nil {
		return &PartialWriteError{Message: "The Antigravity credential could not be restored.", Cause: errors.Join(err, rbErr)}
	}
	return err
}

func writeKeychain(ctx context.Context, kc Keychain, data []byte) error {
	if err := kc.Save(ctx, data); err != nil {
		return err
	}
	got, err := kc.Load(ctx)
	if err != nil {
		return errors.Join(ErrKeychainVerify, err)
	}
	if !bytes.Equal(bytes.TrimSpace(got), bytes.TrimSpace(data)) {
		return ErrKeychainVerify
	}
	return nil
}

func (o officialTarget) write(ctx context.Context, data []byte, st officialState) error {
	if o.keychain != nil {
		if err := writeKeychain(ctx, o.keychain, data); err != nil {
			return err
		}
	}
	for _, f := range st.files {
		if err := writeOfficialFile(f.path, data); err != nil {
			return err
		}
	}
	return nil
}

// restore puts every target back and verifies it.
func (o officialTarget) restore(ctx context.Context, st officialState) error {
	var errs []error
	if kc := o.keychain; kc != nil {
		if st.hadKeychain {
			errs = append(errs, writeKeychain(ctx, kc, st.keychain))
		} else if err := kc.Remove(ctx); err != nil {
			errs = append(errs, err)
		} else if _, err := kc.Load(ctx); !errors.Is(err, ErrOfficialCredentialMissing) {
			errs = append(errs, ErrKeychainVerify)
		}
	}
	for _, f := range st.files {
		if current, err := os.ReadFile(f.path); err == nil && bytes.Equal(current, f.data) {
			continue
		}
		if err := platform.WriteFileAtomic(f.path, f.data, officialFilePerm); err != nil {
			errs = append(errs, err)
			continue
		}
		if current, err := os.ReadFile(f.path); err != nil || !bytes.Equal(current, f.data) {
			errs = append(errs, errors.New("gemini: credential file rollback mismatch"))
		}
	}
	return errors.Join(errs...)
}

func writeOfficialFile(path string, data []byte) error {
	if err := platform.WriteFileAtomic(path, data, officialFilePerm); err != nil {
		return &AccountIOError{Message: "Unable to write the Antigravity credential file.", Cause: err}
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		return &AccountIOError{Message: "Antigravity credential file verification failed.", Cause: err}
	}
	return nil
}
