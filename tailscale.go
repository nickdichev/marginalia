package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// StartTailscaleServe runs `tailscale serve` in the foreground as a child
// process, so the tailnet mapping disappears when marginalia exits.
func StartTailscaleServe(httpsPort, localPort int) (string, func(), error) {
	if _, err := exec.LookPath("tailscale"); err != nil {
		return "", nil, errors.New("tailscale CLI not found on PATH")
	}
	out, err := exec.Command("tailscale", "status", "--json").Output()
	if err != nil {
		return "", nil, fmt.Errorf("tailscale status: %w", err)
	}
	var st struct {
		BackendState string
		Self         struct{ DNSName string }
	}
	if err := json.Unmarshal(out, &st); err != nil {
		return "", nil, err
	}
	if st.BackendState != "Running" {
		return "", nil, fmt.Errorf("tailscale is %s", st.BackendState)
	}
	host := strings.TrimSuffix(st.Self.DNSName, ".")

	var buf syncBuffer
	cmd := exec.Command("tailscale", "serve", fmt.Sprintf("--https=%d", httpsPort), fmt.Sprintf("http://127.0.0.1:%d", localPort))
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Start(); err != nil {
		return "", nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case <-done:
		msg := strings.TrimSpace(buf.String())
		if strings.Contains(msg, "Access denied") || strings.Contains(msg, "permission") {
			msg += "\n           fix once with: sudo tailscale set --operator=$USER"
		}
		return "", nil, fmt.Errorf("tailscale serve exited: %s", msg)
	case <-time.After(1500 * time.Millisecond):
	}

	url := fmt.Sprintf("https://%s", host)
	if httpsPort != 443 {
		url += fmt.Sprintf(":%d", httpsPort)
	}
	stop := func() {
		cmd.Process.Signal(os.Interrupt)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			cmd.Process.Kill()
		}
	}
	return url, stop, nil
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
