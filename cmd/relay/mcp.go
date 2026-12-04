package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type toolPort struct {
	Port int `json:"port" jsonschema:"Local HTTP service port on the Mac running Relay"`
}

func runMCP(ctx context.Context) error {
	server := mcp.NewServer(&mcp.Implementation{Name: "relay-desktop", Version: "0.3.0"}, nil)
	addEmptyTool(server, "relay_discover", "Find local HTTP services recognized by Relay Desktop.", "discover")
	addEmptyTool(server, "relay_list", "List Relay publications and their previously verified public URLs.", "list")
	addPortTool(server, "relay_publish", "Request a temporary public Cloudflare link. Relay Desktop opens a native consent prompt on the user's Mac.", "publish")
	addPortTool(server, "relay_check", "Ask Desktop to recheck HTTPS through the current Quick Tunnel. Use relay_list after the check completes.", "check")
	addPortTool(server, "relay_inspect", "Read status and recent response metadata for a Quick Tunnel. Request paths and contents are omitted.", "inspect")
	addPortTool(server, "relay_stop", "Stop an existing Quick Tunnel in Relay Desktop.", "stop")
	return server.Run(ctx, &mcp.StdioTransport{})
}

func addEmptyTool(server *mcp.Server, name, description, action string) {
	mcp.AddTool(server, &mcp.Tool{Name: name, Description: description},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			return workspaceTool(ctx, action, 0)
		})
}

func addPortTool(server *mcp.Server, name, description, action string) {
	mcp.AddTool(server, &mcp.Tool{Name: name, Description: description},
		func(ctx context.Context, _ *mcp.CallToolRequest, input toolPort) (*mcp.CallToolResult, any, error) {
			if input.Port < 1 || input.Port > 65535 {
				return nil, nil, errors.New("port must be between 1 and 65535")
			}
			return workspaceTool(ctx, action, input.Port)
		})
}

func workspaceTool(ctx context.Context, action string, port int) (*mcp.CallToolResult, any, error) {
	reply, err := workspaceRequest(ctx, action, port)
	if err != nil {
		return nil, nil, err
	}
	if action == "inspect" {
		var report struct {
			Port       int    `json:"port"`
			Status     string `json:"status"`
			PublicURL  string `json:"publicUrl,omitempty"`
			Code       string `json:"code,omitempty"`
			HTTPStatus int    `json:"httpStatus,omitempty"`
			Traffic    []struct {
				Method     string `json:"method"`
				Status     int    `json:"status"`
				ElapsedMS  uint64 `json:"elapsedMs"`
				Diagnostic bool   `json:"diagnostic"`
			} `json:"traffic"`
		}
		if err := json.Unmarshal(reply, &report); err != nil {
			return nil, nil, err
		}
		reply, err = json.Marshal(report)
		if err != nil {
			return nil, nil, err
		}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(reply)}}}, nil, nil
}
