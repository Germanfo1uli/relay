package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"relay.local/relay/internal/relayhttp"
	"relay.local/relay/packages/protocol"
	"relay.local/relay/services/controlplane"
	"relay.local/relay/services/gateway"
)

type device struct {
	Tunnel string `json:"tunnel"`
	SHA256 string `json:"sha256"`
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	cancel()
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		slog.Error("gateway stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 2 && args[0] == "probe" {
		return probe(ctx, args[1])
	}
	if len(args) > 0 && args[0] == "admin" {
		return admin(ctx, args[1:])
	}
	flags := flag.NewFlagSet("relay-gateway", flag.ContinueOnError)
	address := flags.String("listen", "127.0.0.1:8443", "TCP listener")
	readyAddress := flags.String("health-listen", "", "optional loopback HTTP readiness address")
	controlHost := flags.String("control-host", "", "DNS name used by agents")
	publicDomain := flags.String("public-domain", "", "base DNS name used by public tunnel URLs")
	publicPort := flags.Int("public-port", 443, "public HTTPS port")
	devices := flags.String("devices", "", "JSON file with tunnel credential digests")
	database := flags.String("database-dsn-file", os.Getenv("RELAY_DATABASE_DSN_FILE"), "private PostgreSQL DSN file")
	staticRoot := flags.String("static-root", "", "private static hosting volume for the closed pilot")
	staticBudget := flags.Int64("static-budget-mib", 2048, "total static hosting disk budget in MiB")
	shared := flags.Bool("shared-tenants", false, "permit multiple accounts when the tunnel domain is in the Public Suffix List")
	localAccounts := flags.Bool("local-accounts", false, "test multiple accounts over loopback TLS with .test control and relay.localhost publications")
	localPublicPort := flags.Int("local-public-port", 0, "optional HTTP preview port for .localhost publications, bound to 127.0.0.1")
	certFile := flags.String("tls-cert", "", "TLS certificate chain PEM")
	keyFile := flags.String("tls-key", "", "TLS private key PEM")
	trustedProxy := flags.String("trusted-proxy", "", "exact IP of reverse proxy terminating TLS on a private network")
	if err := flags.Parse(args); err != nil {
		return err
	}
	directTLS := *certFile != "" && *keyFile != ""
	partialTLS := (*certFile != "") != (*keyFile != "")
	if flags.NArg() != 0 || partialTLS || directTLS == (*trustedProxy != "") {
		return errors.New("configure either --tls-cert and --tls-key or --trusted-proxy")
	}
	if *localAccounts {
		listener, err := netip.ParseAddrPort(*address)
		if err != nil || !listener.Addr().IsLoopback() || !directTLS || !*shared || *publicDomain != "relay.localhost" || !strings.HasSuffix(*controlHost, ".test") {
			return errors.New("local accounts require shared tenants, loopback TLS, a .test control host and relay.localhost")
		}
	}
	var proxy netip.Addr
	if *trustedProxy != "" {
		var err error
		proxy, err = netip.ParseAddr(*trustedProxy)
		if err != nil || (!proxy.IsPrivate() && !proxy.IsLoopback()) {
			return errors.New("trusted proxy must be a private or loopback IP")
		}
	}

	if (*devices != "") == (*database != "") {
		return errors.New("configure exactly one device registry or database")
	}
	var credentials map[string][sha256.Size]byte
	var store *controlplane.Store
	var mailer controlplane.EmailSender
	var err error
	if *database != "" {
		mailer, err = controlplane.NewEmailSenderFromEnv(slog.Default())
		if err != nil {
			return err
		}
		startup, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := controlplane.CheckDomains(*controlHost, *publicDomain, !*shared || *localAccounts); err != nil {
			return err
		}
		store, err = openRegistry(startup, *database)
		if err != nil {
			return err
		}
		defer store.Close()
		if !*shared {
			if err := store.CheckSingleTenant(startup); err != nil {
				return err
			}
		}
	} else {
		credentials, err = loadDevices(*devices)
		if err != nil {
			return err
		}
	}
	var hosting *controlplane.Hosting
	if *staticRoot != "" {
		if store == nil || *staticBudget < 256 || *staticBudget > 10240 {
			return errors.New("static hosting requires PostgreSQL and a 256–10240 MiB budget")
		}
		startup, cancel := context.WithTimeout(ctx, 30*time.Second)
		hosting, err = controlplane.NewHosting(startup, store, *staticRoot, *staticBudget<<20)
		cancel()
		if err != nil {
			return err
		}
	}
	handler, err := gateway.New(gateway.Config{
		ControlHost: *controlHost, PublicDomain: *publicDomain, PublicPort: *publicPort,
		TrustedProxy: proxy, Devices: credentials, Cloud: store, Hosting: hosting, Mailer: mailer, SingleTenant: !*shared, LocalAccounts: *localAccounts, LocalPublicPort: *localPublicPort,
	})
	if err != nil {
		return err
	}
	defer handler.Close()
	if *readyAddress != "" {
		addr, err := netip.ParseAddrPort(*readyAddress)
		if err != nil || !addr.Addr().IsLoopback() {
			return errors.New("health listener must be on loopback")
		}
		ready, err := net.Listen("tcp", addr.String())
		if err != nil {
			return err
		}
		defer ready.Close()
		server := &http.Server{ReadHeaderTimeout: 2 * time.Second, WriteTimeout: 3 * time.Second,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/ready" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Cache-Control", "no-store")
				check, cancel := context.WithTimeout(r.Context(), time.Second)
				defer cancel()
				if ctx.Err() != nil || (store != nil && store.Ping(check) != nil) {
					http.Error(w, "gateway is not ready", http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			})}
		defer server.Close()
		go func() { _ = server.Serve(ready) }()
	}
	watch, cancelWatch := context.WithCancel(ctx)
	defer cancelWatch()
	go handler.WatchCredentials(watch)

	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS13}
	if directTLS {
		cert, err := tls.LoadX509KeyPair(*certFile, *keyFile)
		if err != nil {
			return fmt.Errorf("load gateway TLS certificate: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}
	listener, err := net.Listen("tcp", *address)
	if err != nil {
		return err
	}
	limited := relayhttp.LimitListener(listener, 512)
	defer limited.Close()

	server := &http.Server{
		Handler:                      handler,
		ReadHeaderTimeout:            5 * time.Second,
		ReadTimeout:                  24 * time.Second,
		WriteTimeout:                 40 * time.Second,
		IdleTimeout:                  30 * time.Second,
		MaxHeaderBytes:               protocol.MaxHeaderBytes,
		DisableGeneralOptionsHandler: true,
		TLSConfig:                    tlsConfig,
	}
	if *localPublicPort != 0 {
		previewListener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *localPublicPort))
		if err != nil {
			return err
		}
		defer previewListener.Close()
		preview := &http.Server{
			Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 24 * time.Second,
			WriteTimeout: 40 * time.Second, IdleTimeout: 30 * time.Second,
			MaxHeaderBytes: protocol.MaxHeaderBytes, DisableGeneralOptionsHandler: true,
		}
		defer preview.Close()
		go func() {
			if err := preview.Serve(relayhttp.LimitListener(previewListener, 128)); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("local publication listener stopped", "error", err)
			}
		}()
	}

	done := make(chan error, 1)
	go func() {
		slog.Info("gateway listening", "address", listener.Addr(), "tls", directTLS)
		if directTLS {
			done <- server.ServeTLS(limited, "", "")
		} else {
			done <- server.Serve(limited)
		}
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		handler.BeginDrain()
		deadline, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(deadline); err != nil {
			slog.Warn("gateway drain deadline exceeded", "error", err)
			_ = server.Close()
		}
		<-done
		return nil
	}
}

