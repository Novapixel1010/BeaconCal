// Command beaconcal runs the BeaconCal server.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // embed the IANA zone database for minimal containers

	"github.com/novapixel1010/beaconcal/internal/profile"
	"github.com/novapixel1010/beaconcal/server"
	"github.com/novapixel1010/beaconcal/store"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	level := slog.LevelInfo
	if strings.EqualFold(os.Getenv("BEACONCAL_LOG_LEVEL"), "debug") {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	prof, err := profile.FromEnv()
	if err != nil {
		log.Error("invalid configuration", "error", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, prof.DSN)
	if err != nil {
		log.Error("failed to open database", "path", prof.DSN, "error", err)
		os.Exit(1)
	}
	defer st.Close()

	srv, err := server.New(ctx, prof, st, log)
	if err != nil {
		log.Error("failed to start", "error", err)
		os.Exit(1)
	}
	if err := srv.ListenAndServe(ctx); err != nil {
		log.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

// healthcheck probes the local server; used by the container HEALTHCHECK
// because the distroless image has no shell or wget.
func healthcheck() int {
	addr := os.Getenv("BEACONCAL_ADDR")
	if addr == "" {
		addr = ":8081"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid BEACONCAL_ADDR:", err)
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/api/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "unhealthy:", resp.Status)
		return 1
	}
	return 0
}
