// Command cartograph-server is Cartograph's central platform: collectors
// send their runs here, and people read the history through the API and UI.
//
//	CARTOGRAPH_TOKENS="lab-collector=<long secret>" \
//	cartograph-server --db postgres://cartograph:pw@localhost/cartograph \
//	                  --listen :8443 --tls-cert server.crt --tls-key server.key
//
// It can be fully self-hosted: nothing here calls the internet.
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
	"syscall"
	"time"

	"github.com/infccna-hash/Cartograph/internal/server"
)

const version = "0.1.0"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cartograph-server:", err)
		os.Exit(1)
	}
}

func run() error {
	listen := flag.String("listen", "127.0.0.1:8080", "address to listen on")
	db := flag.String("db", "", "PostgreSQL URL (or CARTOGRAPH_DB); \"memory\" keeps data in RAM only, for demos")
	cert := flag.String("tls-cert", "", "TLS certificate (PEM); with --tls-key enables HTTPS")
	key := flag.String("tls-key", "", "TLS private key (PEM)")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *showVersion {
		fmt.Println("cartograph-server", version)
		return nil
	}

	dsn := *db
	if dsn == "" {
		dsn = os.Getenv("CARTOGRAPH_DB")
	}
	if dsn == "" {
		return errors.New("no database: use --db postgres://... (or --db memory for a demo)")
	}
	tokens, err := server.ParseTokens(os.Getenv("CARTOGRAPH_TOKENS"))
	if err != nil {
		return err
	}
	if len(tokens) == 0 {
		log.Print("warning: CARTOGRAPH_TOKENS is empty, so no collector can send data")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var st server.Store
	if dsn == "memory" {
		log.Print("warning: memory store, everything is lost when the server stops")
		st = server.NewMemory()
	} else {
		pg, err := server.OpenPostgres(ctx, dsn)
		if err != nil {
			return err
		}
		st = pg
	}
	defer st.Close()

	s := &server.Server{Store: st, Tokens: tokens, ViewToken: os.Getenv("CARTOGRAPH_VIEW_TOKEN")}
	setupExtras(s)
	if s.ViewToken == "" {
		if host, _, _ := net.SplitHostPort(*listen); host != "127.0.0.1" && host != "localhost" && host != "::1" {
			log.Print("warning: the read API and UI are open to anyone who can reach " + *listen + "; set CARTOGRAPH_VIEW_TOKEN")
		}
	}
	hs := &http.Server{Addr: *listen, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		hs.Shutdown(shutdown)
	}()

	if *cert != "" && *key != "" {
		log.Printf("cartograph-server %s listening on https://%s", version, *listen)
		err = hs.ListenAndServeTLS(*cert, *key)
	} else {
		log.Printf("cartograph-server %s listening on http://%s (no TLS: use --tls-cert/--tls-key outside a lab)", version, *listen)
		err = hs.ListenAndServe()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
