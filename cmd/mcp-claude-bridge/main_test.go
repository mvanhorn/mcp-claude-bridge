package main

import "testing"

func TestRedactURL(t *testing.T) {
	cases := map[string]string{
		"https://host:5183/mcp":                  "https://host:5183/mcp",
		"https://user:s3cret@host:5183/mcp":      "https://REDACTED@host:5183/mcp",
		"https://user@host/mcp":                  "https://REDACTED@host/mcp",
		"not a url":                              "not a url",
		"":                                       "",
		"https://host/mcp?token=abc":             "https://host/mcp?token=abc",
		"https://u:p@host/mcp?token=abc":         "https://REDACTED@host/mcp?token=abc",
	}
	for in, want := range cases {
		if got := redactURL(in); got != want {
			t.Errorf("redactURL(%q) = %q, want %q", in, got, want)
		}
	}
}
