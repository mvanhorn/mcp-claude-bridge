// Package bridge wires the stdio and SSE transports together.
//
// A single Bridge value runs three cooperating workers:
//
//  1. stdinPump  — reads framed MCP messages from stdin and enqueues
//     them onto the outgoing channel.
//  2. sender     — pops outgoing messages and POSTs them to the current
//     remote message endpoint; blocks while disconnected.
//  3. ssePump    — (re)connects to the remote SSE URL, publishes the
//     discovered message endpoint, and streams incoming events to
//     stdout. With --reconnect it retries on error with backoff.
//
// The stdin reader cannot be interrupted via context on real os.Stdin,
// so on shutdown it is intentionally left running; the caller is
// expected to exit the process shortly after Run returns.
package bridge

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"mcp-claude-bridge/internal/config"
	"mcp-claude-bridge/internal/sse"
	"mcp-claude-bridge/internal/stdio"
)

// Bridge ties the stdio and SSE transports together. Create one with
// New and drive it with Run. A Bridge value is single-use.
type Bridge struct {
	cfg *config.Config
	log *log.Logger

	sseClient  *http.Client
	postClient *http.Client

	ep *endpointState
}

// New constructs a Bridge from a parsed Config. A nil logger is
// replaced with a discard logger.
func New(cfg *config.Config, logger *log.Logger) *Bridge {
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}

	tlsCfg := &tls.Config{InsecureSkipVerify: cfg.InsecureSkipVerify}

	sseTransport := http.DefaultTransport.(*http.Transport).Clone()
	sseTransport.ResponseHeaderTimeout = cfg.SSEHeaderTimeout
	sseTransport.TLSClientConfig = tlsCfg

	postTransport := http.DefaultTransport.(*http.Transport).Clone()
	postTransport.TLSClientConfig = tlsCfg

	return &Bridge{
		cfg: cfg,
		log: logger,
		// NOTE: no Client.Timeout — SSE is long-lived. Per-POST
		// timeouts are enforced with context.WithTimeout.
		sseClient:  &http.Client{Transport: sseTransport},
		postClient: &http.Client{Transport: postTransport},
		ep:         newEndpointState(),
	}
}

// Run blocks until the bridge terminates. It returns nil on clean
// shutdown (stdin EOF, context canceled) and a non-nil error on
// transport failures that cannot be recovered.
func (b *Bridge) Run(ctx context.Context, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer b.ep.close()

	outgoing := make(chan []byte, 16)

	var wg sync.WaitGroup
	errCh := make(chan error, 3)
	report := func(err error) {
		select {
		case errCh <- err:
		default:
		}
	}

	// stdinPump is intentionally NOT added to wg: os.Stdin.Read can't
	// be interrupted on Windows/Unix via context. Leaking the goroutine
	// is acceptable because Run's caller exits the process shortly after.
	go func() {
		report(b.pumpStdin(ctx, in, outgoing))
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		report(b.pumpSender(ctx, outgoing))
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		report(b.pumpSSE(ctx, out))
	}()

	var runErr error
	select {
	case runErr = <-errCh:
	case <-ctx.Done():
		runErr = ctx.Err()
	}
	cancel()
	b.ep.close()
	wg.Wait()

	if runErr == nil || errors.Is(runErr, io.EOF) || errors.Is(runErr, context.Canceled) {
		return nil
	}
	return runErr
}

func (b *Bridge) pumpStdin(ctx context.Context, in io.Reader, outgoing chan<- []byte) error {
	reader := stdio.NewReader(in)
	for {
		msg, err := reader.ReadMessage()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				b.log.Printf("stdin read: %v", err)
			}
			return err
		}
		b.debugf("stdin -> remote: %s", msg)
		select {
		case outgoing <- msg:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (b *Bridge) pumpSender(ctx context.Context, outgoing <-chan []byte) error {
	for {
		var msg []byte
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg = <-outgoing:
		}

		endpoint, err := b.ep.get(ctx)
		if err != nil {
			return err
		}
		if err := b.postOnce(ctx, endpoint, msg); err != nil {
			if !b.cfg.Reconnect {
				return err
			}
			// Under --reconnect we log and drop: the remote will have
			// reset session state anyway, so retrying the old bytes
			// isn't meaningful.
			b.log.Printf("post failed (will drop and continue): %v", err)
		}
	}
}