func openRegistry(ctx context.Context, path string) (*controlplane.Store, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 || info.Mode().Perm()&0007 != 0 {
		return nil, errors.New("database DSN must be a private regular file, up to 4 KiB")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("database DSN file could not be read")
	}
	defer clear(data)
	store, err := controlplane.Open(ctx, strings.TrimSpace(string(data)))
	if err != nil {
		return nil, err
	}
	if err := store.Migrate(ctx); err != nil {
		store.Close()
		return nil, errors.New("database migration failed")
	}
	return store, nil
}

func admin(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("relay-gateway admin", flag.ContinueOnError)
	database := flags.String("database-dsn-file", os.Getenv("RELAY_DATABASE_DSN_FILE"), "private PostgreSQL DSN file")
	shared := flags.Bool("shared-tenants", false, "permit more than one account")
	localAccounts := flags.Bool("local-accounts", false, "provision accounts for a local loopback test Gateway")
	controlHost := flags.String("control-host", os.Getenv("RELAY_CONTROL_HOST"), "control DNS name")
	publicDomain := flags.String("public-domain", os.Getenv("RELAY_PUBLIC_DOMAIN"), "publication base DNS name")
	if err := flags.Parse(args); err != nil {
		return err
	}
	const usage = "usage: relay-gateway admin [flags] issue-invite ACCOUNT | block TUNNEL | block-site SITE | revoke-sessions ACCOUNT | create-user EMAIL [USERNAME] | create-admin EMAIL [USERNAME]"
	if flags.NArg() < 2 || flags.NArg() > 3 {
		return errors.New(usage)
	}
	cmd := flags.Arg(0)
	switch cmd {
	case "create-user", "create-admin":
		if !controlplane.ValidEmail(flags.Arg(1)) {
			return errors.New(usage)
		}
	case "revoke-sessions":
		if flags.NArg() != 2 || (!controlplane.ValidEmail(flags.Arg(1)) && !protocol.IsLabel(flags.Arg(1))) {
			return errors.New(usage)
		}
	default:
		if flags.NArg() != 2 || !protocol.IsLabel(flags.Arg(1)) {
			return errors.New(usage)
		}
	}
	if *localAccounts && (!*shared || *publicDomain != "relay.localhost" || !strings.HasSuffix(*controlHost, ".test")) {
		return errors.New("invalid domains for local accounts")
	}
	if err := controlplane.CheckDomains(*controlHost, *publicDomain, !*shared || *localAccounts); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	store, err := openRegistry(ctx, *database)
	if err != nil {
		return err
	}
	defer store.Close()
	switch cmd {
	case "create-user", "create-admin":
		role := controlplane.RoleUser
		if cmd == "create-admin" {
			role = controlplane.RoleAdmin
		}
		username := ""
		if flags.NArg() == 3 {
			username = flags.Arg(2)
		}
		password, err := io.ReadAll(io.LimitReader(os.Stdin, 259))
		if err != nil {
			return err
		}
		defer clear(password)
		return store.CreateAccount(ctx, flags.Arg(1), username, strings.TrimRight(string(password), "\r\n"), role, !*shared)
	case "issue-invite":
		token, err := store.Invite(ctx, flags.Arg(1), !*shared)
		if err != nil {
			return err
		}
		fmt.Println(token)
		return nil
	case "block":
		return store.Revoke(ctx, 0, flags.Arg(1))
	case "block-site":
		return store.BlockHostedSite(ctx, flags.Arg(1))
	case "revoke-sessions":
		return store.EndAccountSessions(ctx, flags.Arg(1))
	default:
		return errors.New("unknown administration command")
	}
}

