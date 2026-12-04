package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestDesktopProtocolRejectsMalformedInputs(t *testing.T) {
	for _, frame := range []string{
		`{"version":2,"action":"doctor"}` + "\n",
		`{"version":1,"action":"doctor","unexpected":true}` + "\n",
		`{"version":1,"action":"doctor"}{}` + "\n",
		strings.Repeat("x", 8192) + "\n",
	} {
		var output bytes.Buffer
		if err := runDesktop(context.Background(), strings.NewReader(frame), &output); err == nil || output.Len() != 0 {
			t.Fatalf("malformed frame accepted, %v", err)
		}
	}
}

func TestDesktopProtocolDoesNotEchoInvalidToken(t *testing.T) {
	frame := `{"version":1,"action":"share","server":"https://control.relay.test","name":"site","port":3000,"token":"very-private-value"}` + "\n"
	var output bytes.Buffer
	if err := runDesktop(context.Background(), strings.NewReader(frame), &output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "very-private-value") || !strings.Contains(output.String(), "invalidConfiguration") {
		t.Fatal(errors.New("invalid result was not sanitized"))
	}
}
