# Security Policy

## Supported versions

Only the latest released minor version is supported for security fixes. Older versions may be patched on a best-effort basis.

## Reporting a vulnerability

Please report security issues **privately**. Do not open a public GitHub issue.

Preferred channel: GitHub's *"Report a vulnerability"* button under the **Security** tab of this repository (private advisory). If that is not available to you, contact the maintainer listed in [`.github/CODEOWNERS`](.github/CODEOWNERS) through their public GitHub profile and ask for a private channel before sharing any details.

Please include:

- A description of the issue and the potential impact
- Steps to reproduce, or a minimal proof of concept
- The version of `mcp-claude-bridge` and the Go toolchain you used
- Any relevant configuration (with secrets redacted)

Expect an acknowledgement within **3 business days**, a triage assessment within **10 business days**, and a fix or mitigation within **30 days** of confirmation. If a fix cannot be shipped in that window, a disclosure timeline will be coordinated with you.

## Scope

In scope:

- The `mcp-claude-bridge` binary itself
- The Go packages under `internal/`
- Documented configuration examples in this repository

Out of scope:

- Vulnerabilities in MCP servers you connect to
- Vulnerabilities in Claude Desktop
- Misconfiguration of TLS trust stores on your host OS
- The `--insecure-skip-verify` flag (it is documented as unsafe)

## Hardening notes for operators

- Always prefer proper TLS with a trusted CA over `--insecure-skip-verify`.
- Treat the Claude Desktop config file as a secret — it may contain tokens passed via `--header`.
- Prefer short-lived credentials over long-lived bearer tokens where your server supports it.
- Keep the bridge binary up to date; releases are published via the GitHub Actions workflow in this repo.
