// Package protocol defines the Relay v1 transport shared by the agent and gateway.
package protocol

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
)

const (
	AgentPath            = "/_relay/v1/connect"
	HealthPath           = "/_relay/v1/healthz"
	Subprotocol          = "relay.yamux.v1"
	TunnelHeader         = "Relay-Tunnel"
	PublicURLHeader      = "Relay-Public-URL"
	PublicAliasHeader    = "Relay-Public-Alias"
	LocalPublicURLHeader = "Relay-Local-Public-URL"
	ReadyFrame           = "relay/1 ready\n"

	MaxHeaderBytes   = 32 << 10
	MaxRequestBytes  = 8 << 20
	MaxResponseBytes = 32 << 20
	StreamsPerTunnel = 16
	RequestTimeout   = 35 * time.Second
	StreamTimeout    = 30 * time.Minute
	MaxStreamBytes   = 64 << 20
)

var labelPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func IsLabel(name string) bool { return labelPattern.MatchString(name) }

func IsDomain(domain string) bool {
	labels := strings.Split(domain, ".")
	if len(domain) > 253 || len(labels) < 2 || net.ParseIP(domain) != nil {
		return false
	}
	for _, label := range labels {
		if !IsLabel(label) {
			return false
		}
	}
	return true
}

func IsToken(token string) bool {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(raw) == 32 && len(token) == 43
}

func TokenDigest(token string) [sha256.Size]byte { return sha256.Sum256([]byte(token)) }

func NewToken() (string, string, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	digest := TokenDigest(token)
	return token, hex.EncodeToString(digest[:]), nil
}

// StartSession treats WebSocket binary message boundaries as transparent to yamux.
func StartSession(ctx context.Context, ws *websocket.Conn, opener bool) (*yamux.Session, error) {
	conn := socketStream{
		Conn: websocket.NetConn(ctx, ws, websocket.MessageBinary),
		ws:   ws,
	}
	config := yamux.DefaultConfig()
	config.AcceptBacklog = StreamsPerTunnel
	config.KeepAliveInterval = 10 * time.Second
	config.ConnectionWriteTimeout = 5 * time.Second
	config.StreamOpenTimeout = 5 * time.Second
	config.StreamCloseTimeout = 5 * time.Second
	config.LogOutput = io.Discard

	if opener {
		return yamux.Client(conn, config)
	}
	return yamux.Server(conn, config)
}

type socketStream struct {
	net.Conn
	ws *websocket.Conn
}

func (stream socketStream) Close() error { return stream.ws.CloseNow() }
