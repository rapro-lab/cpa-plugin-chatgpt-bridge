(() => {
  const SESSION_POLL_INTERVAL_MS = 15000;
  let lastSentToken = null;
  let lastSentEmail = null;

  function extractFromBootstrap() {
    try {
      const el = document.querySelector("#client-bootstrap");
      if (!el || !el.textContent) return null;
      const data = JSON.parse(el.textContent);
      const token = data?.session?.accessToken || data?.accessToken || null;
      const email = data?.session?.user?.email || data?.user?.email || null;
      if (token && typeof token === "string") {
        return { accessToken: token, email };
      }
    } catch {
      // ignore parse errors
    }
    return null;
  }

  async function extractFromSessionAPI() {
    try {
      const res = await fetch("/api/auth/session", {
        credentials: "include",
        cache: "no-store",
      });
      if (!res.ok) return null;
      const data = await res.json();
      const token = data?.accessToken || null;
      const email = data?.user?.email || null;
      if (token && typeof token === "string") {
        return { accessToken: token, email };
      }
    } catch {
      // ignore network errors
    }
    return null;
  }

  async function captureAndReport(force = false) {
    let found = extractFromBootstrap();
    if (!found) {
      found = await extractFromSessionAPI();
    }
    if (!found || !found.accessToken) return;

    if (!force && found.accessToken === lastSentToken && found.email === lastSentEmail) {
      return;
    }

    lastSentToken = found.accessToken;
    lastSentEmail = found.email || null;

    try {
      chrome.runtime.sendMessage({
        type: "TOKEN_CAPTURED",
        accessToken: found.accessToken,
        email: found.email || "",
        capturedAt: Date.now(),
      });
    } catch {
      // extension context may be reloading
    }
  }

  captureAndReport(true);
  window.addEventListener("pageshow", () => captureAndReport(false));
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") {
      captureAndReport(false);
    }
  });
  setInterval(() => captureAndReport(false), SESSION_POLL_INTERVAL_MS);

  chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
    if (msg?.type === "REQUEST_TOKEN_REFRESH") {
      captureAndReport(true).then(() => sendResponse({ ok: true }));
      return true;
    }
    return false;
  });
})();