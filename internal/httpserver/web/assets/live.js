// Greenroom inspector: show new and updated exchanges without a reload (UI-04).
// The server sends an event per change; the page then fetches itself and
// swaps in the new exchange list, keeping the entries you opened open.
(() => {
  "use strict";
  const list = document.getElementById("exchanges");
  if (!list || !window.EventSource) return;
  const status = document.getElementById("live");
  let timer = 0;

  async function refresh() {
    timer = 0;
    const res = await fetch("/", { headers: { Accept: "text/html" } });
    if (!res.ok) return;
    const fresh = new DOMParser()
      .parseFromString(await res.text(), "text/html")
      .getElementById("exchanges");
    if (!fresh) return;
    const open = new Set(
      [...list.querySelectorAll("details.exchange[open]")].map((d) => d.dataset.id),
    );
    for (const d of fresh.querySelectorAll("details.exchange")) {
      if (open.has(d.dataset.id)) d.open = true;
    }
    list.replaceChildren(...fresh.childNodes);
  }

  const events = new EventSource("/api/events");
  events.addEventListener("exchange", () => {
    if (!timer) timer = setTimeout(refresh, 50); // one fetch for a burst of steps
  });
  events.addEventListener("open", () => {
    if (status) status.textContent = "Updates live.";
  });
  events.addEventListener("error", () => {
    if (status) status.textContent = "Live updates paused; retrying.";
  });
})();
