# Contributing to Culture

Follow these standards for code, docs, and commits in this repository.

## Code and comments

Keep code self-explanatory through names, types, and tests instead of prose.

- Delete narration comments, section banners, commented-out code, and workaround excuses.
- Keep comments only for license headers, public Application Programming Interface contracts, or non-obvious behavior forced by Kubernetes, the browser canvas, Go, or the operating system.
- When code in this repository feels surprising enough to need a comment, rename, extract, or type it instead.
- Do not add lint suppressions that hide correctness or safety checks.

## Agent instructions and rules

Encode every enforceable constraint in Go types, unit tests, `.gitignore`, or Continuous Integration before writing prose.

- Delete any doc or rule that restates source layout, flags, `.gitignore` entries, or Continuous Integration checks.
- Keep `AGENTS.md` limited to short guardrails that the compiler, tests, and Continuous Integration cannot enforce on their own.

## Documentation and commit messages

Write docs and commit messages so a tired engineer understands them on the first read.

- Use short, active sentences in present tense with one idea per sentence.
- Write sentence-case headings, straight quotes, serial commas, and tab-indented code snippets.
- Avoid em dashes, en dashes, slashes in prose, mid-sentence colons, vague hedging, and filler vocabulary.
- Spell out abbreviations and arrows in prose, and write real symbol, file, and command names.
- Verify every number, benchmark claim, and command at the commit that lands it.

## Pre-push check

Turn on the pre-push hook once per clone.

	git config core.hooksPath .githooks

The hook and Continuous Integration both run `tools/check.sh`. It needs Node.js. Along with the Go checks, it runs [deadcode](https://pkg.go.dev/golang.org/x/tools/cmd/deadcode) to find functions that nothing calls.

Before you push a feature or doc change, also run a fresh review against `git diff main` to remove unnecessary comments and prune duplicate prose.
