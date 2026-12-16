package gemini

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestOfficialUnifiedSessionSelectsOnlyMatchingCredentials(t *testing.T) {
	env := newTestEnv(t)
	official := env.store.Official
	ctx := context.Background()
	legacy := credJSON(t, "old", "r0", "", testNow)
	env.keychain.data, env.keychain.has = legacy, true
	for _, path := range legacyOfficialFiles(env.home) {
		writeFile(t, path, legacy)
	}
	dir := filepath.Join(env.home, ".gemini")
	file := filepath.Join(dir, "antigravity-cli", "antigravity-oauth-token-unified")
	writeFile(t, file+"-session", nil)
	if got, err := official.Load(ctx); err != nil || !sameJSON(got, legacy) {
		t.Fatalf("a file-only marker must not switch the native keychain: %v", err)
	}

	writeFile(t, filepath.Join(dir, "antigravity-unified-session"), nil)
	if _, err := official.Load(ctx); !errors.Is(err, ErrOfficialCredentialMissing) {
		t.Fatalf("missing Unified login must not use legacy credentials: %v", err)
	}
	env.unified.loadErr = ErrKeychainUnavailable
	if _, err := official.Load(ctx); !errors.Is(err, ErrKeychainUnavailable) {
		t.Fatalf("unavailable Unified keychain: %v", err)
	}
	mirror := credJSON(t, "file", "rf", "", testNow)
	writeFile(t, file, mirror)
	if got, err := official.Load(ctx); err != nil || !sameJSON(got, mirror) {
		t.Fatalf("Unified mirror fallback: %v", err)
	}
	env.unified.loadErr = nil
	next := credJSON(t, "new", "r1", "", testNow)
	if err := official.Install(ctx, next); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(file); err != nil || !sameJSON(got, next) || !sameJSON(env.unified.data, next) {
		t.Fatalf("Unified item and mirror must both be updated: %v", err)
	}
	for _, path := range legacyOfficialFiles(env.home) {
		if got, err := os.ReadFile(path); err != nil || !sameJSON(got, legacy) {
			t.Fatalf("legacy mirror changed: %v", err)
		}
	}
	t.Setenv("AGY_UNIFIED_LOGIN", "false")
	if got, err := official.Load(ctx); err != nil || !sameJSON(got, legacy) {
		t.Fatalf("disabling Unified login must select the unchanged legacy item: %v", err)
	}
}

func TestOfficialFileOnlyUnifiedSessionRequiresExistingFile(t *testing.T) {
	env := newModuleEnv(t)
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", " True ")
	t.Setenv("AGY_UNIFIED_LOGIN", " ON ")
	official := DefaultOfficialCredentials(env.home)
	official.Keychain = func(string) Keychain {
		t.Fatal("file-only Unified login must not open a keychain item")
		return nil
	}
	env.store.Official = official
	file := filepath.Join(env.home, ".gemini", "antigravity-cli", "antigravity-oauth-token-unified")
	writeFile(t, file+"-session", nil)
	ctx := context.Background()
	next := credJSON(t, "new", "r1", "", testNow)
	_, err := env.module.ImportBrowserLogin(ctx, LoginResult{Credential: next, Identity: Identity{Subject: "s1"}})
	if !errors.Is(err, ErrOfficialCredentialMissing) {
		t.Fatalf("bootstrap without a writable credential file: %v", err)
	}
	if idx, err := env.store.LoadIndex(); err != nil || idx.CurrentAccountID != "" {
		t.Fatalf("failed bootstrap must not select an account: %v", err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file must not be created: %v", err)
	}
	writeFile(t, file, credJSON(t, "old", "r0", "", testNow))
	if err := official.Install(ctx, next); err != nil {
		t.Fatal(err)
	}
	if got, err := official.Load(ctx); err != nil || !sameJSON(got, next) {
		t.Fatalf("file-only Unified login: %v", err)
	}
}

func TestOfficialLoadPrefersKeychainThenFiles(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	files := legacyOfficialFiles(env.home)
	fileCred := credJSON(t, "file", "rf", "", testNow)
	writeFile(t, files[1], fileCred)
	got, err := env.store.Official.Load(ctx)
	if err != nil || !sameJSON(got, fileCred) {
		t.Fatalf("file fallback: %v", err)
	}
	keyCred := credJSON(t, "key", "rk", "", testNow)
	env.keychain.data, env.keychain.has = keyCred, true
	got, err = env.store.Official.Load(ctx)
	if err != nil || !sameJSON(got, keyCred) {
		t.Fatalf("keychain first: %v", err)
	}
}

func TestOfficialInstallWritesOnlyExistingFiles(t *testing.T) {
	env := newTestEnv(t)
	files := legacyOfficialFiles(env.home)
	writeFile(t, files[0], credJSON(t, "old", "r0", "", testNow))
	data := credJSON(t, "new", "r1", "", testNow.Add(time.Hour))
	if err := env.store.Official.Install(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	if kc, _ := env.keychain.get(); !sameJSON(kc, data) {
		t.Fatal("keychain not written")
	}
	if got, _ := os.ReadFile(files[0]); !sameJSON(got, data) {
		t.Fatal("existing file not written")
	}
	if _, err := os.Stat(files[1]); !os.IsNotExist(err) {
		t.Fatal("absent CLI file must stay absent")
	}
	if info, err := os.Stat(files[0]); err == nil && runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", info.Mode().Perm())
	}
}

func TestOfficialInstallRollsBackOnReadBackMismatch(t *testing.T) {
	env := newTestEnv(t)
	marker := filepath.Join(env.home, ".gemini", "antigravity-unified-session")
	writeFile(t, marker, nil)
	file := filepath.Join(env.home, ".gemini", "antigravity-cli", "antigravity-oauth-token-unified")
	previous := credJSON(t, "old", "r0", "", testNow)
	env.unified.data, env.unified.has = previous, true
	writeFile(t, file, previous)
	env.unified.corruptSaves = 1
	open := env.store.Official.Keychain
	env.store.Official.Keychain = func(account string) Keychain {
		env.store.Official.Keychain = open
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
		return open(account)
	}
	err := env.store.Official.Install(context.Background(), credJSON(t, "new", "r1", "", testNow))
	if !errors.Is(err, ErrKeychainVerify) {
		t.Fatalf("mismatch must fail verification: %v", err)
	}
	if kc, has := env.unified.get(); !has || !sameJSON(kc, previous) || env.keychain.has {
		t.Fatal("rollback must restore the original item even after the session changes")
	}
	if got, _ := os.ReadFile(file); !sameJSON(got, previous) {
		t.Fatal("file changed")
	}
}

func TestOfficialInstallRollsBackKeychainWhenFileWriteFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions differ on Windows")
	}
	env := newTestEnv(t)
	files := legacyOfficialFiles(env.home)
	previous := credJSON(t, "old", "r0", "", testNow)
	writeFile(t, files[1], previous)
	dir := filepath.Dir(files[1])
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	err := env.store.Official.Install(context.Background(), credJSON(t, "new", "r1", "", testNow))
	if err == nil {
		t.Fatal("write into a read-only directory must fail")
	}
	if _, has := env.keychain.get(); has {
		t.Fatal("keychain item created by the failed install must be removed")
	}
	if got, _ := os.ReadFile(files[1]); !sameJSON(got, previous) {
		t.Fatal("file changed")
	}
}
