<!--
Thanks for sending a PR! A few quick asks so we can review it fast:

- One logical change per PR.
- Keep the diff small. Refactors and feature work in separate PRs.
- If this is a work in progress, open it as a Draft PR.
-->

## Summary

<!-- What does this PR change, in one or two sentences? -->

## Motivation

<!-- Why is this change needed? Link to any related issue: "Fixes #123" / "Refs #456" -->

## Approach

<!-- How does the change work? Anything reviewers should pay particular attention to? -->

## Test plan

<!-- How did you verify this works? New unit tests? Manual smoke test? Checked against a real MCP server? -->

- [ ] `go test ./...` passes locally
- [ ] `go vet ./...` passes locally
- [ ] `gofmt -l .` is clean
- [ ] New behavior is covered by tests (unit or integration)
- [ ] No new runtime dependencies were introduced
- [ ] No hardcoded org/URL references were added to `.go` files

## Backwards compatibility

<!-- Fully compatible / behind a new flag / breaking change? If breaking, justify. -->

## Additional notes

<!-- Screenshots, debug logs (with secrets redacted), benchmarks, anything else. -->
