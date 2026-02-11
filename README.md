# gt

AI-powered git commit tool. Uses [OpenRouter](https://openrouter.ai) to generate per-file commit messages from diffs, presented in a rich terminal UI.

## Why

Vibe coding with AI generates a high volume of changes — dozens of files touched per prompt. Manually writing commit messages for each file, staging, committing, and pushing becomes the bottleneck. `gt` removes that friction: it reads your diffs, generates per-file conventional commit messages, and lets you select, commit, and push everything from a single TUI. You stay in flow instead of context-switching to git housekeeping.

## How it works

1. `gt` reads `git status` and generates diffs for each changed file.
2. Diffs are sent to an AI model (via OpenRouter) to produce conventional commit messages (`type(scope): description`).
3. A TUI displays all changed files with their AI-generated messages.
4. You select files, review messages, and commit — each file gets its own atomic commit.

## Prerequisites

- **Go 1.21+**
- **Git**
- **[OpenRouter](https://openrouter.ai) API key** — sign up and grab a key from the dashboard
- **[GitHub CLI (`gh`)](https://cli.github.com)** — optional, required for push and repo creation features

## Installation

```bash
# Clone and build
git clone https://github.com/himakarreddy/gt.git
cd gt
go build -o gt ./cmd/gt

# Or install directly to $GOPATH/bin
go install github.com/himakarreddy/gt/cmd/gt@latest
```

## Quick start

```bash
# 1. Configure your API key and pick a model
gt setup

# 2. Navigate to any git repo and view changes
cd /path/to/your/repo
gt status
```

## Commands

### `gt setup`

Configure your OpenRouter API key and select an AI model interactively.

```bash
gt setup
# Enter your OpenRouter API key: sk-or-...
# Fetching models from OpenRouter...
# (interactive model picker)
```

Config is saved to `~/.gt.yaml` with `0600` permissions.

### `gt init`

Initialize a git repo and optionally create a GitHub remote.

```bash
gt init                          # just git init
gt init -r my-project            # create private GitHub repo "my-project"
gt init -r org/my-project        # create under an org
gt init -r my-project --public   # create public repo
```

Requires the `gh` CLI to be installed and authenticated for repo creation.

### `gt status`

Show changed files with AI-generated commit messages in a TUI.

```bash
gt status          # one-shot view
gt status -w       # watch mode — auto-refreshes on file changes
```

#### TUI keybindings

| Key | Action |
|-----|--------|
| `j` / `k` / `↑` / `↓` | Navigate files |
| `space` | Toggle file selection |
| `a` | Select / deselect all |
| `c` / `enter` | Commit selected files |
| `r` | Regenerate message for current file |
| `p` | Push to remote (current branch or new branch) |
| `g` | Generate `.gitignore` (shown when missing) |
| `q` / `ctrl+c` | Quit |

### `gt models`

Switch the AI model after initial setup.

```bash
gt models
```

## Configuration

Stored in `~/.gt.yaml`:

```yaml
api_key: "sk-or-..."
model: "openai/gpt-4o"
```

## Project structure

```
gt/
├── cmd/gt/main.go              # CLI entry point (cobra commands)
└── internal/
    ├── ai/client.go            # OpenRouter API client
    ├── config/config.go        # YAML config management
    ├── git/git.go              # Git operations wrapper
    ├── tui/
    │   ├── status.go           # Main status TUI
    │   └── modelselect.go      # Model selection TUI
    └── watcher/watcher.go      # Filesystem watcher with debounce
```

## License

See [LICENSE](LICENSE) for details.
