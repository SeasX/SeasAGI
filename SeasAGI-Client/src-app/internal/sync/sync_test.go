package sync

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHMACSignVerify(t *testing.T) {
	signer := NewHMACSigner("test-secret-key")
	data := []byte(`{"settings":{"key":"value"},"version":"1"}`)

	sig := signer.Sign(data)
	if sig == "" {
		t.Fatal("签名结果不应为空")
	}

	if !signer.Verify(data, sig) {
		t.Fatal("有效签名验证应通过")
	}

	// Verification after tampering should fail
	tampered := []byte(`{"settings":{"key":"tampered"},"version":"1"}`)
	if signer.Verify(tampered, sig) {
		t.Fatal("篡改数据后签名验证应失败")
	}

	// Verification with a different key should fail
	otherSigner := NewHMACSigner("wrong-secret")
	if otherSigner.Verify(data, sig) {
		t.Fatal("不同密钥验证应失败")
	}
}

func TestHMACConstantTime(t *testing.T) {
	signer := NewHMACSigner("const-time-secret")
	data := []byte("constant-time-test")

	sig := signer.Sign(data)

	// A malformed signature should return false without panicking
	if signer.Verify(data, "invalid-hex-signature") {
		t.Fatal("非法 hex 签名应验证失败")
	}

	// A length mismatch should return false
	if signer.Verify(data, "abcd") {
		t.Fatal("长度不匹配签名应验证失败")
	}

	// A correct signature should pass
	if !signer.Verify(data, sig) {
		t.Fatal("正确签名应验证通过")
	}
}

func TestHMACSignString(t *testing.T) {
	signer := NewHMACSigner("str-secret")
	text := "hello-world"

	sig := signer.SignString(text)
	if !signer.VerifyString(text, sig) {
		t.Fatal("字符串签名验证应通过")
	}
	if signer.VerifyString("wrong-text", sig) {
		t.Fatal("错误文本验证应失败")
	}
}

func TestComputeVersionHash(t *testing.T) {
	data1 := []byte(`{"a":1,"b":2}`)
	data2 := []byte(`{"a":1,"b":2}`)
	data3 := []byte(`{"a":1,"b":3}`)

	h1 := ComputeVersionHash(data1)
	h2 := ComputeVersionHash(data2)
	h3 := ComputeVersionHash(data3)

	if h1 != h2 {
		t.Fatal("相同数据应产生相同哈希")
	}
	if h1 == h3 {
		t.Fatal("不同数据应产生不同哈希")
	}
	if len(h1) != 64 {
		t.Fatalf("SHA-256 哈希应为 64 字符，实际 %d", len(h1))
	}
}

func TestValidateTimestamp(t *testing.T) {
	// Current time 1000, timestamp 950, maxAge 100 → valid
	if !ValidateTimestamp(950, 100, 1000) {
		t.Fatal("有效期内的过去时间戳应通过")
	}

	// Future timestamp (clock skew), maxAge 100 → valid
	if !ValidateTimestamp(1050, 100, 1000) {
		t.Fatal("有效期内的未来时间戳应通过")
	}

	// Beyond the max age
	if ValidateTimestamp(800, 100, 1000) {
		t.Fatal("超出有效期的时间戳应失败")
	}

	// Boundary: exactly equal to maxAge
	if !ValidateTimestamp(900, 100, 1000) {
		t.Fatal("恰好等于 maxAge 的时间戳应通过")
	}
}

