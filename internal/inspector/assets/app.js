// Greenroom inspector. htmx does navigation; this file adds what htmx does
// not: live updates from the event stream (UI-04) and marking the exchange
// being viewed. No framework, no build step.
(() => {
  "use strict";

  const live = () => document.getElementById("live");
  const setLive = (text) => {
    const el = live();
    if (el) el.textContent = text;
  };

  // Mark the timeline entry for the exchange in the detail pane.
  function markCurrent() {
    const detail = document.querySelector("[data-exchange-detail]");
    const id = detail ? detail.dataset.exchangeDetail : "";
    for (const a of document.querySelectorAll("#timeline a[data-id]")) {
      if (a.dataset.id === id) a.setAttribute("aria-current", "true");
      else a.removeAttribute("aria-current");
    }
  }
  document.addEventListener("DOMContentLoaded", markCurrent);
  document.addEventListener("htmx:afterSettle", markCurrent);

  if (!window.EventSource) return;
  const events = new EventSource("/api/events");
  events.addEventListener("open", () => setLive("Live"));
  events.addEventListener("error", () => setLive("Reconnecting…"));
  events.addEventListener("exchange", (ev) => {
    let id = "";
    try {
      id = JSON.parse(ev.data).id;
    } catch {
      return;
    }
    // The timeline listens for this event and refetches itself.
    document.body.dispatchEvent(new CustomEvent("gr:exchange", { detail: { id } }));
    // Refresh the detail pane if it shows this exchange.
    const detail = document.querySelector("[data-exchange-detail]");
    if (detail && detail.dataset.exchangeDetail === id && window.htmx) {
      window.htmx.ajax("GET", "/exchanges/" + encodeURIComponent(id), {
        target: "#detail",
        swap: "innerHTML",
      });
    }
  });
})();
