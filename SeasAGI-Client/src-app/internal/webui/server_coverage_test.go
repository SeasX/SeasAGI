package webui

import (
	"context"
	"embed"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// reserveFreePort 在回环地址上取一个当前空闲的端口，用于让测试可以连接真实的 HTTP 服务。
func reserveFreePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

// TestStartServesEndpoints 覆盖三个路由处理器以及 BaseContext，验证健康检查、
// 信息接口和静态资源入口都能正常响应。
func TestStartServesEndpoints(t *testing.T) {
	port := reserveFreePort(t)
	s := NewServer(embed.FS{}, port)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := s.Start(ctx); err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	defer s.Stop()

	base := "http://127.0.0.1:" + strconv.Itoa(port)
	client := &http.Client{Timeout: time.Second}

	// 等待监听就绪后校验 /api/health。
	var lastErr error
	ready := false
	for i := 0; i < 100; i++ {
		resp, err := client.Get(base + "/api/health")
		if err != nil {
			lastErr = err
			time.Sleep(20 * time.Millisecond)
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("/api/health status = %d, want 200", resp.StatusCode)
		}
		if len(body) == 0 {
			t.Fatal("/api/health returned empty body")
		}
		ready = true
		break
	}
	if !ready {
		t.Fatalf("server never became ready: %v", lastErr)
	}

	// 其余路由（/api/info 与静态文件入口 /）同样需要被请求到。
	for _, path := range []string{"/api/info", "/"} {
		resp, err := client.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

// TestStartListenError 覆盖端口被占用时 net.Listen 失败的错误分支。
func TestStartListenError(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer l.Close()

	port := l.Addr().(*net.TCPAddr).Port
	s := NewServer(embed.FS{}, port)
	if err := s.Start(context.Background()); err == nil {
		s.Stop()
		t.Fatal("expected Start to fail when the port is already in use")
	}
}
