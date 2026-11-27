// Package agentconfig takes over the local configuration of coding agents
// (Claude Code, Codex) so their traffic can be routed through the SeasAGI
// gateway. It is a pure filesystem implementation: callers pass a home
// directory, which makes it testable without touching the real user home.
package agentconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// AgentKind identifies a supported coding agent.
type AgentKind string

const (
	AgentClaudeCode AgentKind = "claude-code"
	AgentCodex      AgentKind = "codex"
)

// Sentinel errors returned by this package. They are wrapped with context so
// callers can use errors.Is while still surfacing a readable message.
var (
	ErrUnsupportedAgent       = errors.New("agentconfig: unsupported agent")
	ErrNotInstalled           = errors.New("agentconfig: agent config not found")
	ErrAlreadyConnected       = errors.New("agentconfig: agent is already connected to SeasAGI")
	ErrMITMConflict           = errors.New("agentconfig: MITM mode is active, direct config mode is mutually exclusive")
	ErrBackupMissing          = errors.New("agentconfig: backup metadata missing")
	ErrBackupCorrupted        = errors.New("agentconfig: backup does not match recorded hash")
	ErrConcurrentModification = errors.New("agentconfig: config was modified after connect; refusing to overwrite")
	ErrInvalidConfig          = errors.New("agentconfig: invalid JSON config")
	ErrInvalidEndpoint        = errors.New("agentconfig: invalid endpoint")
)

const (
	backupSuffix = ".seasagi.bak"
	metaSuffix   = ".meta.json"
)

// agentSpec describes where an agent stores its config and which JSON field is
// the supported base URL field. Only this field is ever modified.
type agentSpec struct {
	configRelPath []string
	baseURLPath   []string
}

var agentSpecs = map[AgentKind]agentSpec{
	AgentClaudeCode: {
		configRelPath: []string{".claude", "settings.json"},
		baseURLPath:   []string{"env", "ANTHROPIC_BASE_URL"},
	},
	AgentCodex: {
		configRelPath: []string{".codex", "config.json"},
		baseURLPath:   []string{"base_url"},
	},
}

// backupMeta records everything needed to safely roll back a Connect.
type backupMeta struct {
	Agent         AgentKind `json:"agent"`
	ConfigPath    string    `json:"config_path"`
	Endpoint      string    `json:"endpoint"`
	OriginalHash  string    `json:"original_hash"`
	ConnectedHash string    `json:"connected_hash"`
	OriginalMode  uint32    `json:"original_mode"`
	CreatedAt     time.Time `json:"created_at"`
}

func specFor(agent AgentKind) (agentSpec, error) {
	s, ok := agentSpecs[agent]
	if !ok {
		return agentSpec{}, fmt.Errorf("%w: %s", ErrUnsupportedAgent, agent)
	}
	return s, nil
}

func resolveConfigPath(agent AgentKind, home string) (string, error) {
	s, err := specFor(agent)
	if err != nil {
		return "", err
	}
	parts := append([]string{home}, s.configRelPath...)
	return filepath.Join(parts...), nil
}

// Detect reports whether the agent is installed (its config file exists) and
// the expected config path. For an unsupported agent it returns false and "".
func Detect(agent AgentKind, home string) (installed bool, configPath string) {
	path, err := resolveConfigPath(agent, home)
	if err != nil {
		return false, ""
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false, path
	}
	return true, path
}

// Connect points the agent's supported base URL field at the SeasAGI gateway.
// The original file is backed up to <config>.seasagi.bak together with a
// metadata file recording its hash and permissions. Other fields in the config
// are preserved.
func Connect(agent AgentKind, home, endpoint string) error {
	s, err := specFor(agent)
	if err != nil {
		return err
	}
	if endpoint == "" {
		return fmt.Errorf("%w: empty endpoint", ErrInvalidEndpoint)
	}

	path, err := resolveConfigPath(agent, home)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %s", ErrNotInstalled, path)
		}
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s is a directory", ErrNotInstalled, path)
	}

	if mitmActive(home) {
		return ErrMITMConflict
	}

	backupPath := path + backupSuffix
	metaPath := backupPath + metaSuffix
	if _, err := os.Stat(backupPath); err == nil {
		return ErrAlreadyConnected
	}

	original, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	var doc map[string]any
	if err := decodeJSON(original, &doc); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if doc == nil {
		doc = map[string]any{}
	}
	if mitmFlagged(doc) {
		return ErrMITMConflict
	}
	if err := setNested(doc, s.baseURLPath, endpoint); err != nil {
		return err
	}
	updated, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	updated = append(updated, '\n')

	perm := info.Mode().Perm()
	if perm == 0 {
		perm = 0o644
	}

	if err := os.WriteFile(backupPath, original, perm); err != nil {
		return fmt.Errorf("agentconfig: write backup: %w", err)
	}

	meta := backupMeta{
		Agent:         agent,
		ConfigPath:    path,
		Endpoint:      endpoint,
		OriginalHash:  hashBytes(original),
		ConnectedHash: hashBytes(updated),
		OriginalMode:  uint32(perm),
		CreatedAt:     time.Now(),
	}
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		removeQuiet(backupPath)
		return err
	}
	if err := os.WriteFile(metaPath, metaBytes, 0o600); err != nil {
		removeQuiet(backupPath)
		return fmt.Errorf("agentconfig: write backup metadata: %w", err)
	}

	if err := os.WriteFile(path, updated, perm); err != nil {
		removeQuiet(backupPath)
		removeQuiet(metaPath)
		return fmt.Errorf("agentconfig: write config: %w", err)
	}
	return nil
}