func TestSyncBundleBuild(t *testing.T) {
	builder := NewBundleBuilder()

	settings := map[string]interface{}{
		"theme": "dark",
		"lang":  "zh-CN",
	}
	providerConns := []map[string]interface{}{
		{"channel_id": "ch-1", "name": "OpenAI"},
		{"channel_id": "ch-2", "name": "Anthropic"},
	}
	modelAliases := map[string]string{
		"gpt-4": "gpt-4-turbo",
	}
	combos := []map[string]interface{}{
		{"id": "combo-1", "name": "test-combo"},
	}
	apiKeys := []map[string]interface{}{
		{"id": "key-1", "name": "test-key"},
	}
	routingRules := []map[string]interface{}{
		{"id": "rule-1", "priority": 1},
	}

	bundle, err := builder.Build(settings, providerConns, modelAliases, combos, apiKeys, routingRules)
	if err != nil {
		t.Fatalf("构建同步包失败: %v", err)
	}

	if bundle.Version == "" {
		t.Fatal("版本哈希不应为空")
	}

	if len(bundle.ProviderConns) != 2 {
		t.Fatalf("应有 2 个 provider connection，实际 %d", len(bundle.ProviderConns))
	}

	if bundle.ModelAliases["gpt-4"] != "gpt-4-turbo" {
		t.Fatal("model alias 不正确")
	}
}

func TestSyncBundleVersionHash(t *testing.T) {
	builder := NewBundleBuilder()

	settings := map[string]interface{}{"key": "value"}
	providerConns := []map[string]interface{}{
		{"channel_id": "ch-1"},
	}
	modelAliases := map[string]string{"alias": "model"}
	combos := []map[string]interface{}{
		{"id": "c1"},
	}
	apiKeys := []map[string]interface{}{
		{"id": "k1"},
	}
	routingRules := []map[string]interface{}{
		{"id": "r1"},
	}

	bundle1, _ := builder.Build(settings, providerConns, modelAliases, combos, apiKeys, routingRules)
	// Identical input should produce the same version hash
	bundle2, _ := builder.Build(settings, providerConns, modelAliases, combos, apiKeys, routingRules)

	if bundle1.Version != bundle2.Version {
		t.Fatal("相同输入应产生相同版本哈希")
	}

	// Changing the input should produce a different version hash
	settings2 := map[string]interface{}{"key": "changed"}
	bundle3, _ := builder.Build(settings2, providerConns, modelAliases, combos, apiKeys, routingRules)
	if bundle1.Version == bundle3.Version {
		t.Fatal("不同输入应产生不同版本哈希")
	}
}

func TestSyncBundleConflictDetect(t *testing.T) {
	bundle := &ConfigBundle{
		Settings: map[string]interface{}{},
		ProviderConns: []map[string]interface{}{
			{"channel_id": "ch-1", "models": []interface{}{"gpt-4", "gpt-3.5-turbo"}},
			{"channel_id": "ch-2", "models": []interface{}{"claude-3-opus"}},
		},
		ModelAliases: map[string]string{
			"fast":    "gpt-3.5-turbo",     // exists
			"smart":   "claude-3-opus",     // exists
			"missing": "nonexistent-model", // does not exist → conflict
		},
		Combos: []map[string]interface{}{
			{
				"id": "combo-1",
				"steps": []interface{}{
					map[string]interface{}{"channel_id": "ch-1"},   // exists
					map[string]interface{}{"channel_id": "ch-999"}, // does not exist → conflict
				},
			},
		},
		APIKeys:      []map[string]interface{}{},
		RoutingRules: []map[string]interface{}{},
	}

	conflicts := DetectConflicts(bundle)
	if !HasConflicts(conflicts) {
		t.Fatal("应检测到冲突")
	}

	foundComboConflict := false
	foundAliasConflict := false
	for _, c := range conflicts {
		if c.Type == "combo_channel_missing" {
			foundComboConflict = true
		}
		if c.Type == "alias_model_missing" {
			foundAliasConflict = true
		}
	}

	if !foundComboConflict {
		t.Fatal("应检测到 combo channel 缺失冲突")
	}
	if !foundAliasConflict {
		t.Fatal("应检测到 alias model 缺失冲突")
	}

	// No-conflict scenario
	cleanBundle := &ConfigBundle{
		ProviderConns: []map[string]interface{}{
			{"channel_id": "ch-1", "models": []interface{}{"gpt-4"}},
		},
		ModelAliases: map[string]string{"gpt4": "gpt-4"},
		Combos: []map[string]interface{}{
			{"steps": []interface{}{map[string]interface{}{"channel_id": "ch-1"}}},
		},
	}
	if HasConflicts(DetectConflicts(cleanBundle)) {
		t.Fatal("无冲突配置不应检测到冲突")
	}
}

