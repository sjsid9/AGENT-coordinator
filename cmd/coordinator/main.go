// Command coordinator runs a team of coding agents (Claude Code, Codex,
// Cursor) as one: as an HTTP server, or once from the command line.
//
//	coordinator -config team.json serve
//	coordinator -config team.json run "add input validation to the signup form"
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/sjsid9/AGENT-coordinator/internal/config"
	"github.com/sjsid9/AGENT-coordinator/internal/coordinator"
	"github.com/sjsid9/AGENT-coordinator/internal/server"
)

func main() {
	if err := realMain(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func realMain() error {
	cfgPath := flag.String("config", "team.json", "path to the team config file")
	listen := flag.String("listen", "", "HTTP address (overrides the config)")
	workdir := flag.String("workdir", "", "directory the agents work in (overrides the config)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), `Usage:
  coordinator [flags] serve          start the HTTP server
  coordinator [flags] run "<task>"   run one task and print the final answer

Flags:
`)
		flag.PrintDefaults()
	}
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if *listen != "" {
		cfg.Listen = *listen
	}
	if *workdir != "" {
		cfg.WorkDir = *workdir
	}
	coord, err := coordinator.New(cfg)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch cmd := flag.Arg(0); cmd {
	case "serve", "":
		return serve(ctx, cfg, coord)
	case "run":
		task := strings.TrimSpace(strings.Join(flag.Args()[1:], " "))
		if task == "" {
			return errors.New(`usage: coordinator run "<task>"`)
		}
		return runOnce(ctx, coord, task)
	default:
		flag.Usage()
		return fmt.Errorf("unknown command %q", cmd)
	}
}

func serve(ctx context.Context, cfg *config.Config, coord *coordinator.Coordinator) error {
	token := os.Getenv("COORDINATOR_TOKEN")
	if token == "" && !isLoopback(cfg.Listen) {
		return server.ErrNoToken
	}
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           logRequests(server.New(coord, token).Handler()),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Printf("coordinator listening on http://%s with %d agents (lead: %s), workdir %s",
		cfg.Listen, len(cfg.Agents), orNone(cfg.Lead), cfg.WorkDir)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Print("shutting down: stopping running tasks")
	shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	coord.Shutdown(shutCtx)
	return srv.Shutdown(shutCtx)
}

func runOnce(ctx context.Context, coord *coordinator.Coordinator, task string) error {
	t, err := coord.Submit(task, coordinator.Options{})
	if err != nil {
		return err
	}
	last := map[string]coordinator.Status{}
	var lastTask coordinator.Status
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	report := func() coordinator.Snapshot {
		s := t.Snapshot()
		for _, a := range s.Agents {
			if last[a.Agent] != a.Status {
				fmt.Fprintf(os.Stderr, "[%s/%s] %s\n", a.Agent, a.Provider, a.Status)
				last[a.Agent] = a.Status
			}
		}
		if s.Status != lastTask {
			fmt.Fprintf(os.Stderr, "[task] %s\n", s.Status)
			lastTask = s.Status
		}
		return s
	}
	for {
		report()
		select {
		case <-t.Done():
			s := report()
			for _, w := range s.Warnings {
				fmt.Fprintln(os.Stderr, "[warning]", w)
			}
			fmt.Println(s.Final)
			if s.Status != coordinator.StatusDone {
				return fmt.Errorf("task %s: %s", s.Status, s.Error)
			}
			return nil
		case <-ctx.Done():
			coord.Cancel(t.ID())
			<-t.Done()
			return errors.New("interrupted")
		case <-tick.C:
		}
	}
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		h.ServeHTTP(w, r)
		log.Printf("%s %s (%s)", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
	})
}
