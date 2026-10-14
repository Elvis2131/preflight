package main

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
)

// Optional .env file for the reason worker. Keys for the language model live only in P2 (CLAUDE.md
// §7), so only reasond reads this file; P1 never does.
//
// Rules:
//   - Only these names are read: the LLM key variables and reasond's own settings. Anything else in
//     the file is ignored, so a shared .env cannot change the rest of the process's environment.
//   - A variable already set in the real environment wins over the file.
//   - Values are taken literally: optional matching quotes, no expansion, no multi-line values.
//   - Only variable NAMES are ever logged, never values.

// loadableEnv reports whether reasond may take name from the env file.
func loadableEnv(name string) bool {
	switch name {
	case "NVIDIA_API_KEY", "PREFLIGHT_REASOND_PORT", "PREFLIGHT_REASON_MODEL", "PREFLIGHT_REASON_REASONING":
		return true
	}
	return strings.HasPrefix(name, "PREFLIGHT_LLM_KEY_") && len(name) > len("PREFLIGHT_LLM_KEY_")
}

// parseEnvFile reads KEY=value lines. Blank lines and lines starting with # are skipped, and a
// leading "export " is allowed.
func parseEnvFile(r io.Reader) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		name, val, ok := strings.Cut(line, "=")
		name, val = strings.TrimSpace(name), strings.TrimSpace(val)
		if !ok || name == "" {
			continue
		}
		if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
			val = val[1 : len(val)-1]
		}
		out[name] = val
	}
	return out
}

// applyEnvFile sets each allowed, non-empty variable that is not already set and returns the names it
// set (sorted by file order is not guaranteed; callers log them as a set).
func applyEnvFile(vals map[string]string, getenv func(string) string, setenv func(k, v string) error) []string {
	var set []string
	for name, v := range vals {
		if !loadableEnv(name) || v == "" || getenv(name) != "" {
			continue
		}
		if setenv(name, v) == nil {
			set = append(set, name)
		}
	}
	return set
}

// loadEnvFile loads PREFLIGHT_ENV_FILE, or ./.env when that is unset. A missing file is normal.
func loadEnvFile() {
	path, explicit := os.Getenv("PREFLIGHT_ENV_FILE"), true
	if path == "" {
		path, explicit = ".env", false
	}
	f, err := os.Open(path)
	if err != nil {
		if explicit {
			log.Printf("reasond (P2): PREFLIGHT_ENV_FILE %s could not be read: %v", path, err)
		}
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Mode().Perm()&0o077 != 0 {
		log.Printf("reasond (P2): %s is readable by other users; run chmod 600 on it (it holds API keys)", path)
	}
	set := applyEnvFile(parseEnvFile(f), os.Getenv, os.Setenv)
	log.Printf("reasond (P2): read %s: %s", path, fmt.Sprintf("%d variable(s) set: %s", len(set), strings.Join(sortedNames(set), ", ")))
}

func sortedNames(in []string) []string {
	out := append([]string(nil), in...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
