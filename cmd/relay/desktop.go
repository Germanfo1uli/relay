package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"relay.local/relay/services/agent"
	"relay.local/relay/services/providers"
)

// desktopRequest is written by the Tauri backend to an inherited anonymous pipe.
type desktopRequest struct {
	NoInspector     bool   `json:"noInspector"`
	Version         int    `json:"version"`
	Action          string `json:"action"`
	Server          string `json:"server"`
	Name            string `json:"name"`
	Token           string `json:"token"`
	Port            int    `json:"port"`
	CAFile          string `json:"caFile"`
	ResolveLoopback bool   `json:"resolveLoopback"`
	Cloudflared     string `json:"cloudflared"`
}

type desktopEvent struct {
	Status    string              `json:"status"`
	PublicURL string              `json:"publicUrl,omitempty"`
	Code      string              `json:"code,omitempty"`
	Managed   *agent.ManagedReply `json:"managed,omitempty"`
}

func runDesktop(ctx context.Context, input io.Reader, output io.Writer) error {
	reader := bufio.NewReaderSize(input, 8192)
	frame, err := reader.ReadSlice('\n')
	if err != nil {
		return errors.New("invalid desktop handshake")
	}
	var request desktopRequest
	decoder := json.NewDecoder(bytes.NewReader(frame))
	decoder.DisallowUnknownFields()
	err = decoder.Decode(&request)
	extra := decoder.Decode(new(any))
	clear(frame)
	if err != nil || extra != io.EOF || request.Version != 1 {
		return errors.New("invalid desktop protocol")
	}
	out := json.NewEncoder(output)
	send := func(event desktopEvent) { _ = out.Encode(event) }

	switch request.Action {
	case "cloud-enroll", "cloud-allocate", "cloud-revoke", "cloud-signout":
		reply, err := agent.Managed(ctx, request.Server, request.CAFile, request.ResolveLoopback,
			request.Action, request.Token, request.Name)
		if err != nil {
			send(desktopEvent{Status: "error", Code: err.Error()})
		} else {
			send(desktopEvent{Status: "managed", Managed: &reply})
		}
	case "preflight":
		return out.Encode(providers.Preflight(ctx))
	case "quick", "pinggy", "localhost-run":
		session, cancel := context.WithCancel(ctx)
		defer cancel()
		checks := make(chan struct{}, 1)
		go func() {
			defer cancel()
			for {
				command, err := reader.ReadSlice('\n')
				if err != nil {
					return
				}
				if string(command) == "check\n" {
					select {
					case checks <- struct{}{}:
					default:
					}
				}
			}
		}()
		var provider providers.TunnelProvider = providers.QuickProvider{Binary: request.Cloudflared, Port: request.Port, NoInspector: request.NoInspector}
		if request.Action != "quick" {
			provider = providers.SSHProvider{ID: request.Action, Port: request.Port, NoInspector: request.NoInspector}
		}
		if err := provider.Run(session, checks, func(event providers.Event) { _ = out.Encode(event) }); err != nil {
			send(desktopEvent{Status: "error", Code: err.Error()})
		}
	case "doctor":
		err := agent.Doctor(ctx, request.Server, request.CAFile, request.ResolveLoopback)
		if err != nil {
			send(desktopEvent{Status: "error", Code: desktopError(err.Error())})
		} else {
			send(desktopEvent{Status: "healthy"})
		}
	case "share":
		tunnel, err := agent.New(agent.Config{
			Server: request.Server, Token: request.Token, Name: request.Name, LocalPort: request.Port,
			CAFile: request.CAFile, ResolveLoopback: request.ResolveLoopback,
		})
		request.Token = ""
		if err != nil {
			send(desktopEvent{Status: "error", Code: desktopError(err.Error())})
			return nil
		}
		session, cancel := context.WithCancel(ctx)
		defer cancel()
		// EOF is both an explicit stop request and a parent-death mechanism.
		go func() {
			var signal [1]byte
			_, _ = reader.Read(signal[:])
			cancel()
		}()
		provider := providers.GatewayProvider{Agent: tunnel}
		err = provider.Run(session, nil, func(event providers.Event) {
			send(desktopEvent{Status: event.Status, PublicURL: event.PublicURL, Code: desktopError(event.Code)})
		})
		if err != nil {
			send(desktopEvent{Status: "error", Code: desktopError(err.Error())})
		}
	default:
		return errors.New("unsupported desktop action")
	}
	return nil
}

// The desktop protocol uses fixed codes and never forwards raw network errors.
func desktopError(detail string) string {
	switch {
	case detail == "":
		return ""
	case strings.Contains(detail, "401"):
		return "unauthorized"
	case strings.Contains(detail, "409"):
		return "nameInUse"
	case strings.Contains(detail, "429"):
		return "busy"
	case strings.Contains(detail, "certificate"), strings.Contains(detail, "CA file"), strings.Contains(detail, "trust roots"):
		return "certificate"
	case strings.Contains(detail, "HTTPS DNS origin"), strings.Contains(detail, "valid tunnel name"):
		return "invalidConfiguration"
	default:
		return "unreachable"
	}
}
