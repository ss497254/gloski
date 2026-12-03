package master

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/routine"
)

// Run starts the control tower and blocks until it receives SIGINT/SIGTERM.
func Run(cfg *config.Config, version string) error {
	// Hold the data-dir lock for the whole run. Restore takes the same lock
	// non-blocking, so it cannot replace the database while we serve it.
	lock, err := acquireMasterLock(cfg.DataDir)
	if err != nil {
		return err
	}
	defer lock.release()

	// Make sure the HTTP port is free before we touch the agent socket or open
	// the database for real. A master that cannot bind its port must not remove
	// a live socket left by another (or a previous) instance: doing so leaves
	// agents dialing a dead path with "connection refused".
	probe, err := net.Listen("tcp", cfg.Addr())
	if err != nil {
		return fmt.Errorf("cannot bind %s: %w", cfg.Addr(), err)
	}
	_ = probe.Close()

	srv, err := New(cfg, version)
	if err != nil {
		return err
	}
	defer srv.Close()

	// The database opened and migrations ran, so this is a successful boot:
	// remove stale restore staging and previous files.
	cleanupRestoreArtifacts(cfg.DataDir)

	httpServer := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           srv.Router(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go routine.SafeWrap(func() {
		logger.Info("Control tower listening on http://%s", httpServer.Addr)
		logger.Info("Join token file: %s", cfg.DataDir+"/master-join-token")
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Fatal("Control tower failed to start: %v", err)
		}
	})

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	sig := <-quit
	logger.Info("Received signal %v, shutting down control tower...", sig)

	timeout := cfg.ShutdownTimeout
	if timeout <= 0 {
		timeout = 5
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		logger.Error("Control tower forced to shut down: %v", err)
	}
	logger.Info("Control tower stopped")
	return nil
}
