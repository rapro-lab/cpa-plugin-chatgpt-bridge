<p align="center">
  <img src="logo.png" alt="ChatGPT Bridge Logo" width="140" height="140" />
</p>

<h1 align="center">ChatGPT Bridge (CLIProxyAPI Plugin)</h1>

<p align="center">
  Native Go plugin (<code>c-shared</code> <code>.dll</code> / <code>.so</code> / <code>.dylib</code>) for <strong>CLIProxyAPI</strong> &amp; <strong>EasyCLIProxyAPI</strong> that bridges the ChatGPT Android API directly inside CPA — with zero external Go dependencies.
</p>

<p align="center">
  <a href="https://github.com/rapro-lab/cpa-plugin-chatgpt-bridge/releases"><img src="https://img.shields.io/github/v/release/rapro-lab/cpa-plugin-chatgpt-bridge?color=10A37F" alt="Latest Release" /></a>
  <a href="https://github.com/rapro-lab/cpa-plugin-chatgpt-bridge/actions/workflows/release.yml"><img src="https://img.shields.io/github/actions/workflow/status/rapro-lab/cpa-plugin-chatgpt-bridge/release.yml?label=build" alt="Build Status" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-38BDF8" alt="MIT License" /></a>
</p>

---

## Features

- **Zero external Go dependencies**: compiles to a single native shared library (`chatgpt-bridge.dll`, `chatgpt-bridge.so`, `chatgpt-bridge.dylib`).
- **ChatGPT Android API bridge**: translates OpenAI Chat Completions requests to `android.chat.openai.com/backend-api` (authenticated) and `backend-anon` (guest fallback) with live SSE streaming and conversation recovery.
- **Multi-account token rotation**: round-robin account pool with JWT inspection, cooldowns, and immediate HTTP `429` propagation on rate-limited accounts.
- **Active-only live model catalog**: automatically syncs available models from your active ChatGPT account, filters internal alpha gate slugs, and replaces stale catalog entries on sync.
- **Live context limits & opt-in attachment mode**: adjust prompt/system character budgets, advertised `/v1/models` `context_length`, and large-prompt handling (`truncate` or `attachment` via ChatGPT's 3-step `/backend-api/files` upload with automatic fallback to safe truncation) without restarting CPA.
- **OpenAI `<tool_call>` support & session affinity**: maintains multi-turn sessions and structured tool-calling protocol.
- **Embedded Web UI dashboard**: manage accounts, inspect usage, tune context/attachment limits, and pair the Chrome extension directly inside CPA at `/v0/resource/plugins/chatgpt-bridge/manage`.
- **Direct HTTP Chrome Extension sync**: captures your ChatGPT `accessToken` and syncs directly to CPA on port `:8317` (no extra local server or port required).

---

## Quick Start (Install from GitHub Releases)

1. Download the archive for your OS and architecture from [**Releases**](https://github.com/rapro-lab/cpa-plugin-chatgpt-bridge/releases):
   - Windows x64: `chatgpt-bridge_<version>_windows_amd64.zip`
   - Linux x64 / ARM64: `chatgpt-bridge_<version>_linux_amd64.zip` / `linux_arm64.zip`
   - macOS Intel / Apple Silicon: `chatgpt-bridge_<version>_darwin_amd64.zip` / `darwin_arm64.zip`
2. Extract the single library file (`chatgpt-bridge.dll`, `chatgpt-bridge.so`, or `chatgpt-bridge.dylib`) into your CLIProxyAPI / EasyCLIProxyAPI plugins directory:
   ```text
   <EasyCLIProxyAPI>/cpa-core/plugins/<os>/<arch>/chatgpt-bridge.<ext>
   ```
   *(Example on Windows: `<EasyCLIProxyAPI>\cpa-core\plugins\windows\amd64\chatgpt-bridge.dll`)*
3. Restart CLIProxyAPI / EasyCLIProxyAPI. The plugin registers automatically as `chatgpt-bridge` and adds **ChatGPT Bridge** to the Management UI sidebar (`/v0/resource/plugins/chatgpt-bridge/manage`).

---

## Chrome Extension Setup

1. Download and unzip `chatgpt-bridge-extension_<version>.zip` from [**Releases**](https://github.com/rapro-lab/cpa-plugin-chatgpt-bridge/releases) (or use the `browser-extension/` folder from this repo).
2. Open `chrome://extensions` in Chrome/Edge/Brave, enable **Developer mode**, click **Load unpacked**, and select the extracted folder.
3. Open **ChatGPT Bridge** in your CPA Management UI (`/v0/resource/plugins/chatgpt-bridge/manage`), enter your Management Key, and click **"Copiar configuração da extensão"**.
4. Click the extension icon in Chrome, paste the JSON into the pairing box, and click **"Salvar e Parear"**.
5. Whenever you visit `https://chatgpt.com`, the extension automatically captures and syncs your `accessToken` to CPA (you can also copy it manually with one click anytime).

---

## Configuration (`config.yaml`)

Optional overrides under `plugins.configs.chatgpt-bridge`:

```yaml
plugins:
  configs:
    chatgpt-bridge:
      model_prefix: "chatgpt-bridge/"
      route_unprefixed_models: true
      anon_fallback: true
      upstream_timeout_sec: 90
```

| Field | Default | Description |
|---|---|---|
| `model_prefix` | `"chatgpt-bridge/"` | Prefix added to exposed model IDs. |
| `route_unprefixed_models` | `true` | Also accept unprefixed model IDs when no other provider handles them. |
| `anon_fallback` | `true` | Fall back to `backend-anon` when no authenticated account is available. |
| `upstream_timeout_sec` | `90` | HTTP timeout (seconds) for upstream ChatGPT requests. |

---

## Runtime Context & Attachment Settings

Persisted in `<data_dir>/settings.json` and editable live via the **"Limites de Contexto & Anexos"** card in `/v0/resource/plugins/chatgpt-bridge/manage` or `GET/POST /v0/management/chatgpt-bridge/settings` (supports `{"reset": true}`):

| Setting | Default | Allowed Range / Values | Description |
|---|---|---|---|
| `max_prompt_chars` | `72000` | `4000` – `2000000` | Maximum prompt size (characters) before truncation or attachment upload triggers. |
| `max_system_chars` | `16000` | `1000` – `500000` | Maximum system prompt size (characters). |
| `model_context_tokens` | `20000` | `2000` – `1000000` | Context length advertised by `/v1/models` (`context_length`), updated live. |
| `large_prompt_mode` | `"truncate"` | `"truncate"` / `"attachment"` | `"attachment"` uploads oversized prompts per account via `/backend-api/files` and automatically falls back to safe truncation on upload failure, quota (`429`), or anonymous mode. |

---

## Architecture

- **`cmd/chatgpt-bridge-plugin/main.go`**: CGo C ABI v1 exports (`cliproxy_plugin_init`, `cliproxyPluginInit`, `cliproxyPluginCall`, `cliproxyPluginFree`, `cliproxyPluginShutdown`).
- **`internal/bridge/`**:
  - `client.go`: Android API HTTP client with proxy support, `/conversation`, `/models`, `/files` 3-step attachment uploads, and conversation recovery (`GET /conversation/{id}`).
  - `translate.go` & `tools/tools.go`: OpenAI Chat Completions to Android payload translator, large-prompt truncation/attachment preparation, and `<tool_call>` prompt protocol, parser, and schema validator.
  - `settings.go`: Thread-safe runtime settings store (`settings.json`) with normalization, bounds validation, and reset support.
  - `state.go`: Thread-safe `SessionStore` (LRU 1000, 2h TTL, per-session mutex, atomic JSON persistence) and `AccountStore` (multi-account JWT `InspectJWT`, round-robin `PickReady`, cooldowns).
  - `sse.go`: Live Android SSE consumer with incremental streaming callback, per-account attachment upload + truncation fallback, conversation recovery fallback, and `backend-anon` fallback.
- **`internal/cpa/`**:
  - `plugin.go`, `config.go`, `auth.go`, `models.go`, `executor.go`: CPA Schema v10 RPC integration (`plugin.register`, `auth.*`, `model.*`, `executor.execute`, `executor.execute_stream`, `host.stream.emit`/`close`, `host.auth.save`).
  - `management.go` & `webui.go`: Management API under `/v0/management/chatgpt-bridge/*` (including `POST /extension-sync` and `GET/POST /settings`) and embedded HTML dashboard at `/v0/resource/plugins/chatgpt-bridge/manage`.
- **`browser-extension/`**: Chrome MV3 extension for automatic or one-click `accessToken` sync.

---

## Building from Source

Requires Go 1.24+ and a C compiler (`gcc` / MinGW-w64 on Windows):

```powershell
# Run vet and unit tests
go vet ./...
go test -v ./...

# Build Windows DLL (stripped for compact size)
$env:CGO_ENABLED="1"
go build -trimpath -ldflags="-s -w" -buildmode=c-shared -o dist/plugins/windows/amd64/chatgpt-bridge.dll ./cmd/chatgpt-bridge-plugin
```

---

## CLIProxyAPI Plugin Store Readiness

This repository follows the official [`CLIProxyAPI-Plugins-Store`](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store) specification:

- `registry-entry.json` contains the ready-to-submit registry entry.
- Tagged releases (`v*`) automatically build and publish `<id>_<version>_<goos>_<goarch>.zip` (containing only `<id>.<ext>` at archive root) and `checksums.txt`.

## License

[MIT](LICENSE)
