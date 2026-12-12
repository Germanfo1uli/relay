package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"relay.local/relay/services/agent"
	"relay.local/relay/services/providers"
	"relay.local/relay/services/statichost"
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
	Folder          string `json:"folder"`
	Label           string `json:"label"`
	Address         string `json:"address"`
	Kind            string `json:"kind"`
	Email           string `json:"email"`
	Code            string `json:"code"`
	ChallengeToken  string `json:"challengeToken"`
	StaticVersion   string `json:"staticVersion"`
	PlanDigest      string `json:"planDigest"`
	ReportProgress  bool   `json:"reportProgress"`
	SPA             bool   `json:"spa"`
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
	case "hosting-inspect":
		plan, err := inspectProject(ctx, request.Folder)
		var issue *statichost.AssetError
		switch {
		case errors.As(err, &issue):
			return out.Encode(map[string]any{"status": "error", "code": "invalidBuild", "detail": issue})
		case err != nil:
			send(desktopEvent{Status: "error", Code: "previewFailed"})
		default:
			return out.Encode(map[string]any{"result": plan})
		}
	case "preview-plan", "preview-run":
		plan, err := planPreview(ctx, request.Folder)
		if err != nil {
			send(desktopEvent{Status: "error", Code: "previewProject"})
			return nil
		}
		if request.Action == "preview-plan" {
			return out.Encode(map[string]any{"result": plan})
		}
		if plan.Digest != request.PlanDigest {
			send(desktopEvent{Status: "error", Code: "previewChanged"})
			return nil
		}
		session, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() { _, _ = reader.ReadByte(); cancel() }()
		var lock sync.Mutex
		progress := func(status string, port int) {
			lock.Lock()
			defer lock.Unlock()
			existingExport := status == "ready-export"
			if existingExport {
				status = "ready"
			}
			_ = out.Encode(map[string]any{"status": status, "port": port, "existingExport": existingExport})
		}
		if err := runPreview(session, plan, 0, os.Stderr, progress); err != nil && session.Err() == nil {
			lock.Lock()
			code := "previewFailed"
			if errors.Is(err, errBuildTool) || errors.Is(err, errBuildInstall) || errors.Is(err, errNextSecurity) {
				code = err.Error()
			}
			send(desktopEvent{Status: "error", Code: code})
			lock.Unlock()
		}
		return nil
	case "static-list", "static-create", "static-update", "static-activate", "static-delete", "address-check", "address-change":
		var progress func(agent.StaticProgress)
		var frames sync.Mutex
		done := false
		if request.ReportProgress {
			progress = func(event agent.StaticProgress) {
				frames.Lock()
				defer frames.Unlock()
				if !done {
					_ = out.Encode(map[string]any{"progress": event})
				}
			}
		}
		folder := request.Folder
		var value json.RawMessage
		var err error
		if request.PlanDigest != "" && (request.Action == "static-create" || request.Action == "static-update") {
			if progress != nil {
				progress(agent.StaticProgress{Stage: "build"})
			}
			var cleanup func()
			folder, cleanup, err = buildStatic(ctx, folder, request.PlanDigest)
			defer cleanup()
		}
		if err == nil {
			value, err = agent.Static(ctx, request.Server, request.CAFile, request.ResolveLoopback, request.Token, agent.StaticRequest{
				Action: request.Action, Name: request.Name, Label: request.Label, Version: request.StaticVersion, Folder: folder, SPA: request.SPA, Address: request.Address, Kind: request.Kind, Progress: progress,
			})
		}
		if err == nil && request.PlanDigest != "" && filepath.Clean(folder) == filepath.Join(filepath.Clean(request.Folder), "out") {
			var site map[string]any
			if json.Unmarshal(value, &site) == nil && site != nil {
				site["existingExport"] = true
				value, _ = json.Marshal(site)
			}
		}

		frames.Lock()
		done = true
		frames.Unlock()
		var issue *statichost.AssetError
		switch {
		case errors.As(err, &issue):
			return out.Encode(map[string]any{"status": "error", "code": "invalidBuild", "detail": issue})
		case err != nil:
			send(desktopEvent{Status: "error", Code: err.Error()})
		default:
			_ = out.Encode(struct {
				Result json.RawMessage `json:"result"`
			}{Result: value})
		}
	case "cloud-register", "cloud-register-verify", "cloud-register-resend",
		"cloud-login", "cloud-login-verify",
		"cloud-password-reset-request", "cloud-password-reset-confirm":
		reply, err := agent.ManagedAuth(ctx, request.Server, request.CAFile, request.ResolveLoopback, agent.ManagedAuthRequest{
			Action:         request.Action,
			Email:          request.Email,
			Username:       request.Label,
			Password:       request.Token,
			Code:           request.Code,
			ChallengeToken: request.ChallengeToken,
		})
		request.Token = ""
		request.Code = ""
		request.ChallengeToken = ""
		if err != nil {
			send(desktopEvent{Status: "error", Code: err.Error()})
		} else {
			send(desktopEvent{Status: "managed", Managed: &reply})
		}
	case "cloud-enroll", "cloud-allocate", "cloud-revoke", "cloud-signout", "cloud-profile", "cloud-tunnels",
		"cloud-admin-list", "cloud-admin-disable", "cloud-admin-enable", "cloud-admin-delete":
		reply, err := agent.Managed(ctx, request.Server, request.CAFile, request.ResolveLoopback,
			request.Action, request.Token, request.Name, request.Address)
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
	case strings.Contains(detail, "HTTP 403"):
		return "hostLimit"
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
