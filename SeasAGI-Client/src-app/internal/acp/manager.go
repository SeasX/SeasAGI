// Package acp provides ACP (Agent Client Protocol) subprocess management and a registry.
//
// Status: experimental, not wired into the production path: main/app neither creates nor calls this package,
// and only this package's tests reference it across the repo. Before reuse, process lifecycle cleanup and failure reconnection must be added.
package acp

import (
	"bufio"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// AcpSession represents a CLI agent session.
type AcpSession struct {
	ID        string
	Binary    string
	Args      []string
	cmd       *exec.Cmd
	stdin     chan string
	stdout    chan string
	stderr    chan string
	cancel    context.CancelFunc
	mu        sync.Mutex
	startedAt time.Time
}

// AcpManager manages CLI agent subprocesses.
type AcpManager struct {
	mu       sync.Mutex
	sessions map[string]*AcpSession
	registry *Registry
}

// NewAcpManager creates an ACP manager.
func NewAcpManager() *AcpManager {
	return &AcpManager{
		sessions: make(map[string]*AcpSession),
		registry: NewRegistry(),
	}
}

// Spawn starts a CLI agent subprocess.
func (m *AcpManager) Spawn(agentID, binary string, args []string, env []string) (*AcpSession, error) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, binary, args...)
	if len(env) > 0 {
		cmd.Env = env
	}

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("create stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("create stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("create stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start process: %w", err)
	}

	session := &AcpSession{
		ID:        agentID,
		Binary:    binary,
		Args:      args,
		cmd:       cmd,
		stdin:     make(chan string, 16),
		stdout:    make(chan string, 64),
		stderr:    make(chan string, 64),
		cancel:    cancel,
		startedAt: time.Now(),
	}

	// Goroutine that writes to stdin
	go func() {
		for line := range session.stdin {
			_, err := stdinPipe.Write([]byte(line + "\n"))
			if err != nil {
				return
			}
		}
		stdinPipe.Close()
	}()

	// Goroutine that reads stdout
	go func() {
		scanner := bufio.NewScanner(stdoutPipe)
		for scanner.Scan() {
			session.stdout <- scanner.Text()
		}
	}()

	// Goroutine that reads stderr
	go func() {
		scanner := bufio.NewScanner(stderrPipe)
		for scanner.Scan() {
			session.stderr <- scanner.Text()
		}
	}()

	m.mu.Lock()
	m.sessions[agentID] = session
	m.mu.Unlock()

	return session, nil
}

// SendPrompt sends a prompt and waits for the response.
// It uses 2s of idle detection to decide the response is complete, with a 120s timeout.
func (m *AcpManager) SendPrompt(sessionID, prompt string, timeoutMs int) (string, error) {
	m.mu.Lock()
	session, ok := m.sessions[sessionID]
	m.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("session %s not found", sessionID)
	}

	if timeoutMs <= 0 {
		timeoutMs = 120000
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond
	idleTimeout := 2 * time.Second

	// Send the prompt
	session.stdin <- prompt

	// Collect the response with 2s idle detection
	var output strings.Builder
	deadline := time.Now().Add(timeout)
	idleTimer := time.NewTimer(idleTimeout)
	defer idleTimer.Stop()

	for {
		select {
		case line := <-session.stdout:
			output.WriteString(line)
			output.WriteString("\n")
			// Reset the idle timer
			if !idleTimer.Stop() {
				<-idleTimer.C
			}
			idleTimer.Reset(idleTimeout)

		case <-idleTimer.C:
			// No new output for 2s, treat the response as complete
			return output.String(), nil

		case <-time.After(time.Until(deadline)):
			return output.String(), fmt.Errorf("timeout after %dms", timeoutMs)
		}
	}
}

// Kill terminates the session process. It sends SIGTERM first, then SIGKILL after 5s.
func (m *AcpManager) Kill(sessionID string) bool {
	m.mu.Lock()
	session, ok := m.sessions[sessionID]
	m.mu.Unlock()
	if !ok {
		return false
	}

	session.cancel()

	// Wait for the process to exit
	done := make(chan struct{})
	go func() {
		session.cmd.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		// Still not exited 5s after SIGTERM, force SIGKILL
		if session.cmd.Process != nil {
			session.cmd.Process.Kill()
		}
	}

	m.mu.Lock()
	delete(m.sessions, sessionID)
	m.mu.Unlock()

	close(session.stdin)
	return true
}

// GetSession returns the specified session.
func (m *AcpManager) GetSession(sessionID string) (*AcpSession, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionID]
	return s, ok
}

// ListSessions returns all session IDs.
func (m *AcpManager) ListSessions() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		ids = append(ids, id)
	}
	return ids
}

// Registry returns the registry.
func (m *AcpManager) Registry() *Registry {
	return m.registry
}
