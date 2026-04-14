// Package stdio implements message framing for the MCP stdio transport.
//
// It supports both input formats used by real-world MCP clients:
//
//  1. LSP-style framed input: one or more `Header: Value` lines (at least
//     `Content-Length: N`), a blank line, then exactly N bytes of JSON.
//  2. Plain JSON lines: one JSON object/array per line, separated by `\n`.
//
// Output is always written as a single JSON document followed by a newline,
// which Claude Desktop's MCP stdio client parses correctly.
package stdio

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ErrInvalidFrame is returned when the input cannot be parsed as either
// plain JSON or LSP-framed JSON.
var ErrInvalidFrame = errors.New("stdio: invalid frame")

// Reader reads MCP messages from an underlying io.Reader.
type Reader struct {
	br *bufio.Reader
}

// NewReader wraps r. If r is already a *bufio.Reader it is used as-is.
func NewReader(r io.Reader) *Reader {
	if br, ok := r.(*bufio.Reader); ok {
		return &Reader{br: br}
	}
	return &Reader{br: bufio.NewReader(r)}
}

// ReadMessage returns the next MCP message payload, minus any framing.
// It returns io.EOF when the stream is cleanly exhausted.
func (r *Reader) ReadMessage() ([]byte, error) {
	// Skip leading whitespace between messages so plain-JSON clients that
	// emit trailing newlines don't confuse the framer.
	for {
		b, err := r.br.Peek(1)
		if err != nil {
			return nil, err
		}
		switch b[0] {
		case ' ', '\t', '\r', '\n':
			_, _ = r.br.ReadByte()
			continue
		case '{', '[':
			return r.readPlainJSONLine()
		default:
			return r.readFramed()
		}
	}
}

func (r *Reader) readPlainJSONLine() ([]byte, error) {
	line, err := r.br.ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	payload := bytes.TrimSpace(line)
	if len(payload) == 0 {
		if errors.Is(err, io.EOF) {
			return nil, io.EOF
		}
		return nil, fmt.Errorf("%w: empty line", ErrInvalidFrame)
	}
	return payload, nil
}

func (r *Reader) readFramed() ([]byte, error) {
	contentLength := -1
	for {
		line, err := r.br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("%w: malformed header %q", ErrInvalidFrame, line)
		}
		if strings.EqualFold(strings.TrimSpace(k), "Content-Length") {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 0 {
				return nil, fmt.Errorf("%w: invalid Content-Length %q", ErrInvalidFrame, v)
			}
			contentLength = n
		}
	}
	if contentLength < 0 {
		return nil, fmt.Errorf("%w: missing Content-Length", ErrInvalidFrame)
	}
	buf := make([]byte, contentLength)
	if _, err := io.ReadFull(r.br, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// WriteMessage writes a single JSON payload to w followed by a newline.
//
// If payload is a JSON-encoded string (e.g. `"{...}"`) the outer quoting
// is unwrapped so the caller on the other end sees raw JSON. Non-JSON
// payloads are rejected silently (with no error and no write) because
// the MCP stdio client on the other end cannot parse them.
func WriteMessage(w io.Writer, payload []byte) error {
	payload = bytes.TrimSpace(payload)
	if len(payload) == 0 {
		return nil
	}
	if payload[0] == '"' {
		var unquoted string
		if err := json.Unmarshal(payload, &unquoted); err == nil {
			payload = []byte(unquoted)
		}
	}
	if !json.Valid(payload) {
		return nil
	}
	if _, err := w.Write(payload); err != nil {
		return err
	}
	_, err := w.Write([]byte("\n"))
	return err
}

// LooksLikeJSON is a cheap syntactic check used by callers that want to
// skip obviously non-JSON payloads before calling WriteMessage.
func LooksLikeJSON(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	switch s[0] {
	case '{', '[', '"':
		return true
	}
	return false
}
