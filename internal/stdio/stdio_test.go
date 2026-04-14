package stdio

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestReadMessageFramed(t *testing.T) {
	body := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	input := "Content-Length: " + itoa(len(body)) + "\r\n\r\n" + body
	r := NewReader(strings.NewReader(input))

	got, err := r.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if string(got) != body {
		t.Errorf("got %q, want %q", got, body)
	}
}

func TestReadMessageFramedMultiple(t *testing.T) {
	a := `{"id":1}`
	b := `{"id":2}`
	input := "Content-Length: " + itoa(len(a)) + "\r\n\r\n" + a +
		"Content-Length: " + itoa(len(b)) + "\r\n\r\n" + b
	r := NewReader(strings.NewReader(input))

	got1, err := r.ReadMessage()
	if err != nil {
		t.Fatalf("first ReadMessage: %v", err)
	}
	got2, err := r.ReadMessage()
	if err != nil {
		t.Fatalf("second ReadMessage: %v", err)
	}
	if string(got1) != a || string(got2) != b {
		t.Errorf("got (%q, %q)", got1, got2)
	}
}

func TestReadMessagePlainJSON(t *testing.T) {
	input := `{"id":1}` + "\n" + `{"id":2}` + "\n"
	r := NewReader(strings.NewReader(input))

	got1, err := r.ReadMessage()
	if err != nil {
		t.Fatalf("first ReadMessage: %v", err)
	}
	if string(got1) != `{"id":1}` {
		t.Errorf("first = %q", got1)
	}
	got2, err := r.ReadMessage()
	if err != nil {
		t.Fatalf("second ReadMessage: %v", err)
	}
	if string(got2) != `{"id":2}` {
		t.Errorf("second = %q", got2)
	}
	if _, err := r.ReadMessage(); !errors.Is(err, io.EOF) {
		t.Errorf("expected EOF, got %v", err)
	}
}

func TestReadMessageSkipsLeadingBlankLines(t *testing.T) {
	input := "\r\n\r\n" + `{"id":1}` + "\n"
	r := NewReader(strings.NewReader(input))
	got, err := r.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if string(got) != `{"id":1}` {
		t.Errorf("got %q", got)
	}
}

func TestReadMessageEOF(t *testing.T) {
	r := NewReader(strings.NewReader(""))
	if _, err := r.ReadMessage(); !errors.Is(err, io.EOF) {
		t.Errorf("expected EOF, got %v", err)
	}
}

func TestReadMessageMissingContentLength(t *testing.T) {
	r := NewReader(strings.NewReader("X-Other: 1\r\n\r\n"))
	if _, err := r.ReadMessage(); err == nil {
		t.Fatal("expected error for missing Content-Length")
	}
}

func TestWriteMessage(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteMessage(&buf, []byte(`{"ok":true}`)); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}
	if got := buf.String(); got != `{"ok":true}`+"\n" {
		t.Errorf("got %q", got)
	}
}

func TestWriteMessageUnwrapsQuotedJSON(t *testing.T) {
	var buf bytes.Buffer
	// Outer JSON string that contains a JSON object inside.
	if err := WriteMessage(&buf, []byte(`"{\"ok\":true}"`)); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}
	if got := buf.String(); got != `{"ok":true}`+"\n" {
		t.Errorf("got %q", got)
	}
}

func TestWriteMessageDropsNonJSON(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteMessage(&buf, []byte(`not json`)); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("expected empty buffer, got %q", buf.String())
	}
}

func TestWriteMessageEmptyPayload(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteMessage(&buf, []byte("   \n\t")); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("expected empty buffer, got %q", buf.String())
	}
}

func TestLooksLikeJSON(t *testing.T) {
	cases := map[string]bool{
		`{"a":1}`: true,
		`[1,2,3]`: true,
		`"str"`:   true,
		`   {}`:   true,
		``:        false,
		`abc`:     false,
		`123`:     false,
	}
	for in, want := range cases {
		if got := LooksLikeJSON(in); got != want {
			t.Errorf("LooksLikeJSON(%q) = %v, want %v", in, got, want)
		}
	}
}

func itoa(n int) string {
	// local helper to avoid importing strconv in tests.
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
