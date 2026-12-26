# 🎃 Bumpkin

A semantic version tagger CLI for git repositories. Inspired by [antfu/bumpp](https://github.com/antfu/bumpp).

## Features

- **Interactive TUI** - Select version bumps with keyboard navigation
- **Non-interactive CLI** - Automate versioning in CI/CD pipelines
- **Conventional Commits** - Auto-detect version bump from commit history
- **Prerelease Support** - Full alpha/beta/rc workflow
- **Hook System** - Run scripts before/after tagging
- **Configurable** - Via CLI flags or `.bumpkin.yaml`

## Installation

### Install Script (Recommended)

```bash
# binary will be $(go env GOPATH)/bin/bumpkin
curl -sSfL https://raw.githubusercontent.com/benny123tw/bumpkin/HEAD/install.sh | sh -s -- -b $(go env GOPATH)/bin

# or install it into ./bin/
curl -sSfL https://raw.githubusercontent.com/benny123tw/bumpkin/HEAD/install.sh | sh -s

# In Alpine Linux (as it does not come with curl by default)
wget -O- -nv https://raw.githubusercontent.com/benny123tw/bumpkin/HEAD/install.sh | sh -s

bumpkin version
```

### Homebrew (macOS and Linux)

```bash
brew install --cask benny123tw/tap/bumpkin
```

### Go Install

```bash
go install github.com/benny123tw/bumpkin/cmd/bumpkin@latest
```

### Build from Source

```bash
git clone https://github.com/benny123tw/bumpkin.git
cd bumpkin
just build
```

## Usage

### Interactive Mode

Run without flags to launch the interactive TUI:

```bash
bumpkin
```

Navigate with arrow keys, select a version bump, and confirm.

### Non-Interactive Mode

Use flags for automation:

```bash
# Bump patch version (1.2.3 -> 1.2.4)
bumpkin --patch --yes

# Bump minor version (1.2.3 -> 1.3.0)
bumpkin --minor --yes

# Bump major version (1.2.3 -> 2.0.0)
bumpkin --major --yes

# Set specific version
bumpkin --set-version 2.0.0 --yes

# Auto-detect from conventional commits
bumpkin --conventional --yes
```

### Prerelease Versions

```bash
# Create alpha (1.2.3 -> 1.2.4-alpha.0)
bumpkin --alpha --yes

# Create beta (1.2.4-alpha.0 -> 1.2.4-beta.0)
bumpkin --beta --yes

# Create release candidate (1.2.4-beta.0 -> 1.2.4-rc.0)
bumpkin --rc --yes

# Promote to release (1.2.4-rc.0 -> 1.2.4)
bumpkin --release --yes
```

### Additional Options

```bash
# Preview changes without executing
bumpkin --patch --dry-run

# Create tag but don't push
bumpkin --patch --yes --no-push

# Skip hook execution
bumpkin --patch --yes --no-hooks

# JSON output for scripting. The output of hooks goes to stderr
bumpkin --patch --yes --json

# Custom tag prefix (default: v)
bumpkin --patch --yes --prefix "ver"

# Custom remote (default: origin)
bumpkin --patch --yes --remote upstream
```

## Configuration

Create `.bumpkin.yaml` in your repository root. It also applies when you run `bumpkin` in a subdirectory, unless a config file is nearer or the repository belongs to another user. Hooks run in the directory of that file. With `--config`, they run in the current directory.

```yaml
# Tag prefix (default: "v")
prefix: "v"

# Git remote (default: "origin")
remote: "origin"

# Hooks
hooks:
  # Run before creating tag (aborts on failure)
  pre-tag:
    - "npm version $BUMPKIN_VERSION --no-git-tag-version"
    - "./scripts/update-changelog.sh"
  
  # Run after creating tag (aborts on failure)
  post-tag:
    - "echo Tagged $BUMPKIN_TAG"
  
  # Run after pushing tag (fail-open: continues on failure, reports warnings)
  post-push:
    - "curl -X POST $SLACK_WEBHOOK -d '{\"text\": \"Released $BUMPKIN_TAG\"}'"
    - "./scripts/notify-team.sh"
```

### Hook Phases

Hooks execute in this order:

```
pre-tag → create tag → post-tag → push → post-push
```

| Phase | Behavior on Failure |
|-------|---------------------|
| `pre-tag` | Aborts - tag not created |
| `post-tag` | Aborts - tag already created, but not pushed |
| `post-push` | Warning - tag already pushed (fail-open) |

**Note:** `post-push` hooks use fail-open behavior: if a hook fails, subsequent hooks still execute and warnings are reported. This is ideal for notifications where you don't want one failing webhook to block others.

In the interactive UI, pressing ctrl+c twice ends the running hook and the processes that it started. On Windows it ends only the hook itself, and nowhere does it end a process that has moved to its own session. Hooks cannot ask for input there: one that reads from the terminal waits until you end it. Use `--yes` with a version flag for such hooks.

### Hook Environment Variables

Hooks receive these environment variables:

| Variable | Description |
|----------|-------------|
| `BUMPKIN_VERSION` | New version (without prefix) |
| `BUMPKIN_PREVIOUS_VERSION` | Previous version |
| `BUMPKIN_TAG` | Full tag name (with prefix) |
| `BUMPKIN_PREFIX` | Tag prefix |
| `BUMPKIN_REMOTE` | Remote name |
| `BUMPKIN_COMMIT` | Commit hash being tagged. If a `pre-tag` hook commits, the next hooks get the new commit |
| `BUMPKIN_DRY_RUN` | Always "false", because a dry run skips hooks |

## Exit Codes

| Code | Description |
|------|-------------|
| 0 | Success |
| 1 | General error |
| 2 | Invalid arguments |
| 3 | Not a git repository |
| 5 | User cancelled, also by leaving the interactive UI without a release |
| 6 | Hook execution failed |

## Conventional Commits

When using `--conventional`, bumpkin analyzes commits since the last tag:

| Commit Type | Version Bump |
|-------------|--------------|
| `feat!:` or `BREAKING CHANGE:` | Major |
| `feat:` | Minor |
| `fix:`, `docs:`, `chore:`, etc. | Patch |

Example:
```bash
git commit -m "feat: add user authentication"  # -> minor bump
git commit -m "fix: resolve login bug"         # -> patch bump
git commit -m "feat!: redesign API"            # -> major bump
```

## Development

Requires:
- Go 1.24+
- [just](https://github.com/casey/just) (optional, for task running)
- [golangci-lint](https://golangci-lint.run/) (for linting)

```bash
# Run tests
just test

# Run linter
just lint

# Run both
just check

# Build binary
just build

# Run interactive mode
just run
```

## License

MIT
