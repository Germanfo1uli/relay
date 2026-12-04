// Package providers defines the desktop tunnel contract independently of the transport.
package providers

import (
	"context"

	"relay.local/relay/services/agent"
)

type Event struct {
	Status     string        `json:"status"`
	PublicURL  string        `json:"publicUrl,omitempty"`
	Code       string        `json:"code,omitempty"`
	HTTPStatus int           `json:"httpStatus,omitempty"`
	Health     WebsiteHealth `json:"health"`
	Traffic    *Traffic      `json:"traffic,omitempty"`
}

type Traffic struct {
	Method          string            `json:"method"`
	Path            string            `json:"path"`
	Status          int               `json:"status"`
	ElapsedMS       int64             `json:"elapsedMs"`
	AtMS            int64             `json:"atMs"`
	Bytes           int64             `json:"bytes"`
	RequestHeaders  map[string]string `json:"requestHeaders,omitempty"`
	ResponseHeaders map[string]string `json:"responseHeaders,omitempty"`
	Diagnostic      bool              `json:"diagnostic"`
}

type TunnelProvider interface {
	Run(context.Context, <-chan struct{}, func(Event)) error
}

// GatewayProvider uses the same Agent for self-hosted and managed Relay gateways.
type GatewayProvider struct {
	Agent *agent.Agent
}

func (p GatewayProvider) Run(ctx context.Context, _ <-chan struct{}, emit func(Event)) error {
	return p.Agent.Run(ctx, func(event agent.Event) {
		emit(Event{Status: event.Status, PublicURL: event.PublicURL, Code: event.Detail})
	})
}