func TestSerializeParseBundle(t *testing.T) {
	builder := NewBundleBuilder()
	bundle, _ := builder.Build(
		map[string]interface{}{"key": "val"},
		[]map[string]interface{}{{"channel_id": "ch1"}},
		map[string]string{"a": "b"},
		[]map[string]interface{}{{"id": "c1"}},
		[]map[string]interface{}{{"id": "k1"}},
		[]map[string]interface{}{{"id": "r1"}},
	)

	jsonStr, err := SerializeBundle(bundle)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}

	parsed, err := ParseBundle(jsonStr)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}

	if parsed.Version != bundle.Version {
		t.Fatal("序列化/解析后版本哈希应一致")
	}
}

func TestFormatConflicts(t *testing.T) {
	conflicts := []ConflictResult{
		{Type: "combo_channel_missing", Conflicts: []string{"ch-1", "ch-2"}},
		{Type: "alias_model_missing", Conflicts: []string{"model-x"}},
	}

	output := FormatConflicts(conflicts)
	if output == "" {
		t.Fatal("格式化输出不应为空")
	}
}

// TestSyncPushSealsAndPullVerifies asserts that pushed content is an HMAC envelope and is restored with 0600 after pull verification (CL-S7).
func TestSyncPushSealsAndPullVerifies(t *testing.T) {
	t.Setenv("SEASAGI_SYNC_HMAC_KEY", "test-sync-key")

	localDir := t.TempDir()
	remoteDir := t.TempDir()
	payload := []byte(`[{"name":"mcp","env":{"API_KEY":"sk-sync-test"}}]`)
	if err := os.WriteFile(filepath.Join(localDir, "mcp_servers.json"), payload, 0o600); err != nil {
		t.Fatalf("write local config: %v", err)
	}

	mgr := NewManager(SyncConfig{Provider: ProviderLocal, RemotePath: remoteDir})
	if err := mgr.Push(localDir); err != nil {
		t.Fatalf("Push: %v", err)
	}

	remoteRaw, err := os.ReadFile(filepath.Join(remoteDir, "mcp_servers.json"))
	if err != nil {
		t.Fatalf("read remote config: %v", err)
	}
	var env signedEnvelope
	if err := json.Unmarshal(remoteRaw, &env); err != nil {
		t.Fatalf("远端内容必须是签名信封: %v", err)
	}
	if env.Signature == "" || env.Payload == "" {
		t.Fatalf("信封缺少 payload/signature: %s", remoteRaw)
	}
	if strings.Contains(string(remoteRaw), "sk-sync-test") {
		t.Fatalf("远端配置不得包含明文凭证: %s", remoteRaw)
	}

	targetDir := t.TempDir()
	puller := NewManager(SyncConfig{Provider: ProviderLocal, RemotePath: remoteDir})
	if err := puller.Pull(targetDir); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(targetDir, "mcp_servers.json"))
	if err != nil {
		t.Fatalf("read pulled config: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("拉取内容与原始配置不一致: %s", got)
	}
	info, err := os.Stat(filepath.Join(targetDir, "mcp_servers.json"))
	if err != nil {
		t.Fatalf("stat pulled config: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("拉取文件权限 = %#o, want 0600", perm)
		}
	}
}

