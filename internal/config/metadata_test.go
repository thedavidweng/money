package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveMetadataHonorsExplicitEnvFileWithoutResolvingProviderSecrets(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	envPath := filepath.Join(dir, "secrets", "provider.env")
	key := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

	if err := os.WriteFile(configPath, []byte(`
env_file: secrets/provider.env
read_only: true
database:
  path: ./money.db
  encryption_key: "env:MONEY_DB_ENCRYPTION_KEY"
providers:
  plaid:
    client_id: "env:PLAID_CLIENT_ID"
    secret: "env:PLAID_SECRET"
    environment: sandbox
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(envPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envPath, []byte("MONEY_DB_ENCRYPTION_KEY="+key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	meta, err := ResolveMetadata(Options{ConfigPath: configPath, Env: map[string]string{}})
	if err != nil {
		t.Fatalf("ResolveMetadata: %v", err)
	}
	if meta.ConfigPath != configPath {
		t.Fatalf("ConfigPath = %q, want %q", meta.ConfigPath, configPath)
	}
	if meta.EnvPath != envPath {
		t.Fatalf("EnvPath = %q, want %q", meta.EnvPath, envPath)
	}
	if !meta.ReadOnly {
		t.Fatal("ReadOnly = false, want true")
	}
	if meta.DatabasePath != filepath.Join(dir, "money.db") {
		t.Fatalf("DatabasePath = %q", meta.DatabasePath)
	}
}

func TestResolveMetadataAndLoadHonorDotenvReadOnly(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	envPath := filepath.Join(dir, ".env")
	key := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

	if err := os.WriteFile(configPath, []byte(`
database:
  path: ./money.db
  encryption_key: "env:MONEY_DB_ENCRYPTION_KEY"
providers: {}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envPath, []byte("MONEY_DB_ENCRYPTION_KEY="+key+"\nMONEY_READ_ONLY=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	meta, err := ResolveMetadata(Options{ConfigPath: configPath, Env: map[string]string{}})
	if err != nil {
		t.Fatalf("ResolveMetadata: %v", err)
	}
	if !meta.ReadOnly {
		t.Fatal("metadata ReadOnly = false, want true")
	}
	cfg, err := Load(Options{ConfigPath: configPath, Env: map[string]string{}})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.ReadOnly {
		t.Fatal("config ReadOnly = false, want true")
	}
}

func TestConfigureProviderWritesResolvedEnvFileAndRefusesSilentSkip(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	envPath := filepath.Join(dir, "private", "secrets.env")
	key := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

	if err := os.MkdirAll(filepath.Dir(envPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(`
env_file: private/secrets.env
database:
  path: ./money.db
  encryption_key: "env:MONEY_DB_ENCRYPTION_KEY"
providers: {}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envPath, []byte("MONEY_DB_ENCRYPTION_KEY="+key+"\nPLAID_CLIENT_ID=old\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := ConfigureProvider(configPath, "default", PlaidSpec, map[string]string{
		"client_id": "new-client",
		"secret":    "new-secret",
	}, map[string]string{"environment": "sandbox"}, false)
	if err == nil {
		t.Fatal("ConfigureProvider should reject replacing an existing env value without force")
	}

	result, err := ConfigureProvider(configPath, "default", PlaidSpec, map[string]string{
		"client_id": "new-client",
		"secret":    "new-secret",
	}, map[string]string{"environment": "sandbox"}, true)
	if err != nil {
		t.Fatalf("ConfigureProvider force: %v", err)
	}
	if result.EnvPath != envPath {
		t.Fatalf("EnvPath = %q, want %q", result.EnvPath, envPath)
	}
	if result.KeysWritten != 2 {
		t.Fatalf("KeysWritten = %d, want 2", result.KeysWritten)
	}
	envContent, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(envContent); !containsAll(got, "PLAID_CLIENT_ID=new-client", "PLAID_SECRET=new-secret") {
		t.Fatalf("env file did not contain forced credentials:\n%s", got)
	}
	cfg, err := Load(Options{ConfigPath: configPath, Env: map[string]string{}})
	if err != nil {
		t.Fatalf("Load after configure: %v", err)
	}
	if cfg.Providers["plaid"].Fields["client_id"] != "new-client" {
		t.Fatalf("client id = %q", cfg.Providers["plaid"].Fields["client_id"])
	}
}

func TestConfigureSnapTradeStoresOptionalUserSecretInEnv(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	key := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	if err := os.WriteFile(configPath, []byte(`
database:
  path: ./money.db
  encryption_key: "env:MONEY_DB_ENCRYPTION_KEY"
providers: {}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("MONEY_DB_ENCRYPTION_KEY="+key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := ConfigureProvider(configPath, "default", SnapTradeSpec, map[string]string{
		"client_id":    "client",
		"consumer_key": "consumer",
		"user_secret":  "user-secret-value",
	}, map[string]string{"user_id": "user"}, false)
	if err != nil {
		t.Fatalf("ConfigureProvider: %v", err)
	}
	if result.KeysWritten != 3 {
		t.Fatalf("KeysWritten = %d, want 3", result.KeysWritten)
	}
	configContent, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(configContent), "user-secret-value") || !strings.Contains(string(configContent), "user_secret: env:SNAPTRADE_USER_SECRET") {
		t.Fatalf("config did not use an env reference for user_secret:\n%s", configContent)
	}
	envContent, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(envContent), "SNAPTRADE_USER_SECRET=user-secret-value") {
		t.Fatalf("env file missing user secret:\n%s", envContent)
	}
	cfg, err := Load(Options{ConfigPath: configPath, Env: map[string]string{}})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Providers["snaptrade"].Fields["user_secret"] != "user-secret-value" {
		t.Fatalf("resolved user_secret = %q", cfg.Providers["snaptrade"].Fields["user_secret"])
	}
}

func TestLoadProviderConfigIgnoresUnrelatedProviderEnvErrors(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	key := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

	if err := os.WriteFile(configPath, []byte(`
database:
  path: ./money.db
  encryption_key: "env:MONEY_DB_ENCRYPTION_KEY"
providers:
  plaid:
    client_id: "env:PLAID_CLIENT_ID"
    secret: "env:PLAID_SECRET"
    environment: sandbox
  bridge:
    client_id: "env:BRIDGE_CLIENT_ID"
    client_secret: "env:BRIDGE_CLIENT_SECRET"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("MONEY_DB_ENCRYPTION_KEY="+key+"\nPLAID_CLIENT_ID=client\nPLAID_SECRET=secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	provider, err := LoadProviderConfig(Options{ConfigPath: configPath, Env: map[string]string{}}, "plaid")
	if err != nil {
		t.Fatalf("LoadProviderConfig: %v", err)
	}
	if provider.Fields["client_id"] != "client" || provider.Fields["secret"] != "secret" || provider.Fields["environment"] != "sandbox" {
		t.Fatalf("provider fields = %#v", provider.Fields)
	}
}

func containsAll(value string, needles ...string) bool {
	for _, needle := range needles {
		if !strings.Contains(value, needle) {
			return false
		}
	}
	return true
}
