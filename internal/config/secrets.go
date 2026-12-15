package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// DefaultLLMAPIKeyEnv is the fallback environment variable checked when
// llm.api_key_env is empty and no local secret file is stored.
//
//nolint:gosec // environment variable name, not a credential
const DefaultLLMAPIKeyEnv = "HERD_LLM_API_KEY"

func llmKeyPath(home string) string {
	return filepath.Join(home, "secrets", "llm_api_key")
}

// SaveLLMAPIKey writes the Local LLM API key to home/secrets/llm_api_key with
// 0600 permissions so secrets never enter config.yaml. Passing an empty key
// removes any stored secret file.
func SaveLLMAPIKey(home, key string) error {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return DeleteLLMAPIKey(home)
	}
	dir := filepath.Join(home, "secrets")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "llm_api_key-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.WriteString(trimmed + "\n"); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, llmKeyPath(home)); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// DeleteLLMAPIKey removes the stored Local LLM API key file if present.
func DeleteLLMAPIKey(home string) error {
	err := os.Remove(llmKeyPath(home))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// ResolveLLMAPIKey finds the active Local LLM API key and reports its source:
// "stored" (from home/secrets/llm_api_key), "env:<NAME>" (from llm.APIKeyEnv
// or HERD_LLM_API_KEY), or ("", "") when no key is set.
func ResolveLLMAPIKey(home string, llm LLM, getenv func(string) string) (value, source string) {
	if home != "" {
		data, err := os.ReadFile(llmKeyPath(home)) //nolint:gosec // user's own secret file under HERD_HOME
		if err == nil {
			if k := strings.TrimSpace(string(data)); k != "" {
				return k, "stored"
			}
		}
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	if name := strings.TrimSpace(llm.APIKeyEnv); name != "" {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			return v, "env:" + name
		}
	}
	if v := strings.TrimSpace(getenv(DefaultLLMAPIKeyEnv)); v != "" {
		return v, "env:" + DefaultLLMAPIKeyEnv
	}
	return "", ""
}
