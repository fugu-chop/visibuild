// Command flashcards serves the flashcard app. main only builds dependencies and
// injects them; all behaviour lives in internal/.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"visibuild/internal/game"
	"visibuild/internal/store"
	"visibuild/internal/upload"
	"visibuild/internal/web"
)

func main() {
	addr := flag.String("addr", "localhost:8080", "listen address")
	dbPath := flag.String("db", "flashcards.db", "SQLite database file")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil)) // includes time= on every line
	if err := run(*addr, *dbPath, log); err != nil {
		log.Error("flashcards exited", "err", err)
		os.Exit(1)
	}
}

func run(addr, dbPath string, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, dbPath)
	if err != nil {
		return err
	}
	defer func() {
		if err := st.Close(); err != nil {
			log.Error("close database", "db", dbPath, "err", err)
		}
	}()

	// Production randomness is seeded from the OS; tests pass a fixed seed instead.
	rnd := rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
	games := game.NewService(st, rnd)
	uploads := upload.NewService(st, games)
	srv := &http.Server{
		Addr:              addr,
		Handler:           web.NewServer(games, uploads, st, log).Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "url", "http://"+addr, "db", dbPath)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
