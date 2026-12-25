package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestParseCLIAndEnvFallbacks(t *testing.T) {
	cases := []struct {
		name        string
		args        []string
		env         map[string]string
		wantVersion bool
		wantAddr    string
		wantDataDir string
		wantErr     bool
	}{
		{
			name:        "version subcommand",
			args:        []string{"version"},
			wantVersion: true,
		},
		{
			name:    "version with extra arg fails",
			args:    []string{"version", "extra"},
			wantErr: true,
		},
		{
			name:        "defaults without flags or env",
			args:        nil,
			wantAddr:    ":8080",
			wantDataDir: ".runtime/data",
		},
		{
			name:        "PORT env fallback adds colon",
			env:         map[string]string{"PORT": "9090"},
			wantAddr:    ":9090",
			wantDataDir: ".runtime/data",
		},
		{
			name:        "PORT env with leading colon preserved",
			env:         map[string]string{"PORT": ":9091"},
			wantAddr:    ":9091",
			wantDataDir: ".runtime/data",
		},
		{
			name:        "CANGTING_ADDR overrides PORT",
			env:         map[string]string{"CANGTING_ADDR": "127.0.0.1:7777", "PORT": "9090"},
			wantAddr:    "127.0.0.1:7777",
			wantDataDir: ".runtime/data",
		},
		{
			name:        "CANGTING_DATA_DIR overrides default",
			env:         map[string]string{"CANGTING_DATA_DIR": "/tmp/custom-data"},
			wantAddr:    ":8080",
			wantDataDir: "/tmp/custom-data",
		},
		{
			name:        "CLI flags override all env vars",
			args:        []string{"--addr", "127.0.0.1:18080", "--data-dir", "/tmp/flag-data"},
			env:         map[string]string{"CANGTING_ADDR": ":9000", "PORT": "9001", "CANGTING_DATA_DIR": "/tmp/env-data"},
			wantAddr:    "127.0.0.1:18080",
			wantDataDir: "/tmp/flag-data",
		},
		{
			name:    "empty addr rejected",
			args:    []string{"--addr", "   "},
			wantErr: true,
		},
		{
			name:    "empty data-dir rejected",
			args:    []string{"--data-dir", ""},
			wantErr: true,
		},
		{
			name:    "unexpected positional arg rejected",
			args:    []string{"serve"},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			lookup := func(k string) (string, bool) {
				v, ok := tc.env[k]
				return v, ok
			}
			cfg, showVer, err := parseCLI(tc.args, lookup, &stderr)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got cfg=%+v showVer=%v", cfg, showVer)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if showVer != tc.wantVersion {
				t.Fatalf("showVersion = %v, want %v", showVer, tc.wantVersion)
			}
			if !tc.wantVersion {
				if cfg.Addr != tc.wantAddr || cfg.DataDir != tc.wantDataDir {
					t.Fatalf("got cfg=%+v, want addr=%q dataDir=%q", cfg, tc.wantAddr, tc.wantDataDir)
				}
			}
		})
	}
}

func TestRunVersionSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run(context.Background(), []string{"version"}, runDeps{
		stdout: &stdout,
		stderr: &stderr,
	})
	if err != nil {
		t.Fatalf("run version: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(stdout.String()), "cangting-agent ") {
		t.Fatalf("unexpected version output: %q", stdout.String())
	}
}

