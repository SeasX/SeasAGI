package harness

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Proc 是一个被编排的服务子进程：名称、健康探针地址与进程句柄。
type Proc struct {
	Name    string
	URL     string
	cmd     *exec.Cmd
	logPath string
}

// Start 编译并拉起 platform-api 与 relay-gateway 两个真实进程，等待 /healthz 就绪后返回。
// relay 依赖 platform（guardrail/节点拉取），因此 platform 必须先就绪；
// t.Cleanup 以 LIFO 顺序挂接，天然实现「下游 relay 先停、上游 platform 后停」。
func Start(t *testing.T, env *Env) (platform, relay *Proc) {
	t.Helper()
	pb, rb := buildBinaries(t, env)
	platform = startProc(t, env.Root, "platform-api", pb, env.PlatformEnv, env.PlatformURL)
	relay = startProc(t, env.Root, "relay-gateway", rb, env.RelayEnv, env.RelayURL)
	return platform, relay
}

// communityServerDir 定位社区版服务端仓库根目录。
// 优先读 SEASAGI_E2E_SERVER_DIR 显式覆盖，否则按兄弟目录探测
// （go test 的工作目录在 E2ETest/harness 或 E2ETest/e2e 包内）。
func communityServerDir(t *testing.T) string {
	t.Helper()
	if v := strings.TrimSpace(os.Getenv("SEASAGI_E2E_SERVER_DIR")); v != "" {
		return v
	}
	root := workspaceRoot(t)
	dir := filepath.Join(root, "SeasAGI-Server")
	if _, err := os.Stat(filepath.Join(dir, "platform-api", "go.mod")); err != nil {
		t.Fatalf("communityServerDir: 未找到社区服务端目录 %s（可用 SEASAGI_E2E_SERVER_DIR 显式指定）", dir)
	}
	return dir
}

// workspaceRoot 定位 SeasAGI 工作区根目录（包含 SeasAGI-Client/、SeasAGI-Server/ 与 E2ETest/）。
// 本开源包不引用企业版仓库路径。
func workspaceRoot(t *testing.T) string {
	t.Helper()
	if v := strings.TrimSpace(os.Getenv("SEASAGI_E2E_WORKSPACE")); v != "" {
		return v
	}
	// E2ETest 位于 <workspace>/SeasAGI/E2ETest/，社区服务端位于 <workspace>/SeasAGI/SeasAGI-Server/。
	for _, rel := range []string{"../../SeasAGI-Server", "../SeasAGI-Server"} {
		if _, err := os.Stat(filepath.Join(rel, "platform-api", "go.mod")); err == nil {
			abs, _ := filepath.Abs(rel)
			return filepath.Dir(abs)
		}
	}
	t.Fatalf("workspaceRoot: 未找到 SeasAGI 工作区根目录（可用 SEASAGI_E2E_WORKSPACE 显式指定）")
	return ""
}

// buildBinaries 编译两个服务二进制（进程内缓存复用）。
// 两个服务是独立 go module，必须在各自目录分别执行 go build。
func buildBinaries(t *testing.T, env *Env) (platformBin, relayBin string) {
	t.Helper()
	dir := env.ServerDir
	platformBin = cachedBinary(t, "community-platform-api", filepath.Join(dir, "platform-api"), ".")
	relayBin = cachedBinary(t, "community-relay-gateway", filepath.Join(dir, "relay-gateway"), ".")
	return platformBin, relayBin
}

// startProc 启动一个服务子进程并轮询 /healthz 就绪（30s 超时）。
// HOME 重定向到 root：relay 的 channel.Store 硬编码 ~/.seasagi 写路径，
// 依赖 os.UserHomeDir() 读 HOME 环境变量，重定向后即实现零改动的数据隔离。
func startProc(t *testing.T, root, name, bin string, extraEnv []string, baseURL string) *Proc {
	t.Helper()
	return startProcWithProbe(t, root, name, bin, extraEnv, baseURL, func() error {
		return waitHealthy(baseURL+"/healthz", 30*time.Second)
	})
}

// startProcWithProbe 与 startProc 相同，但允许自定义就绪探针（客户端网关没有 /healthz）。
func startProcWithProbe(t *testing.T, root, name, bin string, extraEnv []string, baseURL string, probe func() error) *Proc {
	t.Helper()
	logPath := filepath.Join(root, name+".log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		t.Fatalf("startProc: 打开日志 %s: %v", logPath, err)
	}

	cmd := exec.Command(bin)
	cmd.Dir = root
	cmd.Env = mergeEnv(append([]string{"HOME=" + root}, extraEnv...))
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		t.Fatalf("startProc: 启动 %s: %v", name, err)
	}

	p := &Proc{Name: name, URL: baseURL, cmd: cmd, logPath: logPath}
	t.Cleanup(func() {
		p.stop()
		// 测试失败时保留诊断线索：日志路径 + 尾部内容（临时目录随 t.TempDir 自动回收）。
		if t.Failed() {
			p.dumpLogTail(t)
		}
		_ = logFile.Close()
	})

	if err := probe(); err != nil {
		p.dumpLogTail(t)
		t.Fatalf("startProc: %s 未在 30s 内就绪: %v（完整日志: %s）", name, err, logPath)
	}
	return p
}

// mergeEnv 合并系统环境与服务 env 矩阵，同名变量以矩阵值生效。
// 必须真删除旧键再追加新值：execve 允许重复键，而 getenv 取首个匹配的
// 语义未定义（macOS 即如此），直接 append 会让旧 HOME 继续生效、隔离失效。
func mergeEnv(extra []string) []string {
	overrides := make(map[string]struct{}, len(extra))
	for _, kv := range extra {
		k, _, _ := strings.Cut(kv, "=")
		overrides[k] = struct{}{}
	}
	env := make([]string, 0, len(os.Environ())+len(extra))
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if _, dup := overrides[k]; dup {
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

// waitHealthy 轮询 GET /healthz 直到返回 200 或超时，返回最后一次探测错误。
func waitHealthy(url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	var lastErr error = fmt.Errorf("尚未探测")
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			lastErr = fmt.Errorf("healthz 返回 %d", resp.StatusCode)
		} else {
			lastErr = err
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("等待就绪超时，最后一次探测: %w", lastErr)
}

// Kill 立即终止子进程，用于模拟进程崩溃/控制面失联（区别于 stop 的优雅 SIGTERM）。
func (p *Proc) Kill() {
	if p.cmd.ProcessState != nil {
		return
	}
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	_ = p.cmd.Wait()
}

// stop 优雅停止子进程：先 SIGTERM（relay 收到后 billing.Flush 落盘），
// 最多等 10s，仍未退出则 SIGKILL 兜底。
func (p *Proc) stop() {
	if p.cmd.ProcessState != nil {
		return // 已退出
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		_ = p.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = p.cmd.Process.Kill()
		<-done
	}
}

// dumpLogTail 打印进程日志尾部（最多 16KB）辅助失败定位。
func (p *Proc) dumpLogTail(t *testing.T) {
	f, err := os.Open(p.logPath)
	if err != nil {
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > 16<<10 {
		_, _ = f.Seek(-16<<10, io.SeekEnd)
	}
	data, _ := io.ReadAll(f)
	t.Logf("=== %s 日志尾部（完整日志: %s）===\n%s", p.Name, p.logPath, data)
}
