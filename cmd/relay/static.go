package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"relay.local/relay/packages/protocol"
	"relay.local/relay/services/controlplane"
	"relay.local/relay/services/statichost"
)

func staticCLI(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("use relay static upload|activate|remove|serve; see HOSTING.md")
	}
	action := args[0]
	flags := flag.NewFlagSet("static "+action, flag.ContinueOnError)
	root := flags.String("storage", "", "private static build storage")
	account := flags.String("account", "", "operator-assigned account (DNS label)")
	site := flags.String("site", "", "site name (DNS label)")
	build := flags.String("zip", "", "ZIP of an explicitly selected static build")
	version := flags.String("version", "", "recorded SHA-256 archive version")
	spa := flags.Bool("spa", false, "serve the SPA entry point for HTML navigation")
	port := flags.String("port", "0", "local content port")
	if err := parseFlags(flags, args[1:]); err != nil {
		return err
	}
	if *root == "" || !protocol.IsLabel(*account) || !protocol.IsLabel(*site) {
		return errors.New("provide --storage, --account and --site")
	}
	db, err := controlplane.Open(ctx, os.Getenv("RELAY_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		return err
	}
	switch action {
	case "upload":
		file, err := os.Open(*build)
		if err != nil {
			return err
		}
		defer file.Close()
		digest, err := statichost.Snapshot(ctx, *root, *account, *site, file)
		if err != nil {
			return err
		}
		if err := db.ActivateStatic(ctx, *account, *site, digest, true, *spa); err != nil {
			return err
		}
		fmt.Println(digest)
		return nil
	case "activate":
		return db.ActivateStatic(ctx, *account, *site, *version, false, *spa)
	case "remove":
		return db.RemoveStatic(ctx, *account, *site)
	case "serve":
		listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", *port))
		if err != nil {
			return err
		}
		server := &http.Server{Handler: statichost.Handler(*root, *account, *site, db.StaticRelease), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 30 * time.Second}
		defer server.Close()
		stop := context.AfterFunc(ctx, func() { _ = server.Close() })
		defer stop()
		fmt.Printf("http://%s\n", listener.Addr())
		err = server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	default:
		return errors.New("unknown static action")
	}
}