func TestRunServerLifecycleDegradedModeAndGracefulShutdown(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "workspace")
	emptyEnv := func(string) (string, bool) { return "", false }

	startOnce := func(t *testing.T) (addr string, cancel context.CancelFunc, doneCh <-chan error, stderr *lockedBuffer) {
		t.Helper()
		ctx, cancelFn := context.WithCancel(context.Background())
		readyCh := make(chan string, 1)
		errCh := make(chan error, 1)
		var outBuf, errBuf lockedBuffer

		go func() {
			errCh <- run(ctx, []string{"--addr", "127.0.0.1:0", "--data-dir", dataDir}, runDeps{
				lookupEnv: emptyEnv,
				stdout:    &outBuf,
				stderr:    &errBuf,
				onReady: func(bound string) {
					readyCh <- bound
				},
			})
		}()

		select {
		case bound := <-readyCh:
			return bound, cancelFn, errCh, &errBuf
		case err := <-errCh:
			cancelFn()
			t.Fatalf("server exited prematurely: %v (stderr=%s)", err, errBuf.String())
		case <-time.After(10 * time.Second):
			cancelFn()
			var exitErr error
			select {
			case exitErr = <-errCh:
			case <-time.After(2 * time.Second):
			}
			t.Fatalf("timed out waiting for server startup (exitErr=%v, stderr=%s)", exitErr, errBuf.String())
		}
		return "", nil, nil, nil
	}

	addr, cancel, doneCh, stderr := startOnce(t)
	baseURL := "http://" + addr

	resp, err := http.Get(baseURL + "/healthz")
	if err != nil {
		cancel()
		t.Fatalf("GET /healthz: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"ok"`) {
		cancel()
		t.Fatalf("GET /healthz status=%d body=%s", resp.StatusCode, string(body))
	}

	resp, err = http.Get(baseURL + "/api/projects")
	if err != nil {
		cancel()
		t.Fatalf("GET /api/projects: %v", err)
	}
	var projList struct {
		Projects []struct {
			ID string `json:"id"`
		} `json:"projects"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&projList); err != nil {
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("decode /api/projects: %v", err)
	}
	_ = resp.Body.Close()
	if len(projList.Projects) != 3 {
		cancel()
		t.Fatalf("expected 3 seeded projects, got %d", len(projList.Projects))
	}

	resp, err = http.Get(baseURL + "/api/models")
	if err != nil {
		cancel()
		t.Fatalf("GET /api/models: %v", err)
	}
	modelsBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(modelsBody), `"models":[]`) {
		cancel()
		t.Fatalf("GET /api/models status=%d body=%s", resp.StatusCode, string(modelsBody))
	}

	// Open a long-lived SSE connection before triggering shutdown to ensure Shutdown never hangs.
	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, baseURL+"/api/events", nil)
	if err != nil {
		cancel()
		t.Fatalf("NewRequest SSE: %v", err)
	}
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		cancel()
		t.Fatalf("GET /api/events: %v", err)
	}
	defer func() { _ = sseResp.Body.Close() }()
	if sseResp.StatusCode != http.StatusOK || !strings.HasPrefix(sseResp.Header.Get("Content-Type"), "text/event-stream") {
		cancel()
		t.Fatalf("unexpected SSE response: status=%d ct=%q", sseResp.StatusCode, sseResp.Header.Get("Content-Type"))
	}

	// Edit company manual to verify subsequent startup preserves edits (idempotent seed.EnsureInitialized).
	const editedManual = "# 人工保存后的产品手册\n\n重启后不应被覆盖。\n"
	putReq, err := http.NewRequest(http.MethodPut, baseURL+"/api/company/manual", strings.NewReader(`{"content":"`+strings.ReplaceAll(editedManual, "\n", `\n`)+`"}`))
	if err != nil {
		cancel()
		t.Fatalf("NewRequest PUT manual: %v", err)
	}
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		cancel()
		t.Fatalf("PUT manual: %v", err)
	}
	_ = putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("PUT manual status=%d", putResp.StatusCode)
	}

	// Trigger graceful shutdown while SSE is still open.
	cancel()
	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("graceful shutdown returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("graceful shutdown timed out with active SSE stream")
	}

	if !strings.Contains(stderr.String(), "no LLM API keys configured") {
		t.Fatalf("expected degraded-mode notice in logs, got:\n%s", stderr.String())
	}

	// Restart on the same dataDir and verify manual edit survived idempotent seed init.
	addr2, cancel2, doneCh2, _ := startOnce(t)
	defer func() {
		cancel2()
		if err := <-doneCh2; err != nil {
			t.Errorf("second graceful shutdown returned error: %v", err)
		}
	}()

	rawManual, err := os.ReadFile(filepath.Join(dataDir, "company", "product-manual.md"))
	if err != nil {
		t.Fatalf("read persisted manual: %v", err)
	}
	if string(rawManual) != editedManual {
		t.Fatalf("second startup overwrote existing manual: got %q", string(rawManual))
	}

	resp2, err := http.Get("http://" + addr2 + "/healthz")
	if err != nil {
		t.Fatalf("second startup GET /healthz: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("second startup /healthz = %d", resp2.StatusCode)
	}
}

func TestMainExitRealSIGTERM(t *testing.T) {
	if os.Getenv("CANGTING_TEST_RUN_MAIN_EXIT") == "1" {
		os.Args = []string{"cangting", "--addr", "127.0.0.1:0", "--data-dir", os.Getenv("CANGTING_TEST_DATA_DIR")}
		os.Exit(mainExit())
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	dataDir := filepath.Join(t.TempDir(), "sigterm-workspace")
	cmd := exec.Command(exe, "-test.run=^TestMainExitRealSIGTERM$")
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"CANGTING_TEST_RUN_MAIN_EXIT=1",
		"CANGTING_TEST_DATA_DIR=" + dataDir,
	}

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatalf("StderrPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("cmd.Start: %v", err)
	}

	addrCh := make(chan string, 1)
	var logs lockedBuffer
	go func() {
		scanner := bufio.NewScanner(stderrPipe)
		for scanner.Scan() {
			line := scanner.Text()
			_, _ = logs.Write([]byte(line + "\n"))
			const marker = "listening on "
			if idx := strings.Index(line, marker); idx >= 0 {
				rest := line[idx+len(marker):]
				if addr, _, ok := strings.Cut(rest, " "); ok && addr != "" {
					select {
					case addrCh <- addr:
					default:
					}
				}
			}
		}
	}()

	var boundAddr string
	select {
	case boundAddr = <-addrCh:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("timed out waiting for child process to listen; stderr:\n%s", logs.String())
	}

	resp, err := http.Get("http://" + boundAddr + "/healthz")
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("GET /healthz on child process: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("child /healthz status = %d, want 200", resp.StatusCode)
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("send SIGTERM: %v", err)
	}

	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	select {
	case err := <-waitDone:
		if err != nil {
			t.Fatalf("child exited with error after SIGTERM: %v\nstderr:\n%s", err, logs.String())
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		waitErr := <-waitDone
		t.Fatalf("child did not exit cleanly after SIGTERM (killWaitErr=%v)\nstderr:\n%s", waitErr, logs.String())
	}
}
