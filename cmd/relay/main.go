package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"relay.local/relay/packages/protocol"
	"relay.local/relay/services/agent"
)

const usage = `Relay 0.6.2

Usage:
  relay share PORT
  relay list [--json]
  relay stop PORT
  relay inspect PORT [--json]
  relay replay PORT /path
  relay doctor PORT [--json]
  relay mcp
  relay preview --dir PROJECT [--allow-scripts] [--port PORT]
  relay static upload|activate|remove|serve (see HOSTING.md)
  relay share PORT --server HTTPS_ORIGIN --name NAME [--ca-file PATH] [--json]
  relay doctor --server HTTPS_ORIGIN [--ca-file PATH] [--json]
  relay token [--json]

Quick Publish uses the running Relay Desktop app and asks for native confirmation.
For self-hosted share, set RELAY_TOKEN_FILE (preferred, mode 0600) or RELAY_TOKEN.
Press Ctrl+C or send SIGTERM to stop the foreground tunnel.
`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	cancel()
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Print(usage)
		return nil
	}
	if len(args) == 1 && args[0] == "__desktop" {
		return runDesktop(ctx, os.Stdin, os.Stdout)
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	machine := flags.Bool("json", false, "emit JSON (one object per event)")
	switch args[0] {
	case "token":
		if err := parseFlags(flags, args[1:]); err != nil {
			return err
		}
		token, digest, err := protocol.NewToken()
		if err != nil {
			return err
		}
		if *machine {
			return json.NewEncoder(os.Stdout).Encode(map[string]string{"token": token, "sha256": digest})
		}
		fmt.Printf("Device token (keep private): %s\nGateway SHA-256: %s\n", token, digest)
		return nil
	case "share", "doctor":
		return connect(ctx, args, flags, machine)
	case "preview":
		return previewCLI(ctx, args[1:])
	case "static":
		return staticCLI(ctx, args[1:])
	case "mcp":
		if len(args) != 1 {
			return errors.New("mcp takes no arguments")
		}
		return runMCP(ctx)
	case "list", "discover":
		if err := parseFlags(flags, args[1:]); err != nil {
			return err
		}
		return workspaceCLI(ctx, args[0], 0, *machine)
	case "inspect":
		return inspectCLI(ctx, flags, args[1:], machine)
	case "replay":
		return replay(ctx, flags, args[1:], machine)
	case "stop":
		if len(args) < 2 {
			return errors.New("provide a local port")
		}
		port, err := requiredPort(args[1])
		if err != nil {
			return err
		}
		if err := parseFlags(flags, args[2:]); err != nil {
			return err
		}
		return workspaceCLI(ctx, args[0], port, *machine)
	default:
		return fmt.Errorf("unknown command %q; run relay help", args[0])
	}
}

func connect(ctx context.Context, args []string, flags *flag.FlagSet, machine *bool) error {
	server := flags.String("server", os.Getenv("RELAY_SERVER"), "HTTPS origin for the gateway control host")
	ca := flags.String("ca-file", "", "PEM file containing a custom trusted CA")
	loopback := flags.Bool("resolve-loopback", false, "local testing: dial 127.0.0.1 while verifying the original TLS host")
	var port int
	flagArgs := args[1:]
	name := ""
	if args[0] == "share" {
		nameFlag := flags.String("name", os.Getenv("RELAY_NAME"), "preassigned tunnel name")
		if len(flagArgs) == 0 {
			return errors.New("share requires a port first; see relay help")
		}
		if flagArgs[0] == "--help" || flagArgs[0] == "-h" {
			flags.Usage()
			return flag.ErrHelp
		}
		var err error
		port, err = strconv.Atoi(flagArgs[0])
		if err != nil {
			return errors.New("share requires a numeric port as first argument")
		}
		flagArgs = flagArgs[1:]
		if err := parseFlags(flags, flagArgs); err != nil {
			return err
		}
		name = *nameFlag
	} else if len(flagArgs) > 0 && !strings.HasPrefix(flagArgs[0], "-") {
		var err error
		port, err = requiredPort(flagArgs[0])
		if err != nil {
			return err
		}
		if err := parseFlags(flags, flagArgs[1:]); err != nil {
			return err
		}
	} else if err := parseFlags(flags, flagArgs); err != nil {
		return err
	}

	if args[0] == "doctor" {
		if *server == "" {
			return quickDoctor(ctx, port, *machine)
		}
		if err := agent.Doctor(ctx, *server, *ca, *loopback); err != nil {
			if *machine {
				_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"status": "unreachable", "detail": err.Error()})
			}
			return err
		}
		if *machine {
			return json.NewEncoder(os.Stdout).Encode(map[string]string{"status": "healthy", "server": *server})
		}
		fmt.Printf("Gateway healthy: %s\n", *server)
		return nil
	}

	if *server == "" && name == "" && *ca == "" && !*loopback {
		return workspaceCLI(ctx, "publish", port, *machine)
	}
	token, err := deviceToken()
	if err != nil {
		return err
	}
	tunnel, err := agent.New(agent.Config{
		Server: *server, Name: name, Token: token, LocalPort: port, CAFile: *ca, ResolveLoopback: *loopback,
	})
	if err != nil {
		return err
	}
	output := json.NewEncoder(os.Stdout)
	return tunnel.Run(ctx, func(event agent.Event) {
		switch {
		case *machine:
			_ = output.Encode(event)
		case event.PublicURL != "":
			fmt.Fprintln(os.Stdout, event.PublicURL)
		case event.Detail != "":
			fmt.Fprintf(os.Stderr, "%s: %s\n", event.Status, event.Detail)
		default:
			fmt.Fprintln(os.Stderr, event.Status)
		}
	})
}

func parseFlags(flags *flag.FlagSet, args []string) error {
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional argument; see relay help")
	}
	return nil
}

func deviceToken() (string, error) {
	file := os.Getenv("RELAY_TOKEN_FILE")
	inline := os.Getenv("RELAY_TOKEN")
	if file == "" {
		if inline == "" {
			return "", errors.New("set RELAY_TOKEN_FILE or RELAY_TOKEN")
		}
		return inline, nil
	}
	if inline != "" {
		return "", errors.New("set only one of RELAY_TOKEN_FILE and RELAY_TOKEN")
	}
	tokenFile, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer tokenFile.Close()
	info, err := tokenFile.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 128 ||
		(runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return "", errors.New("use a regular token file with private permissions (0600) and one token")
	}
	encoded, err := io.ReadAll(io.LimitReader(tokenFile, 129))
	if err != nil {
		return "", err
	}
	if len(encoded) > 128 {
		return "", errors.New("token file is too large")
	}
	return strings.TrimSpace(string(encoded)), nil
}
