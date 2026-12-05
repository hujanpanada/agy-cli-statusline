# agy-cli-statusline

Cross-platform custom status line for Google Antigravity CLI (`agy`) with zero external dependencies, written in Go (plus the legacy Node.js fallback `statusline.js`).

```text
settle(main)  [skip-perm]  [default]  (.venv)
7.9% ctx  usage(87%w, 85%fh)
Gemini 4 Hydrogen(high)
```

Using a compiled static Go binary eliminates Node.js V8 startup overhead so `agy` statusline updates stay well under the 5-second timeout even during heavy builds.

## Segments

- **`dir(branch)`** — Current workspace folder and active Git branch (resolved from payload or by reading `.git/HEAD` directly with zero child process spawns).
- **`[skip-perm]`** — Shown when running with `--dangerously-skip-permissions` or `toolPermission: "always-proceed"`.
- **`[default]` / `[accept-edits]` / `[auto]` / `[plan]`** — Active agent mode (from latest `SetCycleMode` log entry, payload, or `settings.json`).
- **`(.venv)`** — Active Python virtualenv (`VIRTUAL_ENV`, `CONDA_DEFAULT_ENV`, `.venv`, or `venv`).
- **`ctx`** — Context window usage percentage (white, yellow at >=60%, red at >=90%).
- **`usage(w, fh)`** — Minimum remaining quota across weekly (`%w`) and 5-hour (`%fh`) buckets, colored independently per bucket (green, yellow <50%, red <20%).
- **`Model(effort)`** — Active model name and reasoning effort.

## Install

Download the prebuilt binary for your OS/architecture from [GitHub Releases](https://github.com/hujanpanada/agy-cli-statusline/releases), or build locally with Go 1.22+.

### Linux / macOS

```bash
mkdir -p ~/.gemini/antigravity-cli

# Linux (x86_64) via curl (or use wget -qO ~/.gemini/antigravity-cli/statusline ...):
curl -fsSL -o ~/.gemini/antigravity-cli/statusline \
  https://github.com/hujanpanada/agy-cli-statusline/releases/latest/download/agy-statusline-linux-amd64
chmod +x ~/.gemini/antigravity-cli/statusline

# Other targets:
#   Linux arm64:  agy-statusline-linux-arm64
#   macOS Intel:  agy-statusline-darwin-amd64
#   macOS Apple:  agy-statusline-darwin-arm64

# Or build locally with Go:
# go build -trimpath -ldflags="-s -w" -o ~/.gemini/antigravity-cli/statusline .
```

In `~/.gemini/antigravity-cli/settings.json`:

```json
{
  "statusLine": {
    "type": "command",
    "command": "~/.gemini/antigravity-cli/statusline",
    "enabled": true,
    "stack_with_default": false
  }
}
```

### Windows

Download `agy-statusline-windows-amd64.exe` (or `agy-statusline-windows-arm64.exe`) with PowerShell / `curl.exe`:

```powershell
New-Item -ItemType Directory -Force -Path "$env:USERPROFILE\.gemini\antigravity-cli" | Out-Null
curl.exe -fsSL -o "$env:USERPROFILE\.gemini\antigravity-cli\statusline.exe" `
  https://github.com/hujanpanada/agy-cli-statusline/releases/latest/download/agy-statusline-windows-amd64.exe
```

Then in `%USERPROFILE%\.gemini\antigravity-cli\settings.json`:

```json
{
  "statusLine": {
    "type": "command",
    "command": "C:/Users/<you>/.gemini/antigravity-cli/statusline.exe",
    "enabled": true,
    "stack_with_default": false
  }
}
```

### Node.js Fallback (`statusline.js`)

`statusline.js` remains available if you prefer running via Node.js instead of the compiled Go binary (`"command": "~/.gemini/antigravity-cli/statusline.js"` on Linux/macOS, or `"node C:/Users/<you>/.gemini/antigravity-cli/statusline.js"` on Windows).

## Test

```bash
go test -v ./...
node --test test.js
```