// Disconnect restores the original config from the backup. If the live config
// no longer matches what Connect wrote (the user edited it in the meantime),
// the restore is aborted instead of overwriting the user's changes.
func Disconnect(agent AgentKind, home string) error {
	if _, err := specFor(agent); err != nil {
		return err
	}
	path, err := resolveConfigPath(agent, home)
	if err != nil {
		return err
	}
	backupPath := path + backupSuffix
	metaPath := backupPath + metaSuffix

	backup, err := os.ReadFile(backupPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %s", ErrBackupMissing, backupPath)
		}
		return err
	}

	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %s", ErrBackupMissing, metaPath)
		}
		return err
	}
	var meta backupMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return fmt.Errorf("%w: %v", ErrBackupMissing, err)
	}
	if hashBytes(backup) != meta.OriginalHash {
		return ErrBackupCorrupted
	}

	current, readErr := os.ReadFile(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return readErr
	}
	if readErr == nil && hashBytes(current) != meta.ConnectedHash {
		return fmt.Errorf("%w: %s", ErrConcurrentModification, path)
	}

	perm := os.FileMode(meta.OriginalMode).Perm()
	if perm == 0 {
		perm = 0o644
	}
	if err := os.WriteFile(path, backup, perm); err != nil {
		return fmt.Errorf("agentconfig: restore config: %w", err)
	}
	removeQuiet(backupPath)
	removeQuiet(metaPath)
	return nil
}

// Drift reports whether the live config no longer points at the endpoint that
// Connect configured. If the agent was never connected it returns false.
func Drift(agent AgentKind, home string) (bool, error) {
	s, err := specFor(agent)
	if err != nil {
		return false, err
	}
	path, err := resolveConfigPath(agent, home)
	if err != nil {
		return false, err
	}

	metaBytes, err := os.ReadFile(path + backupSuffix + metaSuffix)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	var meta backupMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return false, fmt.Errorf("agentconfig: read backup metadata: %w", err)
	}

	current, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return true, nil
		}
		return false, err
	}
	var doc map[string]any
	if err := decodeJSON(current, &doc); err != nil {
		return true, nil
	}
	value, ok := getNested(doc, s.baseURLPath)
	if !ok {
		return true, nil
	}
	return value != meta.Endpoint, nil
}

func mitmMarkerPath(home string) string {
	return filepath.Join(home, ".seasagi", "mitm.enabled")
}

func mitmActive(home string) bool {
	_, err := os.Stat(mitmMarkerPath(home))
	return err == nil
}

func mitmFlagged(doc map[string]any) bool {
	for _, key := range []string{"mitm", "mitm_mode"} {
		if v, ok := doc[key].(bool); ok && v {
			return true
		}
	}
	return false
}

func decodeJSON(data []byte, out *map[string]any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(out)
}

func setNested(doc map[string]any, path []string, value string) error {
	cur := doc
	for i, key := range path {
		if i == len(path)-1 {
			cur[key] = value
			return nil
		}
		next, ok := cur[key]
		if !ok {
			child := map[string]any{}
			cur[key] = child
			cur = child
			continue
		}
		child, ok := next.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: field %q is not an object", ErrInvalidConfig, key)
		}
		cur = child
	}
	return nil
}

func getNested(doc map[string]any, path []string) (string, bool) {
	var cur any = doc
	for _, key := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return "", false
		}
		cur, ok = m[key]
		if !ok {
			return "", false
		}
	}
	value, ok := cur.(string)
	return value, ok
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func removeQuiet(path string) {
	_ = os.Remove(path)
}
