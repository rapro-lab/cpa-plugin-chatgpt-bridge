# v0.1.0

Initial public release of **ChatGPT Bridge** (`chatgpt-bridge`), a native Go C-ABI plugin for **CLIProxyAPI / EasyCLIProxyAPI**.

## Highlights

- **Zero external Go dependencies**: compiles into a compact native shared library (`.dll` / `.so` / `.dylib`) via `go build -buildmode=c-shared`.
- **ChatGPT Android API bridge**: translates OpenAI Chat Completions requests to `android.chat.openai.com/backend-api` (authenticated) and `backend-anon` (guest fallback) with live SSE streaming and conversation recovery.
- **Multi-account token rotation & rate-limit handling**: automatic account rotation, immediate HTTP `429` propagation on rate-limited accounts, and per-account health tracking.
- **OpenAI `<tool_call>` support & session affinity**: preserves multi-turn context and structured tool calls across requests.
- **Embedded Web UI & Management API**: manage accounts, inspect usage, and test models directly through CPA's management interface on port `:8317`.
- **Chrome Extension token sync**: one-click or automatic session `accessToken` sync directly to CPA over HTTP (no extra port required).

## Assets

- `chatgpt-bridge_0.1.0_windows_amd64.zip` (`chatgpt-bridge.dll`)
- `chatgpt-bridge_0.1.0_linux_amd64.zip` (`chatgpt-bridge.so`)
- `chatgpt-bridge_0.1.0_linux_arm64.zip` (`chatgpt-bridge.so`)
- `chatgpt-bridge_0.1.0_darwin_amd64.zip` (`chatgpt-bridge.dylib`)
- `chatgpt-bridge_0.1.0_darwin_arm64.zip` (`chatgpt-bridge.dylib`)
- `chatgpt-bridge-extension_0.1.0.zip` (Chrome extension for token sync)
- `checksums.txt` (SHA-256 checksums for all archives)
