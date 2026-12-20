let currentState = null;

function setFeedback(text, kind = "") {
  const el = document.getElementById("feedback");
  el.textContent = text || "";
  el.className = "msg" + (kind ? " " + kind : "");
}

function render(state) {
  currentState = state;
  const pill = document.getElementById("syncPill");
  const tokenInfo = document.getElementById("tokenInfo");
  const copyBtn = document.getElementById("copyTokenBtn");
  const syncBtn = document.getElementById("syncNowBtn");
  const pairStatus = document.getElementById("pairStatus");
  const configInput = document.getElementById("configInput");

  const hasToken = Boolean(state.accessToken);
  const hasConfig = Boolean(state.config && state.config.apiUrl && state.config.connectionToken);

  copyBtn.disabled = !hasToken;
  syncBtn.disabled = !hasToken || !hasConfig;

  if (hasToken) {
    const emailLabel = state.email ? state.email + " • " : "";
    const preview = state.accessToken.slice(0, 14) + "…" + state.accessToken.slice(-8);
    tokenInfo.textContent = emailLabel + preview;
  } else {
    tokenInfo.textContent = "Nenhum token capturado ainda. Abra chatgpt.com logado.";
  }

  if (!hasConfig) {
    pill.textContent = "Não pareado";
    pill.className = "pill warn";
    pairStatus.textContent = 'Cole o JSON copiado do painel ChatGPT Bridge ("Copiar configuração da extensão"):';
  } else {
    configInput.value = JSON.stringify(state.config, null, 2);
    if (state.lastSyncStatus === "synced") {
      pill.textContent = "Sincronizado";
      pill.className = "pill ok";
      const when = state.lastSyncAt ? new Date(state.lastSyncAt).toLocaleTimeString("pt-BR") : "";
      pairStatus.textContent = "Conectado a " + state.config.apiUrl + (when ? " (último sync: " + when + ")" : "");
    } else if (state.lastSyncStatus === "error") {
      pill.textContent = "Erro";
      pill.className = "pill err";
      pairStatus.textContent = "Erro de sync: " + (state.lastSyncError || "verifique o CPA");
    } else {
      pill.textContent = "Pareado";
      pill.className = "pill warn";
      pairStatus.textContent = "Conectado a " + state.config.apiUrl;
    }
  }
}

function loadStatus() {
  chrome.runtime.sendMessage({ type: "GET_STATUS" }, (res) => {
    if (res && res.ok && res.state) {
      render(res.state);
    }
  });
}

document.getElementById("copyTokenBtn").addEventListener("click", async () => {
  if (!currentState?.accessToken) return;
  try {
    await navigator.clipboard.writeText(currentState.accessToken);
    setFeedback("Token copiado para a área de transferência!", "ok");
  } catch (err) {
    setFeedback("Falha ao copiar token: " + err.message, "err");
  }
});

document.getElementById("syncNowBtn").addEventListener("click", () => {
  setFeedback("Sincronizando...");
  chrome.runtime.sendMessage({ type: "SYNC_NOW" }, (res) => {
    if (res && res.ok) {
      setFeedback("Token sincronizado com o EasyCLIProxyAPI!", "ok");
    } else {
      setFeedback("Erro: " + (res?.error || "falha no sync"), "err");
    }
    loadStatus();
  });
});

document.getElementById("saveConfigBtn").addEventListener("click", () => {
  const raw = (document.getElementById("configInput").value || "").trim();
  if (!raw) {
    setFeedback("Cole o JSON de configuração primeiro.", "err");
    return;
  }
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch {
    setFeedback("JSON inválido. Copie novamente do painel ChatGPT Bridge.", "err");
    return;
  }
  chrome.runtime.sendMessage({
    type: "SAVE_CONFIG",
    apiUrl: parsed.apiUrl,
    connectionToken: parsed.connectionToken,
  }, (res) => {
    if (res && res.ok) {
      if (res.sync && res.sync.ok) {
        setFeedback("Pareado e sincronizado com sucesso!", "ok");
      } else {
        setFeedback("Pareado! " + (res.sync?.error || "Abra chatgpt.com para sincronizar."), "ok");
      }
      loadStatus();
    } else {
      setFeedback("Erro: " + (res?.error || "configuração inválida"), "err");
    }
  });
});

document.getElementById("clearConfigBtn").addEventListener("click", () => {
  chrome.runtime.sendMessage({ type: "CLEAR_CONFIG" }, () => {
    document.getElementById("configInput").value = "";
    setFeedback("Configuração removida.", "ok");
    loadStatus();
  });
});

loadStatus();