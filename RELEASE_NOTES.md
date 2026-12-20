# v0.2.0

Feature and reliability release for **ChatGPT Bridge** (`chatgpt-bridge`), a native Go C-ABI plugin for **CLIProxyAPI / EasyCLIProxyAPI**.

## What's New

- **Live Context & Prompt Limit Settings**: runtime settings persisted in `settings.json` (`max_prompt_chars`, `max_system_chars`, `model_context_tokens`, and `large_prompt_mode`), configurable live without restarting CPA.
- **Web UI Context Card & Management API**: added the **"Limites de Contexto & Anexos"** card to `/v0/resource/plugins/chatgpt-bridge/manage` and `GET/POST /v0/management/chatgpt-bridge/settings` (including reset-to-defaults support) with live `/v1/models` `context_length` updates.
- **Opt-in Attachment Mode for Large Prompts**: when `large_prompt_mode` is set to `"attachment"`, prompts exceeding `max_prompt_chars` are uploaded via ChatGPT's 3-step `/backend-api/files` flow per account/token, with automatic fallback to safe truncation on upload errors, quota limits (`429`), or anonymous mode.
- **Active-Only Model Catalog**: pruned legacy bundled fallback slugs to the 11 active models, filtered internal alpha gate slugs (`chatgpt_alpha_model_external_access_reserved_gate*`), replaced catalog entries on live sync instead of only merging, and added automatic live model sync on first listing when an account is ready.

## Assets

- `chatgpt-bridge_0.2.0_windows_amd64.zip` (`chatgpt-bridge.dll`)
- `chatgpt-bridge_0.2.0_linux_amd64.zip` (`chatgpt-bridge.so`)
- `chatgpt-bridge_0.2.0_linux_arm64.zip` (`chatgpt-bridge.so`)
- `chatgpt-bridge_0.2.0_darwin_amd64.zip` (`chatgpt-bridge.dylib`)
- `chatgpt-bridge_0.2.0_darwin_arm64.zip` (`chatgpt-bridge.dylib`)
- `chatgpt-bridge-extension_0.2.0.zip` (Chrome extension for token sync)
- `checksums.txt` (SHA-256 checksums for all archives)