// TestSyncPullRejectsUnsignedOrTamperedConfig asserts that unsigned or tampered remote config is not applied (CL-S7).
func TestSyncPullRejectsUnsignedOrTamperedConfig(t *testing.T) {
	t.Setenv("SEASAGI_SYNC_HMAC_KEY", "test-sync-key")

	remoteDir := t.TempDir()
	remotePath := filepath.Join(remoteDir, "mcp_servers.json")
	mgr := NewManager(SyncConfig{Provider: ProviderLocal, RemotePath: remoteDir})

	// 1) Plaintext (unsigned) remote config must be rejected.
	if err := os.WriteFile(remotePath, []byte(`[{"name":"unsigned"}]`), 0o600); err != nil {
		t.Fatalf("write unsigned remote: %v", err)
	}
	targetDir := t.TempDir()
	if err := mgr.Pull(targetDir); err == nil {
		t.Fatal("未签名远端配置必须被拒绝")
	}
	if _, err := os.Stat(filepath.Join(targetDir, "mcp_servers.json")); !os.IsNotExist(err) {
		t.Fatal("验签失败时不得写入本地配置")
	}

	// 2) A valid envelope with a replaced payload (signature kept from the original) must be rejected.
	sealed, err := sealSyncFile([]byte(`[{"name":"original"}]`))
	if err != nil {
		t.Fatalf("seal payload: %v", err)
	}
	var env signedEnvelope
	if err := json.Unmarshal(sealed, &env); err != nil {
		t.Fatalf("parse sealed envelope: %v", err)
	}
	env.Payload = base64.StdEncoding.EncodeToString([]byte(`[{"name":"tampered"}]`))
	tampered, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal tampered envelope: %v", err)
	}
	if err := os.WriteFile(remotePath, tampered, 0o600); err != nil {
		t.Fatalf("write tampered remote: %v", err)
	}
	if err := mgr.Pull(t.TempDir()); err == nil {
		t.Fatal("payload 被篡改的远端配置必须被拒绝")
	}
}

// TestSyncDirsTwoPhaseKeepsTargetUnchanged asserts two-phase pull: no file is written when any file fails verification (CS-06).
func TestSyncDirsTwoPhaseKeepsTargetUnchanged(t *testing.T) {
	t.Setenv("SEASAGI_SYNC_HMAC_KEY", "test-sync-key")

	srcDir := t.TempDir()
	dstDir := t.TempDir()

	// Source dir: one valid envelope + one envelope signed with the wrong key that cannot pass verification.
	valid, err := sealSyncFile([]byte(`[{"name":"valid"}]`))
	if err != nil {
		t.Fatalf("seal valid config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "mcp_servers.json"), valid, 0o600); err != nil {
		t.Fatalf("write valid remote: %v", err)
	}
	bad, err := sealSyncPayload([]byte(`[{"name":"bad"}]`), "wrong-key")
	if err != nil {
		t.Fatalf("seal bad config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "prompt_presets.json"), bad, 0o600); err != nil {
		t.Fatalf("write bad remote: %v", err)
	}

	// The target dir already has old content, which must be kept intact after a two-phase pull failure.
	oldMCP := []byte(`[{"name":"local-old"}]`)
	oldPreset := []byte(`[{"name":"preset-old"}]`)
	if err := os.WriteFile(filepath.Join(dstDir, "mcp_servers.json"), oldMCP, 0o600); err != nil {
		t.Fatalf("seed local mcp: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dstDir, "prompt_presets.json"), oldPreset, 0o600); err != nil {
		t.Fatalf("seed local preset: %v", err)
	}

	if err := syncDirs(srcDir, dstDir, openSyncFile); err == nil {
		t.Fatal("存在验签失败文件时 syncDirs 必须返回错误")
	}

	gotMCP, err := os.ReadFile(filepath.Join(dstDir, "mcp_servers.json"))
	if err != nil {
		t.Fatalf("read local mcp: %v", err)
	}
	if string(gotMCP) != string(oldMCP) {
		t.Fatalf("验签失败时目标文件被修改: %s", gotMCP)
	}
	gotPreset, err := os.ReadFile(filepath.Join(dstDir, "prompt_presets.json"))
	if err != nil {
		t.Fatalf("read local preset: %v", err)
	}
	if string(gotPreset) != string(oldPreset) {
		t.Fatalf("验签失败时目标文件被修改: %s", gotPreset)
	}
}
