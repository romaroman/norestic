package main

import (
	"cmp"
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/romaroman/norestic/internal/server"
	"github.com/romaroman/norestic/internal/store"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	importFile := flag.String("import", "", "Import an exported PostgreSQL database into an empty monitor and exit")
	flag.Parse()
	syscall.Umask(0077)
	db, err := store.Open(cmp.Or(os.Getenv("NORESTIC_DATA"), "data"), os.Getenv("RESTIC_ENCRYPTION_KEY"))
	if err != nil {
		return err
	}
	defer db.Close()
	if *importFile != "" {
		if err := db.ImportLegacy(*importFile); err != nil {
			return err
		}
		log.Print("Import successful")
		return nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return server.Serve(ctx, db, cmp.Or(os.Getenv("NORESTIC_ADDR"), "127.0.0.1:8080"))
}
