package sync

import (
	"strings"
	"testing"
)

// --- Bundle ---

func TestBuildSerializeError(t *testing.T) {
	builder := NewBundleBuilder()
	// channel cannot be serialized by json.Marshal, triggering the Build error branch
	settings := map[string]interface{}{"bad": make(chan int)}
	if _, err := builder.Build(settings, nil, nil, nil, nil, nil); err == nil {
		t.Fatal("不可序列化内容应导致 Build 失败")
	}
}

func TestSerializeBundleError(t *testing.T) {
	bundle := &ConfigBundle{Settings: map[string]interface{}{"bad": func() {}}}
	if _, err := SerializeBundle(bundle); err == nil {
		t.Fatal("不可序列化内容应导致 SerializeBundle 失败")
	}
}

func TestParseBundleInvalidJSON(t *testing.T) {
	if _, err := ParseBundle("not-json"); err == nil {
		t.Fatal("非法 JSON 应返回错误")
	}
}

// --- HMAC convenience helpers ---

func TestSignAndVerifyWithKey(t *testing.T) {
	data := []byte("payload-for-convenience")
	sig := SignWithKey(data, "secret")

	if !VerifySignatureWithKey(data, sig, "secret") {
		t.Fatal("同密钥应验证通过")
	}
	if VerifySignatureWithKey(data, sig, "other-secret") {
		t.Fatal("不同密钥应验证失败")
	}
}

func TestFormatSignatureError(t *testing.T) {
	msg := FormatSignatureError("expired")
	if !strings.Contains(msg, "expired") {
		t.Fatalf("格式化输出不正确: %s", msg)
	}
}
