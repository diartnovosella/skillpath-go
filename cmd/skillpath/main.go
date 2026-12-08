// Command skillpath runs the learning-path web service.
//
// Configuration comes from flags, which default to environment variables:
//
//	ADDR               listen address (default ":8080")
//	DATA_FILE          JSON store path (default "data/skillpath.json")
//	ANTHROPIC_API_KEY  enables the LLM features (optional)
//	ANTHROPIC_MODEL    model id (default "claude-opus-5-5")
//	ANTHROPIC_BASE_URL API host (default "https://api.anthropic.com")
//	LLM_TIMEOUT        timeout per agent call (default "20s")
//	LLM_FORCE_FAIL     "1" starts with every LLM call failing (demo)
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	skillpath "github.com/diartnovosella2/skillpath-go"
	"github.com/diartnovosella2/skillpath-go/internal/agent"
	"github.com/diartnovosella2/skillpath-go/internal/goal"
	"github.com/diartnovosella2/skillpath-go/internal/graph"
	"github.com/diartnovosella2/skillpath-go/internal/llm"
	"github.com/diartnovosella2/skillpath-go/internal/service"
	"github.com/diartnovosella2/skillpath-go/internal/store"
	"github.com/diartnovosella2/skillpath-go/internal/web"
)

type config struct {
	addr       string
	dataFile   string
	model      string
	llmTimeout time.Duration
	forceFail  bool
	apiKey     string // from the environment only, never a flag
	baseURL    string
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := loadConfig(os.Args[1:])
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(2)
	}
	if err := run(cfg, log); err != nil {
		log.Error("exit", "err", err)
		os.Exit(1)
	}
}

func loadConfig(args []string) (config, error) {
	timeout, err := time.ParseDuration(envOr("LLM_TIMEOUT", "20s"))
	if err != nil {
		return config{}, fmt.Errorf("LLM_TIMEOUT: %w", err)
	}
	cfg := config{apiKey: os.Getenv("ANTHROPIC_API_KEY"), baseURL: envOr("ANTHROPIC_BASE_URL", llm.DefaultBaseURL)}
	fs := flag.NewFlagSet("skillpath", flag.ContinueOnError)
	fs.StringVar(&cfg.addr, "addr", envOr("ADDR", ":8080"), "listen address")
	fs.StringVar(&cfg.dataFile, "data", envOr("DATA_FILE", "data/skillpath.json"), "path of the JSON store")
	fs.StringVar(&cfg.model, "model", envOr("ANTHROPIC_MODEL", llm.DefaultModel), "Anthropic model id")
	fs.DurationVar(&cfg.llmTimeout, "llm-timeout", timeout, "timeout per LLM-backed agent call")
	fs.BoolVar(&cfg.forceFail, "llm-force-fail", os.Getenv("LLM_FORCE_FAIL") == "1", "start with every LLM call failing")
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	return cfg, nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func run(cfg config, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	g, err := graph.Load(bytes.NewReader(skillpath.SkillsJSON))
	if err != nil {
		return fmt.Errorf("load skill graph: %w", err)
	}
	goals, err := goal.Default(g)
	if err != nil {
		return fmt.Errorf("load goals: %w", err)
	}
	st, err := store.OpenFile(cfg.dataFile)
	if err != nil {
		return err
	}

	client := llm.New(cfg.apiKey, llm.WithModel(cfg.model), llm.WithBaseURL(cfg.baseURL))
	ag := agent.New(client, g, goals,
		agent.WithTimeout(cfg.llmTimeout),
		agent.WithLogger(log),
		agent.WithForceFail(cfg.forceFail),
	)
	if ok, reason := ag.Status(); ok {
		log.Info("LLM features on", "model", client.Model(), "timeout", cfg.llmTimeout)
	} else {
		log.Info("LLM features off, using rule-based fallbacks", "reason", reason)
	}

	ui, err := web.New(service.New(st, g, goals, ag), web.Config{Model: client.Model()}, log)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.addr,
		Handler:           ui.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      2*cfg.llmTimeout + 15*time.Second, // a request may wait for LLM calls
		IdleTimeout:       time.Minute,
	}

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.addr, "data", cfg.dataFile)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
