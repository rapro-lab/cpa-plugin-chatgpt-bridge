const STORAGE_KEYS = {
  CONFIG: "cpa_bridge_config",
  TOKEN: "cpa_bridge_token",
  EMAIL: "cpa_bridge_email",
  CAPTURED_AT: "cpa_bridge_captured_at",
  LAST_SYNC_AT: "cpa_bridge_last_sync_at",
  LAST_SYNC_STATUS: "cpa_bridge_last_sync_status",
  LAST_SYNC_ERROR: "cpa_bridge_last_sync_error",
  LAST_PUSHED_TOKEN: "cpa_bridge_last_pushed_token",
};

const ALARM_NAME = "chatgpt-bridge-periodic-sync";

chrome.runtime.onInstalled.addListener(() => {
  chrome.alarms.create(ALARM_NAME, { periodInMinutes: 5 });
});

chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name === ALARM_NAME) {
    syncCurrentToken(false);
  }
});

async function getState() {
  const data = await chrome.storage.local.get(Object.values(STORAGE_KEYS));
  return {
    config: data[STORAGE_KEYS.CONFIG] || null,
    accessToken: data[STORAGE_KEYS.TOKEN] || "",
    email: data[STORAGE_KEYS.EMAIL] || "",
    capturedAt: data[STORAGE_KEYS.CAPTURED_AT] || 0,
    lastSyncAt: data[STORAGE_KEYS.LAST_SYNC_AT] || 0,
    lastSyncStatus: data[STORAGE_KEYS.LAST_SYNC_STATUS] || "idle",
    lastSyncError: data[STORAGE_KEYS.LAST_SYNC_ERROR] || "",
    lastPushedToken: data[STORAGE_KEYS.LAST_PUSHED_TOKEN] || "",
  };
}

function updateBadge(status) {
  if (status === "synced") {
    chrome.action.setBadgeText({ text: "OK" });
    chrome.action.setBadgeBackgroundColor({ color: "#10a37f" });
  } else if (status === "error") {
    chrome.action.setBadgeText({ text: "!" });
    chrome.action.setBadgeBackgroundColor({ color: "#e5484d" });
  } else {
    chrome.action.setBadgeText({ text: "" });
  }
}

async function syncCurrentToken(force = false) {
  const state = await getState();
  if (!state.accessToken) {
    return { ok: false, error: "Nenhum token capturado ainda. Abra chatgpt.com logado." };
  }
  if (!state.config || !state.config.apiUrl || !state.config.connectionToken) {
    return { ok: false, error: "Extensão não pareada. Cole a configuração do painel ChatGPT Bridge." };
  }
  if (!force && state.accessToken === state.lastPushedToken && state.lastSyncStatus === "synced") {
    return { ok: true, skipped: true, status: "synced" };
  }

  try {
    const res = await fetch(state.config.apiUrl, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "Authorization": "Bearer " + state.config.connectionToken,
        "X-Management-Key": state.config.connectionToken,
      },
      body: JSON.stringify({
        accessToken: state.accessToken,
        email: state.email || "",
        source: "extension-http",
      }),
    });

    const text = await res.text();
    let payload = null;
    try { payload = JSON.parse(text); } catch { payload = null; }

    if (!res.ok) {
      const errMsg = (payload && (payload.error || payload.message)) || ("HTTP " + res.status);
      await chrome.storage.local.set({
        [STORAGE_KEYS.LAST_SYNC_STATUS]: "error",
        [STORAGE_KEYS.LAST_SYNC_ERROR]: errMsg,
      });
      updateBadge("error");
      return { ok: false, error: errMsg };
    }

    await chrome.storage.local.set({
      [STORAGE_KEYS.LAST_SYNC_AT]: Date.now(),
      [STORAGE_KEYS.LAST_SYNC_STATUS]: "synced",
      [STORAGE_KEYS.LAST_SYNC_ERROR]: "",
      [STORAGE_KEYS.LAST_PUSHED_TOKEN]: state.accessToken,
    });
    updateBadge("synced");
    return { ok: true, action: payload?.action || "updated", account: payload?.account || null };
  } catch (err) {
    const errMsg = err?.message || "Falha ao conectar ao EasyCLIProxyAPI";
    await chrome.storage.local.set({
      [STORAGE_KEYS.LAST_SYNC_STATUS]: "error",
      [STORAGE_KEYS.LAST_SYNC_ERROR]: errMsg,
    });
    updateBadge("error");
    return { ok: false, error: errMsg };
  }
}

chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
  if (!msg || !msg.type) return false;

  if (msg.type === "TOKEN_CAPTURED") {
    (async () => {
      const prev = await getState();
      const changed = msg.accessToken && msg.accessToken !== prev.accessToken;
      await chrome.storage.local.set({
        [STORAGE_KEYS.TOKEN]: msg.accessToken || "",
        [STORAGE_KEYS.EMAIL]: msg.email || prev.email || "",
        [STORAGE_KEYS.CAPTURED_AT]: msg.capturedAt || Date.now(),
      });
      if (changed || prev.lastSyncStatus !== "synced") {
        await syncCurrentToken(false);
      }
      sendResponse({ ok: true });
    })();
    return true;
  }

  if (msg.type === "GET_STATUS") {
    getState().then((state) => sendResponse({ ok: true, state }));
    return true;
  }

  if (msg.type === "SAVE_CONFIG") {
    (async () => {
      const apiUrl = String(msg.apiUrl || "").trim();
      const connectionToken = String(msg.connectionToken || "").trim();
      if (!apiUrl || !connectionToken) {
        sendResponse({ ok: false, error: "apiUrl e connectionToken são obrigatórios." });
        return;
      }
      await chrome.storage.local.set({
        [STORAGE_KEYS.CONFIG]: { apiUrl, connectionToken },
      });
      const syncRes = await syncCurrentToken(true);
      sendResponse({ ok: true, sync: syncRes });
    })();
    return true;
  }

  if (msg.type === "CLEAR_CONFIG") {
    chrome.storage.local.remove([
      STORAGE_KEYS.CONFIG,
      STORAGE_KEYS.LAST_SYNC_STATUS,
      STORAGE_KEYS.LAST_SYNC_ERROR,
      STORAGE_KEYS.LAST_PUSHED_TOKEN,
    ]).then(() => {
      updateBadge("idle");
      sendResponse({ ok: true });
    });
    return true;
  }

  if (msg.type === "SYNC_NOW") {
    syncCurrentToken(true).then((res) => sendResponse(res));
    return true;
  }

  return false;
});