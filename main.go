// Skillvault: magazzino versionato per le skill degli agenti.
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/tombino104/skillvault/internal/store"
	"github.com/tombino104/skillvault/internal/web"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	addr := env("SKILLVAULT_ADDR", ":8080")

	// Usato dal controllo di salute del container, che non ha una shell.
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			os.Exit(1)
		}
		c := http.Client{Timeout: 3 * time.Second}
		res, err := c.Get("http://127.0.0.1:" + port + "/healthz")
		if err != nil || res.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}

	dir := env("SKILLVAULT_DATA", "/data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "skillvault.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	// L'account vive nel database. Le variabili servono solo al primo avvio
	// (o con SKILLVAULT_RESET_ACCOUNT=1, se hai dimenticato la password).
	handler, err := web.New(st, web.Options{
		User:         env("SKILLVAULT_USER", "admin"),
		Password:     os.Getenv("SKILLVAULT_PASSWORD"),
		SecureCookie: os.Getenv("SKILLVAULT_SECURE_COOKIE") == "1",
		ResetAccount: os.Getenv("SKILLVAULT_RESET_ACCOUNT") == "1",
		BackupDir:    filepath.Join(dir, "backups"),
		HermesDir:    env("SKILLVAULT_HERMES_DIR", "/hermes"),
		HermesPath:   env("SKILLVAULT_HERMES_PATH", "/opt/skillvault"),
	})
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	log.Printf("Skillvault in ascolto su %s", addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