func (b *Bridge) postOnce(ctx context.Context, endpoint string, body []byte) error {
	reqCtx := ctx
	var cancel context.CancelFunc
	if b.cfg.PostTimeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, b.cfg.PostTimeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header = b.cfg.Headers.Clone()
	req.Header.Set("Content-Type", "application/json")

	resp, err := b.postClient.Do(req)
	if err != nil {
		return fmt.Errorf("POST %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		return fmt.Errorf("POST %s: %s: %s", endpoint, resp.Status, strings.TrimSpace(string(errBody)))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return nil
}

func (b *Bridge) pumpSSE(ctx context.Context, out io.Writer) error {
	backoff := b.cfg.ReconnectBackoff
	const maxBackoff = 30 * time.Second

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		conn, err := sse.Connect(ctx, b.sseClient, b.cfg.URL, b.cfg.Headers)
		if err != nil {
			if !b.cfg.Reconnect || ctx.Err() != nil {
				return err
			}
			b.log.Printf("sse connect failed, retrying in %s: %v", backoff, err)
			if waitErr := sleep(ctx, backoff); waitErr != nil {
				return waitErr
			}
			backoff = nextBackoff(backoff, maxBackoff)
			continue
		}

		b.log.Printf("sse connected, message endpoint: %s", conn.MessageEndpoint)
		b.ep.set(conn.MessageEndpoint)
		backoff = b.cfg.ReconnectBackoff // reset after a successful connect

		err = b.streamEvents(ctx, conn, out)
		_ = conn.Close()
		b.ep.clear()

		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !b.cfg.Reconnect {
			return err
		}
		b.log.Printf("sse stream ended, reconnecting in %s: %v", backoff, err)
		if waitErr := sleep(ctx, backoff); waitErr != nil {
			return waitErr
		}
		backoff = nextBackoff(backoff, maxBackoff)
	}
}

func (b *Bridge) streamEvents(ctx context.Context, conn *sse.Connection, out io.Writer) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ev, err := conn.Parser.Next()
		if err != nil {
			return err
		}
		b.debugf("remote -> stdout: event=%q data=%q", ev.Type, ev.Data)

		if ev.Type != "" && !strings.EqualFold(ev.Type, "message") {
			continue
		}
		data := strings.TrimSpace(ev.Data)
		if data == "" || !stdio.LooksLikeJSON(data) {
			continue
		}
		if err := stdio.WriteMessage(out, []byte(data)); err != nil {
			return err
		}
	}
}

func (b *Bridge) debugf(format string, args ...any) {
	if b.cfg.Debug {
		b.log.Printf(format, args...)
	}
}

func nextBackoff(cur, max time.Duration) time.Duration {
	next := cur * 2
	if next > max {
		return max
	}
	if next <= 0 {
		return max
	}
	return next
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// endpointState holds the currently-active POST endpoint and blocks
// readers while no endpoint is published.
//
// Internals: `ready` is a chan that is closed when an endpoint is
// available. After clear() it is replaced with a fresh open channel so
// subsequent get() calls block again. All mutations happen under mu;
// readyClosed tracks the lifecycle of the current ready channel so we
// never close an already-closed channel.
type endpointState struct {
	mu          sync.Mutex
	endpoint    string
	ready       chan struct{}
	readyClosed bool
	closed      bool
}

func newEndpointState() *endpointState {
	return &endpointState{ready: make(chan struct{})}
}

func (e *endpointState) set(ep string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.endpoint = ep
	if !e.readyClosed {
		close(e.ready)
		e.readyClosed = true
	}
}

func (e *endpointState) clear() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.endpoint = ""
	if e.readyClosed {
		e.ready = make(chan struct{})
		e.readyClosed = false
	}
}

func (e *endpointState) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	if !e.readyClosed {
		close(e.ready)
		e.readyClosed = true
	}
}

// get blocks until an endpoint is available or ctx is canceled. If the
// state is closed, it returns io.ErrClosedPipe.
func (e *endpointState) get(ctx context.Context) (string, error) {
	for {
		e.mu.Lock()
		if e.closed {
			e.mu.Unlock()
			return "", io.ErrClosedPipe
		}
		if e.endpoint != "" {
			ep := e.endpoint
			e.mu.Unlock()
			return ep, nil
		}
		ready := e.ready
		e.mu.Unlock()

		select {
		case <-ready:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}
