// Package sse implements a minimal Server-Sent Events parser and a
// small HTTP client that knows how to connect to an MCP SSE transport
// and discover the paired POST message endpoint.
package sse

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Event is a single parsed Server-Sent Event. Only the fields the MCP
// transport relies on are modeled; id/retry are ignored.
type Event struct {
	Type string
	Data string
}

// ErrEndOfStream is returned when the stream is closed cleanly.
var ErrEndOfStream = io.EOF

// Hard caps on how much memory a single untrusted SSE stream can force
// the bridge to allocate. A malicious or buggy remote that emits an
// unbounded line or an unbounded run of data: fields without a
// separator would otherwise OOM the process.
const (
	// MaxLineSize bounds the length of a single SSE line (field). 256 KiB
	// is well above what any legitimate MCP message needs but low enough
	// to cap a hostile stream.
	MaxLineSize = 256 << 10
	// MaxEventSize bounds the total bytes accumulated across all lines
	// of a single event (including separators).
	MaxEventSize = 1 << 20
)

// ErrEventTooLarge is returned when a single SSE event exceeds the
// configured cap on total bytes.
var ErrEventTooLarge = errors.New("sse: event exceeds size cap")

// Parser reads events from an SSE stream.
//
// Internally it uses a bufio.Scanner with a hard-capped buffer so that
// neither a single oversize line nor an unbounded accumulation of
// data: lines can force the process to allocate unbounded memory.
type Parser struct {
	sc *bufio.Scanner
}

// NewParser wraps r with a size-capped scanner.
func NewParser(r io.Reader) *Parser {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), MaxLineSize)
	return &Parser{sc: sc}
}

// Next returns the next dispatched event. It blocks until an event is
// ready or the underlying stream returns an error.
//
// Per the SSE spec an event is dispatched on a blank line. Multiple
// `data:` lines are joined with `\n`. Lines starting with `:` are
// comments and ignored. If a line exceeds MaxLineSize or the
// accumulated event exceeds MaxEventSize, Next returns an error
// rather than growing the buffer.
func (p *Parser) Next() (Event, error) {
	var (
		ev        Event
		dataLines []string
		haveData  bool
		eventSize int
	)
	for p.sc.Scan() {
		line := strings.TrimRight(p.sc.Text(), "\r")
		eventSize += len(line) + 1
		if eventSize > MaxEventSize {
			return Event{}, ErrEventTooLarge
		}

		if line == "" {
			ev.Data = strings.Join(dataLines, "\n")
			return ev, nil
		}
		if strings.HasPrefix(line, ":") {
			continue
		}

		field, value, ok := strings.Cut(line, ":")
		if !ok {
			// "field" with no colon is equivalent to field: "".
			field = line
			value = ""
		}
		// Per spec, a single leading space after the colon is stripped.
		value = strings.TrimPrefix(value, " ")

		switch field {
		case "event":
			ev.Type = value
		case "data":
			dataLines = append(dataLines, value)
			haveData = true
		}
	}
	if err := p.sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return Event{}, ErrEventTooLarge
		}
		return Event{}, err
	}
	// Scanner returned false with no error → clean EOF. Dispatch any
	// in-flight event (truncated final frame without a trailing blank
	// line) before reporting EOF to the caller.
	if haveData || ev.Type != "" {
		ev.Data = strings.Join(dataLines, "\n")
		return ev, nil
	}
	return Event{}, io.EOF
}

// Connection is an active SSE connection plus the POST endpoint the
// peer advertised via the `endpoint` event.
type Connection struct {
	MessageEndpoint string
	Body            io.ReadCloser
	Parser          *Parser
}

// Close closes the underlying response body.
func (c *Connection) Close() error {
	if c == nil || c.Body == nil {
		return nil
	}
	return c.Body.Close()
}

// Connect performs the SSE handshake: it issues the GET, verifies the
// response, and reads events until the peer sends the `endpoint` event
// announcing its POST URL. The returned Connection is ready to be
// streamed from.
//
// The caller retains ownership of client; its Timeout must be zero so
// long-lived streams are not killed.
func Connect(ctx context.Context, client *http.Client, sseURL string, headers http.Header) (*Connection, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sseURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header = headers.Clone()
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "text/event-stream")
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		return nil, fmt.Errorf("SSE GET %s failed: %s: %s", sseURL, resp.Status, string(b))
	}

	parser := NewParser(resp.Body)
	for {
		ev, err := parser.Next()
		if err != nil {
			resp.Body.Close()
			return nil, fmt.Errorf("SSE handshake: %w", err)
		}
		if strings.EqualFold(ev.Type, "endpoint") {
			endpoint, err := ResolveEndpoint(sseURL, strings.TrimSpace(ev.Data))
			if err != nil {
				resp.Body.Close()
				return nil, fmt.Errorf("SSE handshake: resolve endpoint: %w", err)
			}
			return &Connection{
				MessageEndpoint: endpoint,
				Body:            resp.Body,
				Parser:          parser,
			}, nil
		}
		// Ignore any other events (comments, keep-alives) until the peer
		// sends its endpoint announcement.
	}
}

// ResolveEndpoint resolves the advertised endpoint against the SSE URL.
// Absolute URLs are returned unchanged; relative paths are resolved
// against the SSE URL's host and scheme.
func ResolveEndpoint(sseURL, endpoint string) (string, error) {
	base, err := url.Parse(sseURL)
	if err != nil {
		return "", err
	}
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return "", errors.New("empty endpoint")
	}
	if strings.HasPrefix(endpoint, "http://") || strings.HasPrefix(endpoint, "https://") {
		return endpoint, nil
	}
	u, err := base.Parse(endpoint)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}