func loadDevices(path string) (map[string][sha256.Size]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read device registry: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	const limit = 256 << 10
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("device registry must be a regular JSON file up to 256 KiB")
	}

	var devices []device
	decoder := json.NewDecoder(io.LimitReader(file, limit+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&devices); err != nil {
		return nil, fmt.Errorf("decode device registry: %w", err)
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("device registry must contain exactly one JSON array")
	}
	result := make(map[string][sha256.Size]byte, len(devices))
	for _, device := range devices {
		digest, err := hex.DecodeString(device.SHA256)
		_, duplicate := result[device.Tunnel]
		if err != nil || len(digest) != sha256.Size || duplicate {
			return nil, fmt.Errorf("invalid digest or duplicate entry for %q", device.Tunnel)
		}
		result[device.Tunnel] = [sha256.Size]byte(digest)
	}
	return result, nil
}

// probe is a local listener health check for the gateway container.
func probe(ctx context.Context, address string) error {
	if target, ok := strings.CutPrefix(address, "http://"); ok {
		host, found := strings.CutSuffix(target, "/ready")
		parsed, err := netip.ParseAddrPort(host)
		if !found || err != nil || !parsed.Addr().IsLoopback() {
			return errors.New("invalid loopback readiness address")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return err
		}
		client := &http.Client{Timeout: 1500 * time.Millisecond, Transport: &http.Transport{DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			return errors.New("gateway is not ready")
		}
		return nil
	}
	target, err := netip.ParseAddrPort(address)
	if err != nil || !target.Addr().IsLoopback() || target.Port() == 0 {
		return errors.New("probe requires a literal loopback IP and port")
	}
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", target.String())
	if err != nil {
		return err
	}
	return conn.Close()
}
