(() => {
  const byId = (id) => document.getElementById(id);

  const WINDOW_STORAGE_KEY = "hermi-sensor-window";
  const VALID_WINDOWS = new Set(["24h", "7d", "30d"]);
  let selectedWindow = "";
  try {
    const stored = localStorage.getItem(WINDOW_STORAGE_KEY);
    if (stored && VALID_WINDOWS.has(stored)) selectedWindow = stored;
  } catch (_) {}

  const HW_WINDOW_STORAGE_KEY = "hermi-hardware-window";
  const VALID_HW_WINDOWS = new Set(["1h", "6h", "24h"]);
  let selectedHWWindow = "";
  try {
    const stored = localStorage.getItem(HW_WINDOW_STORAGE_KEY);
    if (stored && VALID_HW_WINDOWS.has(stored)) selectedHWWindow = stored;
  } catch (_) {}

  const sectionHashes = {};
  for (const sec of document.querySelectorAll("[data-widget-section]")) {
    const key = sec.dataset.widgetSection;
    if (key && sec.dataset.sectionHash) {
      sectionHashes[key] = sec.dataset.sectionHash;
    }
  }

  function hydrateMVGCountdowns() {
    const nowMs = Date.now();
    for (const td of document.querySelectorAll(".mvg-time-col[data-dep-ms]")) {
      const ms = Number(td.dataset.depMs);
      if (!Number.isFinite(ms) || ms <= 0) continue;
      const diffMin = Math.round((ms - nowMs) / 60000);
      let badge = td.querySelector(".mvg-in");
      if (diffMin >= -1 && diffMin <= 180) {
        const text = diffMin <= 0 ? "now" : `in ${diffMin}m`;
        if (!badge) {
          badge = document.createElement("span");
          badge.className = "mvg-in";
          td.appendChild(badge);
        }
        badge.textContent = text;
      } else if (badge) {
        badge.remove();
      }
    }
  }

  function rotationClass(rot) {
    return (rot === 90 || rot === 180 || rot === 270) ? `rot-${rot}` : "";
  }

  // Delegated TRMNL lightbox handler survives section HTML swaps.
  const trmnlSection = byId("trmnl-section");
  const lightbox = byId("screen-lightbox");
  const lightboxImg = byId("lightbox-img");
  const lightboxTitle = byId("lightbox-title");
  const lightboxSub = byId("lightbox-sub");
  const lightboxRaw = byId("lightbox-raw");
  const lightboxClose = byId("lightbox-close");

  if (trmnlSection && lightbox && typeof lightbox.showModal === "function") {
    trmnlSection.addEventListener("click", (ev) => {
      if (ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
      const link = ev.target.closest('a[data-lightbox-trigger="1"]');
      if (!link) return;
      ev.preventDefault();
      const url = link.href;
      lightboxTitle.textContent = link.dataset.name || "TRMNL Screen";
      const parts = [];
      if (link.dataset.plugin) parts.push(link.dataset.plugin);
      if (link.dataset.model) parts.push(link.dataset.model);
      lightboxSub.textContent = parts.join(" · ");
      lightboxRaw.href = url;
      lightboxImg.src = url;
      lightboxImg.alt = `${link.dataset.name || "TRMNL"} screen`;
      lightboxImg.className = rotationClass(Number(link.dataset.rot) || 0);
      lightbox.showModal();
    });
  }
  if (lightboxClose && lightbox) {
    lightboxClose.addEventListener("click", () => lightbox.close());
  }
  if (lightbox) {
    lightbox.addEventListener("click", (ev) => {
      if (ev.target === lightbox) lightbox.close();
    });
  }

  // Delegated sensor trend window switcher survives section HTML swaps.
  const sensorsSection = byId("sensors-section");
  if (sensorsSection) {
    sensorsSection.addEventListener("click", (ev) => {
      const btn = ev.target.closest(".window-tab");
      if (!btn) return;
      const win = btn.dataset.window;
      if (!VALID_WINDOWS.has(win)) return;
      selectedWindow = win;
      try { localStorage.setItem(WINDOW_STORAGE_KEY, win); } catch (_) {}
      delete sectionHashes.sensors;
      refresh();
    });
  }

  // Delegated hardware trend window switcher survives section HTML swaps.
  const hardwareSection = byId("hardware-section");
  if (hardwareSection) {
    hardwareSection.addEventListener("click", (ev) => {
      const btn = ev.target.closest(".window-tab[data-hw-window]");
      if (!btn) return;
      const win = btn.dataset.hwWindow;
      if (!VALID_HW_WINDOWS.has(win)) return;
      selectedHWWindow = win;
      try { localStorage.setItem(HW_WINDOW_STORAGE_KEY, win); } catch (_) {}
      delete sectionHashes.hardware;
      refresh();
    });
  }

  let refreshInFlight = false;
  async function refresh() {
    if (refreshInFlight) return;
    refreshInFlight = true;
    try {
      const params = new URLSearchParams();
      if (selectedWindow) params.set("window", selectedWindow);
      if (selectedHWWindow) params.set("hw_window", selectedHWWindow);
      const hashPairs = Object.entries(sectionHashes)
        .filter(([k, v]) => k && v)
        .map(([k, v]) => `${k}:${v}`);
      if (hashPairs.length > 0) params.set("hashes", hashPairs.join(","));

      const res = await fetch(`/api/widgets?${params.toString()}`, { cache: "no-store" });
      if (!res.ok) return;
      const d = await res.json();

      if (d.collected_at) {
        const dt = new Date(d.collected_at);
        if (!Number.isNaN(dt.getTime())) {
          byId("updated-at").textContent = dt.toLocaleTimeString([], { hour12: false });
        }
      }
      if (d.host) byId("host-name").textContent = d.host;
      byId("gen-badge").textContent = d.generation ? `gen #${d.generation}` : "NixOS";
      byId("reboot-badge").hidden = !d.reboot_pending;

      let localUpdated = false;
      if (Array.isArray(d.sections)) {
        for (const frag of d.sections) {
          const el = document.querySelector(`[data-widget-section="${CSS.escape(frag.id)}"]`);
          if (!el) continue;
          el.hidden = !frag.visible;
          sectionHashes[frag.id] = frag.hash;
          el.dataset.sectionHash = frag.hash;
          if (!frag.unchanged && typeof frag.html === "string") {
            el.innerHTML = frag.html;
            if (frag.id === "local") localUpdated = true;
          }
        }
      }
      if (localUpdated) hydrateMVGCountdowns();
    } catch (_) {
      // Keep last rendered sections on transient network errors.
    } finally {
      refreshInFlight = false;
    }
  }

  hydrateMVGCountdowns();
  if (selectedWindow || selectedHWWindow) {
    if (selectedWindow) delete sectionHashes.sensors;
    if (selectedHWWindow) delete sectionHashes.hardware;
    refresh();
  }
  setInterval(refresh, 5000);
  setInterval(hydrateMVGCountdowns, 30000);
})();
