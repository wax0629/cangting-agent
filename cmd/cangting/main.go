// Command cangting starts the Cangting AI sales workbench server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/wax0629/cangting-agent/internal/agent"
	"github.com/wax0629/cangting-agent/internal/server"
	"github.com/wax0629/cangting-agent/internal/workspace"
	"github.com/wax0629/cangting-agent/internal/workspace/seed"
)

const (
	defaultAddr       = ":8080"
	defaultDataDir    = ".runtime/data"
	envAddr           = "CANGTING_ADDR"
	envPort           = "PORT"
	envDataDir        = "CANGTING_DATA_DIR"
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 120 * time.Second
	shutdownTimeout   = 10 * time.Second
)

var appVersion = "v0.1.0-dev"

type cliConfig struct {
	Addr    string
	DataDir string
}

type runDeps struct {
	lookupEnv func(string) (string, bool)
	stdout    io.Writer
	stderr    io.Writer
	onReady   func(addr string)
}

func main() {
	os.Exit(mainExit())
}

func mainExit() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], runDeps{
		lookupEnv: os.LookupEnv,
		stdout:    os.Stdout,
		stderr:    os.Stderr,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "cangting: %v\n", err)
		return 1
	}
	return 0
}

func run(ctx context.Context, args []string, deps runDeps) error {
	if deps.lookupEnv == nil {
		deps.lookupEnv = os.LookupEnv
	}
	if deps.stdout == nil {
		deps.stdout = io.Discard
	}
	if deps.stderr == nil {
		deps.stderr = io.Discard
	}

	cfg, showVersion, err := parseCLI(args, deps.lookupEnv, deps.stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if showVersion {
		_, err := fmt.Fprintf(deps.stdout, "cangting-agent %s\n", appVersion)
		return err
	}
	return runServer(ctx, cfg, deps)
}

func parseCLI(args []string, lookupEnv func(string) (string, bool), stderr io.Writer) (cliConfig, bool, error) {
	if len(args) > 0 && args[0] == "version" {
		if len(args) > 1 {
			return cliConfig{}, false, fmt.Errorf("version subcommand does not accept extra arguments: %v", args[1:])
		}
		return cliConfig{}, true, nil
	}

	defaultListenAddr := resolveDefaultAddr(lookupEnv)
	defaultWorkspaceDir := resolveDefaultDataDir(lookupEnv)

	fs := flag.NewFlagSet("cangting", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var cfg cliConfig
	fs.StringVar(&cfg.Addr, "addr", defaultListenAddr, "HTTP listen address (env: CANGTING_ADDR, fallback: PORT, default :8080)")
	fs.StringVar(&cfg.DataDir, "data-dir", defaultWorkspaceDir, "workspace data directory (env: CANGTING_DATA_DIR, default .runtime/data)")

	if err := fs.Parse(args); err != nil {
		return cliConfig{}, false, err
	}
	if fs.NArg() > 0 {
		return cliConfig{}, false, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	cfg.Addr = strings.TrimSpace(cfg.Addr)
	cfg.DataDir = strings.TrimSpace(cfg.DataDir)
	if cfg.Addr == "" {
		return cliConfig{}, false, errors.New("addr must not be empty")
	}
	if cfg.DataDir == "" {
		return cliConfig{}, false, errors.New("data-dir must not be empty")
	}
	return cfg, false, nil
}

func resolveDefaultAddr(lookupEnv func(string) (string, bool)) string {
	if lookupEnv != nil {
		if v, ok := lookupEnv(envAddr); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		if v, ok := lookupEnv(envPort); ok && strings.TrimSpace(v) != "" {
			p := strings.TrimSpace(v)
			if strings.HasPrefix(p, ":") {
				return p
			}
			return ":" + p
		}
	}
	return defaultAddr
}

func resolveDefaultDataDir(lookupEnv func(string) (string, bool)) string {
	if lookupEnv != nil {
		if v, ok := lookupEnv(envDataDir); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return defaultDataDir
}

func runServer(ctx context.Context, cfg cliConfig, deps runDeps) error {
	logger := log.New(deps.stderr, "[cangting] ", log.LstdFlags)

	mgr, err := workspace.New(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("init workspace: %w", err)
	}
	seeded, err := seed.EnsureInitialized(mgr.DataDir())
	if err != nil {
		return fmt.Errorf("init seed assets: %w", err)
	}
	if seeded {
		logger.Printf("initialized factory seed workspace at %s", mgr.DataDir())
	}

	svc, err := agent.NewService(ctx, agent.Config{
		Workspace: mgr,
		DataDir:   mgr.DataDir(),
		LookupEnv: deps.lookupEnv,
	})
	if err != nil {
		return fmt.Errorf("init agent service: %w", err)
	}
	if err := svc.Start(ctx); err != nil {
		_ = svc.Close()
		return fmt.Errorf("start agent service: %w", err)
	}

	models := svc.ListModels()
	if len(models) == 0 {
		logger.Printf("no LLM API keys configured (set %s and/or %s to enable AI Copilot and outbound firewall review); workspace browsing and manual editing remain available",
			agent.EnvGeminiAPIKey, agent.EnvDeepSeekAPIKey)
	} else {
		logger.Printf("agent runtime ready: default_model=%s firewall_model=%s models=%d",
			svc.DefaultModel(), svc.FirewallModel(), len(models))
	}

	srv, err := server.New(server.Config{
		Workspace: mgr,
		Reviewer:  svc.Reviewer(),
		Agent:     server.NewAgentAdapter(svc),
	})
	if err != nil {
		_ = svc.Close()
		return fmt.Errorf("init HTTP server: %w", err)
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		srv.Close()
		_ = svc.Close()
		return fmt.Errorf("listen %s: %w", cfg.Addr, err)
	}

	httpSrv := &http.Server{
		Handler:           srv,
		ErrorLog:          logger,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- httpSrv.Serve(ln)
	}()

	boundAddr := ln.Addr().String()
	logger.Printf("listening on %s (data_dir=%s)", boundAddr, mgr.DataDir())
	if deps.onReady != nil {
		deps.onReady(boundAddr)
	}

	select {
	case <-ctx.Done():
		logger.Printf("shutdown signal received, draining connections...")
		// Close long-lived SSE streams first so httpSrv.Shutdown only waits for finite REST requests.
		srv.Close()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		shutdownErr := httpSrv.Shutdown(shutdownCtx)
		if shutdownErr != nil {
			_ = httpSrv.Close()
		}

		serveErr := <-serveErrCh
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		closeErr := svc.Close()
		return errors.Join(shutdownErr, serveErr, closeErr)

	case serveErr := <-serveErrCh:
		srv.Close()
		closeErr := svc.Close()
		if errors.Is(serveErr, http.ErrServerClosed) {
			return closeErr
		}
		return errors.Join(serveErr, closeErr)
	}
}
