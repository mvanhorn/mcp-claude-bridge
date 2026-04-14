package sse

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParserBasic(t *testing.T) {
	input := "event: message\ndata: {\"a\":1}\n\n"
	p := NewParser(strings.NewReader(input))
	ev, err := p.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if ev.Type != "message" || ev.Data != `{"a":1}` {
		t.Errorf("got %+v", ev)
	}
}

func TestParserMultilineData(t *testing.T) {
	input := "data: line1\ndata: line2\n\n"
	p := NewParser(strings.NewReader(input))
	ev, err := p.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if ev.Data != "line1\nline2" {
		t.Errorf("got %q", ev.Data)
	}
}

func TestParserIgnoresComments(t *testing.T) {
	input := ":keep-alive\nevent: ping\ndata: hi\n\n"
	p := NewParser(strings.NewReader(input))
	ev, err := p.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if ev.Type != "ping" || ev.Data != "hi" {
		t.Errorf("got %+v", ev)
	}
}

func TestParserStripsSingleLeadingSpace(t *testing.T) {
	// Spec: a single space after the colon is stripped, but subsequent
	// spaces are kept.
	input := "data:  two-spaces\n\n"
	p := NewParser(strings.NewReader(input))
	ev, err := p.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if ev.Data != " two-spaces" {
		t.Errorf("got %q", ev.Data)
	}
}

func TestParserEOFWithoutTrailingBlankLine(t *testing.T) {
	input := "event: endpoint\ndata: /messages?x=1\n"
	p := NewParser(strings.NewReader(input))
	ev, err := p.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if ev.Type != "endpoint" || ev.Data != "/messages?x=1" {
		t.Errorf("got %+v", ev)
	}
	if _, err := p.Next(); !errors.Is(err, io.EOF) {
		t.Errorf("expected EOF, got %v", err)
	}
}

func TestResolveEndpointRelative(t *testing.T) {
	got, err := ResolveEndpoint("https://host:5183/mcp", "/messages?sessionId=abc")
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://host:5183/messages?sessionId=abc" {
		t.Errorf("got %s", got)
	}
}

func TestResolveEndpointAbsolute(t *testing.T) {
	got, err := ResolveEndpoint("https://host/mcp", "https://other/messages?s=1")
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://other/messages?s=1" {
		t.Errorf("got %s", got)
	}
}

func TestParserRejectsOversizeLine(t *testing.T) {
	// A single data: line larger than MaxLineSize must error out
	// rather than allocate unbounded memory.
	huge := strings.Repeat("A", MaxLineSize+1)
	input := "data: " + huge + "\n\n"
	p := NewParser(strings.NewReader(input))
	_, err := p.Next()
	if err == nil {
		t.Fatal("expected error for oversize line, got nil")
	}
	if !errors.Is(err, ErrEventTooLarge) {
		t.Errorf("expected ErrEventTooLarge, got %v", err)
	}
}

func TestParserRejectsOversizeEvent(t *testing.T) {
	// Many small data: lines that individually fit but together exceed
	// MaxEventSize must also error out.
	const lineSize = 10 << 10 // 10 KiB
	line := "data: " + strings.Repeat("B", lineSize) + "\n"
	linesNeeded := (MaxEventSize / lineSize) + 2
	var b strings.Builder
	for i := 0; i < linesNeeded; i++ {
		b.WriteString(line)
	}
	b.WriteString("\n")
	p := NewParser(strings.NewReader(b.String()))
	_, err := p.Next()
	if !errors.Is(err, ErrEventTooLarge) {
		t.Errorf("expected ErrEventTooLarge, got %v", err)
	}
}

func TestParserAcceptsLargeButBoundedEvent(t *testing.T) {
	// An event that fits within the caps must still parse normally.
	payload := strings.Repeat("x", 1000)
	input := "event: message\ndata: " + payload + "\n\n"
	p := NewParser(strings.NewReader(input))
	ev, err := p.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if ev.Data != payload {
		t.Errorf("data length = %d, want %d", len(ev.Data), len(payload))
	}
}

func TestConnectHandshake(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, "event: endpoint\ndata: /messages?sessionId=abc\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		// Keep the connection open briefly so Connect doesn't see EOF.
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := Connect(ctx, srv.Client(), srv.URL+"/mcp", http.Header{})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer conn.Close()

	if !strings.HasSuffix(conn.MessageEndpoint, "/messages?sessionId=abc") {
		t.Errorf("endpoint = %q", conn.MessageEndpoint)
	}
}

func TestConnectErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := Connect(ctx, srv.Client(), srv.URL+"/mcp", http.Header{})
	if err == nil {
		t.Fatal("expected error for 401 response")
	}
}
