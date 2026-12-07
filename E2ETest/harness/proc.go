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

// Proc is an orchestrated service child process: name, health probe URL, and process handle.
type Proc struct {
	Name    string
	URL     string
	cmd     *exec.Cmd
	logPath string
}

// Start builds and launches the real platform-api and relay-gateway processes, returning once /healthz is ready.
// relay depends on platform (guardrail/node fetching), so platform must be ready first;
// t.Cleanup runs in LIFO order, which naturally gives "stop the downstream relay first, the upstream platform last".
func Start(t *testing.T, env *Env) (platform, relay *Proc) {
	t.Helper()
	pb, rb := buildBinaries(t, env)
	platform = startProc(t, env.Root, "platform-api", pb, env.PlatformEnv, env.PlatformURL)
	relay = startProc(t, env.Root, "relay-gateway", rb, env.RelayEnv, env.RelayURL)
	return platform, relay
}

// communityServerDir locates the community server repository root.
// SEASAGI_E2E_SERVER_DIR takes precedence as an explicit override; otherwise sibling directories are probed
// (go test's working directory is inside the E2ETest/harness or E2ETest/e2e package).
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

// workspaceRoot locates the SeasAGI workspace root (containing SeasAGI-Client/, SeasAGI-Server/, and E2ETest/).
// This open-source package does not reference enterprise repository paths.
func workspaceRoot(t *testing.T) string {
	t.Helper()
	if v := strings.TrimSpace(os.Getenv("SEASAGI_E2E_WORKSPACE")); v != "" {
		return v
	}
	// E2ETest lives at <workspace>/SeasAGI/E2ETest/ and the community server at <workspace>/SeasAGI/SeasAGI-Server/.
	for _, rel := range []string{"../../SeasAGI-Server", "../SeasAGI-Server"} {
		if _, err := os.Stat(filepath.Join(rel, "platform-api", "go.mod")); err == nil {
			abs, _ := filepath.Abs(rel)
			return filepath.Dir(abs)
		}
	}
	t.Fatalf("workspaceRoot: 未找到 SeasAGI 工作区根目录（可用 SEASAGI_E2E_WORKSPACE 显式指定）")
	return ""
}

// buildBinaries builds both service binaries (reusing the in-process cache).
// The two services are separate Go modules, so go build must run in each directory.
func buildBinaries(t *testing.T, env *Env) (platformBin, relayBin string) {
	t.Helper()
	dir := env.ServerDir
	platformBin = cachedBinary(t, "community-platform-api", filepath.Join(dir, "platform-api"), ".")
	relayBin = cachedBinary(t, "community-relay-gateway", filepath.Join(dir, "relay-gateway"), ".")
	return platformBin, relayBin
}

// startProc launches a service child process and polls /healthz until ready (30s timeout).
// HOME is redirected to root: the relay's channel.Store hardcodes the ~/.seasagi write path
// and relies on os.UserHomeDir() reading the HOME env var, so redirecting it gives zero-change data isolation.
func startProc(t *testing.T, root, name, bin string, extraEnv []string, baseURL string) *Proc {
	t.Helper()
	return startProcWithProbe(t, root, name, bin, extraEnv, baseURL, func() error {
		return waitHealthy(baseURL+"/healthz", 30*time.Second)
	})
}

// startProcWithProbe is like startProc but allows a custom readiness probe (the client gateway has no /healthz).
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
		// Diagnostics for failures: log path + tail content (the temp directory is reclaimed with t.TempDir).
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

// mergeEnv merges the system environment with the service env matrix, with matrix values winning for duplicate names.
// Old keys must really be removed before appending new ones: execve allows duplicate keys, while getenv returns the first match
// with undefined semantics (that is how macOS behaves), so a plain append would keep the old HOME effective and break isolation.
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

// waitHealthy polls GET /healthz until it returns 200 or times out, returning the last probe error.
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

// Kill terminates the child process immediately, used to simulate a process crash / control-plane loss (as opposed to stop's graceful SIGTERM).
func (p *Proc) Kill() {
	if p.cmd.ProcessState != nil {
		return
	}
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	_ = p.cmd.Wait()
}

// stop shuts the child process down gracefully: SIGTERM first (relay then flushes billing to disk),
// waiting up to 10s and falling back to SIGKILL if it has not exited.
func (p *Proc) stop() {
	if p.cmd.ProcessState != nil {
		return // Already exited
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

// dumpLogTail prints the tail of the process log (up to 16KB) to help locate failures.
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
