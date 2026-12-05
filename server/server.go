// Package server wires BeaconCal's HTTP routes, background syncer and
// startup bootstrapping together.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/novapixel1010/beaconcal/internal/profile"
	"github.com/novapixel1010/beaconcal/internal/secret"
	"github.com/novapixel1010/beaconcal/server/router/api"
	"github.com/novapixel1010/beaconcal/server/router/frontend"
	"github.com/novapixel1010/beaconcal/server/syncer"
	"github.com/novapixel1010/beaconcal/store"
)

// Server is a running BeaconCal instance.
type Server struct {
	Profile *profile.Profile
	Store   *store.Store
	Keyring *secret.Keyring
	Syncer  *syncer.Syncer
	Log     *slog.Logger
	Handler http.Handler
}

// New builds a server from a profile and an opened store.
func New(ctx context.Context, prof *profile.Profile, st *store.Store, log *slog.Logger) (*Server, error) {
	kr, err := secret.NewKeyring(prof.EncryptionKey)
	if err != nil {
		return nil, err
	}
	if err := BootstrapAdmin(ctx, st, prof, log); err != nil {
		return nil, err
	}
	sy := syncer.New(st, kr, prof, log)
	mux := http.NewServeMux()
	api.NewService(st, kr, prof, sy, log).Register(mux)
	mux.Handle("/", frontend.Handler())
	return &Server{Profile: prof, Store: st, Keyring: kr, Syncer: sy, Log: log, Handler: logRequests(log, mux)}, nil
}

// BootstrapAdmin creates the first admin from BEACONCAL_ADMIN_USERNAME /
// BEACONCAL_ADMIN_PASSWORD when no admin exists yet.
func BootstrapAdmin(ctx context.Context, st *store.Store, prof *profile.Profile, log *slog.Logger) error {
	n, err := st.CountAdminUsers(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		if prof.AdminPassword != "" {
			log.Info("admin account already exists; BEACONCAL_ADMIN_* bootstrap variables are ignored")
		}
		return nil
	}
	if prof.AdminUsername == "" {
		log.Warn("no admin account exists: set BEACONCAL_ADMIN_USERNAME and BEACONCAL_ADMIN_PASSWORD and restart to create one; the admin panel is unusable until then")
		return nil
	}
	if len(prof.AdminPassword) < 12 {
		return errors.New("BEACONCAL_ADMIN_PASSWORD must be at least 12 characters")
	}
	hash, err := secret.HashPassword(prof.AdminPassword)
	if err != nil {
		return fmt.Errorf("hash admin password: %w", err)
	}
	if _, err := st.CreateAdminUser(ctx, prof.AdminUsername, hash); err != nil {
		return fmt.Errorf("create admin user: %w", err)
	}
	log.Info("created initial admin account", "username", prof.AdminUsername)
	return nil
}

// ListenAndServe serves HTTP and runs the syncer until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.Profile.Addr,
		Handler:           s.Handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      6 * time.Minute, // test-sync can take a while
		IdleTimeout:       2 * time.Minute,
	}
	go s.Syncer.Run(ctx)
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	s.Log.Info("BeaconCal listening", "addr", s.Profile.Addr)
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func logRequests(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		// Never log query strings or headers: they may carry secrets.
		log.Debug("http request", "method", r.Method, "path", r.URL.Path, "status", sw.status, "duration", time.Since(start))
	})
}
