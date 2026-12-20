package cpa

const managePageHTML = `<!DOCTYPE html>
<html lang="pt-BR">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>ChatGPT Bridge — EasyCLIProxyAPI</title>
<style>
  :root {
    --bg: #0f1117;
    --card: #171b24;
    --border: #262c3a;
    --text: #e6ebf5;
    --muted: #93a0b8;
    --accent: #10a37f;
    --accent-hover: #0d8c6d;
    --danger: #e5484d;
    --warn: #f5a524;
    --blue: #3b82f6;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0; padding: 24px;
    background: var(--bg); color: var(--text);
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
    line-height: 1.5;
  }
  .container { max-width: 1040px; margin: 0 auto; }
  header {
    display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between;
    gap: 12px; margin-bottom: 20px; border-bottom: 1px solid var(--border); padding-bottom: 16px;
  }
  h1 { margin: 0; font-size: 20px; display: flex; align-items: center; gap: 10px; }
  .badge {
    font-size: 11px; padding: 2px 8px; border-radius: 999px;
    background: rgba(16,163,127,0.16); color: #34d399; border: 1px solid rgba(16,163,127,0.35);
  }
  .grid {
    display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
    gap: 12px; margin-bottom: 20px;
  }
  .stat {
    background: var(--card); border: 1px solid var(--border); border-radius: 10px; padding: 14px 16px;
  }
  .stat-label { font-size: 12px; color: var(--muted); }
  .stat-value { font-size: 22px; font-weight: 600; margin-top: 4px; }
  .card {
    background: var(--card); border: 1px solid var(--border); border-radius: 10px;
    padding: 18px; margin-bottom: 18px;
  }
  .card h2 { margin: 0 0 10px 0; font-size: 15px; }
  .card p { margin: 0 0 12px 0; font-size: 13px; color: var(--muted); }
  .row { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }
  input, textarea, select {
    background: #0d1016; color: var(--text); border: 1px solid var(--border);
    border-radius: 8px; padding: 9px 12px; font-size: 13px; font-family: inherit;
  }
  input, select { flex: 1; min-width: 220px; }
  .settings-grid {
    display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
    gap: 12px; margin-bottom: 14px;
  }
  .field { display: flex; flex-direction: column; gap: 5px; }
  .field label { font-size: 12px; color: var(--muted); font-weight: 500; }
  .field input, .field select { min-width: 0; width: 100%; }
  .field .hint { font-size: 11px; color: var(--muted); }
  textarea { width: 100%; min-height: 76px; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
  button {
    border: 0; border-radius: 8px; padding: 9px 14px; font-size: 13px; font-weight: 500;
    cursor: pointer; background: var(--accent); color: #fff; transition: background 0.15s;
  }
  button:hover { background: var(--accent-hover); }
  button.secondary { background: #262c3a; color: var(--text); }
  button.secondary:hover { background: #333b4d; }
  button.danger { background: rgba(229,72,77,0.18); color: #f87171; border: 1px solid rgba(229,72,77,0.35); }
  button.danger:hover { background: rgba(229,72,77,0.3); }
  button.sm { padding: 5px 10px; font-size: 12px; }
  table { width: 100%; border-collapse: collapse; font-size: 13px; }
  th, td { text-align: left; padding: 10px 8px; border-bottom: 1px solid var(--border); }
  th { color: var(--muted); font-weight: 500; font-size: 12px; }
  .pill {
    display: inline-block; font-size: 11px; padding: 2px 8px; border-radius: 999px; font-weight: 500;
  }
  .pill.ok { background: rgba(16,163,127,0.18); color: #34d399; }
  .pill.warn { background: rgba(245,165,36,0.18); color: #fbbf24; }
  .pill.err { background: rgba(229,72,77,0.18); color: #f87171; }
  .pill.off { background: rgba(147,160,184,0.16); color: var(--muted); }
  .toast {
    position: fixed; bottom: 20px; right: 20px; padding: 10px 16px; border-radius: 8px;
    background: #1f2937; color: #fff; border: 1px solid var(--border); font-size: 13px;
    opacity: 0; pointer-events: none; transition: opacity 0.2s; z-index: 999;
  }
  .toast.show { opacity: 1; }
  code {
    background: #0d1016; padding: 2px 6px; border-radius: 5px; font-size: 12px;
    border: 1px solid var(--border);
  }
</style>
</head>
<body>
<div class="container">
  <header>
    <h1>ChatGPT Bridge <span class="badge">Native CPA Plugin</span></h1>
    <div class="row">
      <button class="secondary" onclick="refreshAll()">Recarregar</button>
      <button class="secondary" onclick="refreshModels()">Atualizar Modelos</button>
      <button class="secondary" onclick="clearCooldowns()">Limpar Cooldowns</button>
    </div>
  </header>

  <div class="card">
    <h2>Autenticação Management API &amp; Extensão Chrome</h2>
    <p>
      Informe a <strong>Management Key</strong> do EasyCLIProxyAPI para gerenciar contas e gerar a configuração de pareamento
      da extensão Chrome (HTTP Push direto na porta do CPA, sem porta extra).
    </p>
    <div class="row" style="margin-bottom: 10px;">
      <input id="mgmtKey" type="password" placeholder="Management Key (ex: sua-chave-management)" />
      <button class="secondary" onclick="saveMgmtKey()">Salvar Chave</button>
      <button onclick="copyExtensionConfig()">Copiar configuração da extensão</button>
    </div>
    <p style="margin-bottom:0;">
      Endpoint de sync: <code id="syncUrlPreview"></code>
    </p>
  </div>

  <div class="grid">
    <div class="stat">
      <div class="stat-label">Contas Prontas / Total</div>
      <div class="stat-value" id="statAccounts">—</div>
    </div>
    <div class="stat">
      <div class="stat-label">Modelos no Catálogo</div>
      <div class="stat-value" id="statModels">—</div>
    </div>
    <div class="stat">
      <div class="stat-label">Sessões Ativas</div>
      <div class="stat-value" id="statSessions">—</div>
    </div>
    <div class="stat">
      <div class="stat-label">Fallback Anônimo</div>
      <div class="stat-value" id="statAnon">—</div>
    </div>
  </div>

  <div class="card">
    <h2 style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
      <span>Limites de Contexto &amp; Anexos</span>
      <span id="cfgModePill" class="pill off">—</span>
    </h2>
    <p>
      Ajuste os limites em tempo real (sem reiniciar o CPA) para testar contas Free ou Pagas.
      No modo <strong>Anexo (.txt)</strong>, prompts acima do limite de caracteres são enviados via
      <code>/backend-api/files</code>; se falhar, atingir cota ou estiver sem conta, o plugin faz fallback automático para truncar.
    </p>
    <div class="settings-grid">
      <div class="field">
        <label for="cfgLargeMode">Modo para prompts grandes</label>
        <select id="cfgLargeMode">
          <option value="truncate">Truncar texto (padrão — seguro p/ Free)</option>
          <option value="attachment">Enviar como anexo .txt (fallback p/ truncar)</option>
        </select>
        <span class="hint">Contas Free têm cota diária reduzida de uploads de arquivos.</span>
      </div>
      <div class="field">
        <label for="cfgMaxPrompt">Limite de prompt por turno (caracteres)</label>
        <input id="cfgMaxPrompt" type="number" min="4000" max="2000000" step="1000" value="72000" />
        <span class="hint">Padrão: 72000 (~80k é o teto seguro do corpo da mensagem).</span>
      </div>
      <div class="field">
        <label for="cfgMaxSystem">Limite de system prompt (caracteres)</label>
        <input id="cfgMaxSystem" type="number" min="1000" max="500000" step="1000" value="16000" />
        <span class="hint">Padrão: 16000 caracteres para instruções de sistema.</span>
      </div>
      <div class="field">
        <label for="cfgModelContext">Contexto anunciado nos modelos (tokens)</label>
        <input id="cfgModelContext" type="number" min="2000" max="1000000" step="1000" value="20000" />
        <span class="hint">Padrão: 20000. Refletido em <code>/v1/models</code>.</span>
      </div>
    </div>
    <div class="row">
      <button onclick="saveSettings()">Salvar Configurações</button>
      <button class="secondary" onclick="resetSettings()">Restaurar Padrões</button>
    </div>
  </div>

  <div class="card">
    <h2>Adicionar / Atualizar Token Manualmente</h2>
    <p>Cole o <code>accessToken</code> copiado pela extensão Chrome ("Copiar Token") para cadastrar ou atualizar uma conta.</p>
    <textarea id="manualToken" placeholder="Cole o accessToken JWT aqui..."></textarea>
    <div class="row" style="margin-top: 10px;">
      <input id="manualEmail" type="text" placeholder="Email (opcional — detectado do JWT)" />
      <input id="manualLabel" type="text" placeholder="Rótulo (opcional)" />
      <button onclick="submitManualToken()">Salvar Token</button>
    </div>
  </div>

  <div class="card">
    <h2>Contas Sincronizadas</h2>
    <div style="overflow-x:auto;">
      <table>
        <thead>
          <tr>
            <th>Conta</th>
            <th>Status</th>
            <th>Origem</th>
            <th>Expira em</th>
            <th>Atualizado</th>
            <th>Ações</th>
          </tr>
        </thead>
        <tbody id="accountsBody">
          <tr><td colspan="6" style="color:var(--muted);">Informe a Management Key e clique em Salvar Chave para carregar.</td></tr>
        </tbody>
      </table>
    </div>
  </div>
</div>

<div id="toast" class="toast"></div>

<script>
const STORAGE_KEY = "chatgpt_bridge_mgmt_key";
const origin = window.location.origin;
const syncUrl = origin + "/v0/management/chatgpt-bridge/extension-sync";
document.getElementById("syncUrlPreview").textContent = syncUrl;

function toast(msg) {
  const el = document.getElementById("toast");
  el.textContent = msg;
  el.classList.add("show");
  setTimeout(() => el.classList.remove("show"), 3000);
}

function getMgmtKey() {
  return (document.getElementById("mgmtKey").value || "").trim();
}

function detectInitialKey() {
  const params = new URLSearchParams(window.location.search);
  const fromQuery = params.get("mgmt_key") || params.get("key") || "";
  if (fromQuery) {
    localStorage.setItem(STORAGE_KEY, fromQuery);
    return fromQuery;
  }
  const saved = localStorage.getItem(STORAGE_KEY);
  if (saved) return saved;
  for (const k of ["cpa_management_key", "managementKey", "mgmt_key", "api_key"]) {
    const v = localStorage.getItem(k);
    if (v && v.trim()) return v.trim();
  }
  return "";
}

function saveMgmtKey() {
  const key = getMgmtKey();
  localStorage.setItem(STORAGE_KEY, key);
  toast("Chave salva localmente.");
  refreshAll();
}

async function apiFetch(path, options = {}) {
  const key = getMgmtKey();
  const headers = Object.assign({ "Content-Type": "application/json" }, options.headers || {});
  if (key) {
    headers["Authorization"] = "Bearer " + key;
    headers["X-Management-Key"] = key;
  }
  const res = await fetch(origin + "/v0/management/chatgpt-bridge" + path, Object.assign({}, options, { headers }));
  const text = await res.text();
  let data = null;
  try { data = JSON.parse(text); } catch { data = { raw: text }; }
  if (!res.ok) {
    throw new Error((data && (data.error || data.message)) || ("HTTP " + res.status));
  }
  return data;
}

async function copyExtensionConfig() {
  const key = getMgmtKey();
  if (!key) {
    toast("Informe a Management Key antes de copiar a configuração.");
    return;
  }
  const cfg = JSON.stringify({
    apiUrl: syncUrl,
    connectionToken: key
  }, null, 2);
  try {
    await navigator.clipboard.writeText(cfg);
    toast("Configuração copiada! Cole na extensão Chrome.");
  } catch {
    prompt("Copie o JSON abaixo e cole na extensão Chrome:", cfg);
  }
}

async function submitManualToken() {
  const token = (document.getElementById("manualToken").value || "").trim();
  if (!token) { toast("Cole um accessToken primeiro."); return; }
  try {
    const res = await apiFetch("/extension-sync", {
      method: "POST",
      body: JSON.stringify({
        accessToken: token,
        email: (document.getElementById("manualEmail").value || "").trim(),
        label: (document.getElementById("manualLabel").value || "").trim(),
        source: "manual"
      })
    });
    document.getElementById("manualToken").value = "";
    toast("Conta " + (res.action === "updated" ? "atualizada" : "adicionada") + ": " + (res.account && res.account.id || "ok"));
    refreshAll();
  } catch (e) {
    toast("Erro: " + e.message);
  }
}

async function toggleAccount(id, enabled) {
  try {
    await apiFetch("/accounts/toggle", {
      method: "POST",
      body: JSON.stringify({ id, enabled })
    });
    toast(enabled ? "Conta ativada." : "Conta desativada.");
    refreshAll();
  } catch (e) {
    toast("Erro: " + e.message);
  }
}

async function deleteAccount(id) {
  if (!confirm("Remover a conta " + id + "?")) return;
  try {
    await apiFetch("/accounts/delete", {
      method: "POST",
      body: JSON.stringify({ id })
    });
    toast("Conta removida.");
    refreshAll();
  } catch (e) {
    toast("Erro: " + e.message);
  }
}

async function refreshModels() {
  try {
    const res = await apiFetch("/models/refresh", { method: "POST", body: "{}" });
    toast("Catálogo atualizado: " + res.count + " modelos.");
    refreshAll();
  } catch (e) {
    toast("Erro ao atualizar modelos: " + e.message);
  }
}

async function clearCooldowns() {
  try {
    await apiFetch("/cooldowns/clear", { method: "POST", body: "{}" });
    toast("Cooldowns limpos.");
    refreshAll();
  } catch (e) {
    toast("Erro: " + e.message);
  }
}

function fmtTime(iso) {
  if (!iso) return "—";
  const d = new Date(iso);
  if (isNaN(d.getTime())) return iso;
  return d.toLocaleString("pt-BR");
}

function statusPill(acc) {
  if (!acc.enabled) return '<span class="pill off">Desativada</span>';
  if (acc.expired) return '<span class="pill err">Expirada</span>';
  if (acc.in_cooldown) return '<span class="pill warn">Cooldown</span>';
  if (acc.ready) return '<span class="pill ok">Pronta</span>';
  return '<span class="pill off">Inativa</span>';
}

function applySettingsUI(s) {
  if (!s) return;
  document.getElementById("cfgLargeMode").value = s.large_prompt_mode || "truncate";
  document.getElementById("cfgMaxPrompt").value = s.max_prompt_chars || 72000;
  document.getElementById("cfgMaxSystem").value = s.max_system_chars || 16000;
  document.getElementById("cfgModelContext").value = s.model_context_tokens || 20000;
  const pill = document.getElementById("cfgModePill");
  if (s.large_prompt_mode === "attachment") {
    pill.className = "pill warn";
    pill.textContent = "Anexo .txt";
  } else {
    pill.className = "pill ok";
    pill.textContent = "Truncar";
  }
}

async function saveSettings() {
  try {
    const res = await apiFetch("/settings", {
      method: "POST",
      body: JSON.stringify({
        large_prompt_mode: document.getElementById("cfgLargeMode").value,
        max_prompt_chars: parseInt(document.getElementById("cfgMaxPrompt").value, 10) || 72000,
        max_system_chars: parseInt(document.getElementById("cfgMaxSystem").value, 10) || 16000,
        model_context_tokens: parseInt(document.getElementById("cfgModelContext").value, 10) || 20000
      })
    });
    applySettingsUI(res.settings);
    toast("Configurações salvas e aplicadas imediatamente.");
  } catch (e) {
    toast("Erro ao salvar configurações: " + e.message);
  }
}

async function resetSettings() {
  try {
    const res = await apiFetch("/settings", {
      method: "POST",
      body: JSON.stringify({ reset: true })
    });
    applySettingsUI(res.settings);
    toast("Configurações restauradas para os padrões.");
  } catch (e) {
    toast("Erro ao restaurar padrões: " + e.message);
  }
}

async function refreshAll() {
  try {
    const st = await apiFetch("/status");
    document.getElementById("statAccounts").textContent = st.ready_accounts + " / " + st.total_accounts;
    document.getElementById("statModels").textContent = st.models_count;
    document.getElementById("statSessions").textContent = st.sessions_count;
    document.getElementById("statAnon").textContent = st.anon_fallback ? "Ativo" : "Desativado";
    if (st.settings) {
      applySettingsUI(st.settings);
    }

    const accs = await apiFetch("/accounts");
    const tbody = document.getElementById("accountsBody");
    const list = (accs && accs.accounts) || [];
    if (list.length === 0) {
      tbody.innerHTML = '<tr><td colspan="6" style="color:var(--muted);">Nenhuma conta sincronizada ainda. Abra chatgpt.com com a extensão Chrome ou cole um token acima.</td></tr>';
      return;
    }
    tbody.innerHTML = list.map(a => {
      const escId = a.id.replace(/'/g, "\\'");
      return '<tr>' +
        '<td><strong>' + a.label + '</strong><br><span style="color:var(--muted);font-size:11px;">' + (a.email || a.id) + '</span></td>' +
        '<td>' + statusPill(a) + (a.last_error ? '<br><span style="color:#f87171;font-size:11px;">' + a.last_error.slice(0, 60) + '</span>' : '') + '</td>' +
        '<td>' + (a.source || '—') + '</td>' +
        '<td>' + fmtTime(a.expires_at) + '</td>' +
        '<td>' + fmtTime(a.updated_at) + '</td>' +
        '<td><div class="row">' +
          '<button class="secondary sm" onclick="toggleAccount(\'' + escId + '\',' + (!a.enabled) + ')">' + (a.enabled ? 'Pausar' : 'Ativar') + '</button>' +
          '<button class="danger sm" onclick="deleteAccount(\'' + escId + '\')">Remover</button>' +
        '</div></td>' +
      '</tr>';
    }).join("");
  } catch (e) {
    document.getElementById("accountsBody").innerHTML =
      '<tr><td colspan="6" style="color:#f87171;">Não foi possível carregar (' + e.message + '). Verifique a Management Key.</td></tr>';
  }
}

document.getElementById("mgmtKey").value = detectInitialKey();
if (getMgmtKey()) {
  refreshAll();
}
</script>
</body>
</html>
`