// Greenroom inspector. htmx does navigation; this file adds what htmx does
// not: live updates from the event stream (UI-04), marking the exchange
// being viewed, and the keyboard (UI-05): j and k move through the
// timeline, Enter opens, / searches, f shows failures only, g and a
// section's letter switch section, ? lists the shortcuts, and Ctrl+K or
// Cmd+K opens a command palette. No framework, no build step. Text from
// exchanges is only ever set as textContent, never as markup.
(() => {
  "use strict";

  // Controls that need this script, such as the copy buttons, show only
  // when it runs (app.css), including in content htmx swaps in later.
  document.documentElement.classList.add("js");

  const $ = (selector) => document.querySelector(selector);
  const $$ = (selector) => Array.from(document.querySelectorAll(selector));
  const apple = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
  const isTyping = (el) =>
    !!el && (el.isContentEditable || (el.matches && el.matches("input, textarea, select")));

  // ---- Marking the exchange in the detail pane ----

  function markCurrent() {
    const detail = $("[data-exchange-detail]");
    const id = detail ? detail.dataset.exchangeDetail : "";
    for (const a of $$("#timeline a[data-id]")) {
      if (a.dataset.id === id) a.setAttribute("aria-current", "true");
      else a.removeAttribute("aria-current");
    }
  }

  // ---- The timeline's filter: search words and failures only ----
  // Greenroom filters on the server, across the whole log: the timeline
  // sends the two inputs with every fetch (hx-include), so a live refresh
  // keeps the filter. Changing it asks the timeline to fetch again.

  function refetchTimeline() {
    const timeline = $("#timeline");
    if (timeline && window.htmx) window.htmx.trigger(timeline, "gr:filter");
  }

  // Values are mirrored into attributes, so that the page htmx keeps for
  // the back button shows the filter its timeline was fetched with.
  function setValue(input, value) {
    input.value = value;
    input.setAttribute("value", value);
  }

  const failuresOnly = () => {
    const input = $("#timeline-failures");
    return !!input && input.value === "1";
  };

  function toggleFailures() {
    const input = $("#timeline-failures");
    if (!input) return;
    const on = !failuresOnly();
    setValue(input, on ? "1" : "");
    const toggle = $("#failures-only");
    if (toggle) toggle.setAttribute("aria-pressed", String(on));
    refetchTimeline();
  }

  function focusSearch() {
    const search = $("#timeline-search");
    if (search) {
      search.focus();
      search.select();
    }
  }

  // ---- Moving through the timeline: j, k, Enter ----

  const visibleLinks = () => $$("#timeline a[data-id]");

  function focusLink(a) {
    a.focus({ preventScroll: true });
    a.scrollIntoView({ block: "nearest" });
  }

  // move goes step entries down the timeline (up when negative), from the
  // focused entry, else the one in the detail pane, else the top.
  function move(step) {
    const links = visibleLinks();
    if (links.length === 0) return;
    let i = links.indexOf(document.activeElement);
    if (i === -1) i = links.findIndex((a) => a.hasAttribute("aria-current"));
    focusLink(i === -1 ? links[0] : links[Math.max(0, Math.min(links.length - 1, i + step))]);
  }

  // The timeline replaces itself on every change. Keep the focused entry
  // focused across the swap.
  let keepFocus = "";
  document.addEventListener("htmx:beforeSwap", (ev) => {
    const target = ev.detail.target;
    if (target && target.id === "timeline") {
      const a = document.activeElement;
      keepFocus = a && target.contains(a) && a.dataset.id ? a.dataset.id : "";
    }
  });
  document.addEventListener("htmx:afterSwap", () => {
    if (keepFocus) {
      const a = $$("#timeline a[data-id]").find((el) => el.dataset.id === keepFocus);
      keepFocus = "";
      if (a) a.focus({ preventScroll: true });
    }
  });

  // ---- Going places: sections, and any inspector URL ----

  // After the keyboard switches the detail pane, focus moves into it, so a
  // screen reader announces the new content and j and k still work.
  let focusDetail = false;

  function go(link) {
    focusDetail = true;
    link.click();
  }

  // goTo navigates to any inspector URL the way a link in the page would:
  // htmx swaps the detail pane and pushes the URL.
  let goLink = null;
  function goTo(href) {
    // Only this inspector's own pages: the palette's links come from the
    // scenario, which must not be able to point the page anywhere else.
    let url;
    try {
      url = new URL(href, window.location.origin);
    } catch {
      return;
    }
    if (url.origin !== window.location.origin) {
      return;
    }
    href = url.pathname + url.search + url.hash;
    if (!window.htmx) {
      window.location.assign(href);
      return;
    }
    if (!goLink) {
      goLink = document.createElement("a");
      goLink.hidden = true;
      goLink.setAttribute("hx-target", "#detail");
      goLink.setAttribute("hx-push-url", "true");
      document.body.append(goLink);
    }
    goLink.setAttribute("href", href);
    goLink.setAttribute("hx-get", href);
    window.htmx.process(goLink);
    go(goLink);
  }

  document.addEventListener("htmx:afterSettle", (ev) => {
    markCurrent();
    if (focusDetail && ev.target && ev.target.id === "detail") {
      focusDetail = false;
      ev.target.focus({ preventScroll: true });
    }
  });
  document.addEventListener("htmx:historyRestore", markCurrent);

  // ---- Dialogs: the shortcuts and the command palette ----

  function openDialog(id) {
    const dialog = document.getElementById(id);
    if (dialog && !dialog.open) dialog.showModal();
  }

  let commands = [];
  let matches = [];
  let active = 0;
  const maxMatches = 12;

  function serverItems() {
    const data = $("#palette-data");
    if (!data) return [];
    try {
      return JSON.parse(data.textContent) || [];
    } catch {
      return [];
    }
  }

  // allCommands lists what the palette offers now: the sections, its own
  // actions, the places the page lists, and the exchanges in the timeline.
  function allCommands() {
    const out = [];
    for (const a of $$("#nav a[data-key]")) {
      out.push({ label: a.textContent.trim(), group: "Section", hint: "g " + a.dataset.key, run: () => go(a) });
    }
    out.push({ label: "Search every exchange", group: "Action", hint: "/", run: focusSearch });
    out.push({
      label: failuresOnly() ? "Show every exchange" : "Show failures only",
      group: "Action",
      hint: "f",
      run: toggleFailures,
    });
    out.push({ label: "Keyboard shortcuts", group: "Action", hint: "?", run: () => openDialog("shortcuts") });
    for (const item of serverItems()) {
      out.push({ label: item.label, group: item.group, hint: "", run: () => goTo(item.href) });
    }
    for (const a of $$("#timeline a[data-id]")) {
      const title = a.querySelector(".title");
      const when = a.querySelector(".when");
      const li = a.closest("li");
      const result = li && li.dataset.result === "ok" ? "passed" : "failed";
      out.push({
        label: title ? title.textContent.trim() : a.dataset.id,
        group: "Exchange",
        hint: (when ? when.textContent.trim() + " · " : "") + result,
        run: () => go(a),
      });
    }
    return out;
  }

  // score ranks a command for the typed words: lower is better, -1 is no
  // match. Every word must appear; one at the start of the label, or of a
  // word in it, ranks above one inside a word.
  function score(command, words) {
    const text = (command.label + " " + command.group).toLowerCase();
    let total = 0;
    for (const w of words) {
      const at = text.indexOf(w);
      if (at === -1) return -1;
      total += at === 0 ? 0 : /[\s:·(/-]/.test(text[at - 1]) ? 1 : 2;
    }
    return total;
  }

  function renderPalette() {
    const input = $("#palette-input");
    const list = $("#palette-list");
    const none = $("#palette-none");
    const words = input.value.toLowerCase().split(/\s+/).filter(Boolean);
    matches = commands
      .map((command, i) => ({ command, i, s: score(command, words) }))
      .filter((m) => m.s >= 0)
      .sort((a, b) => a.s - b.s || a.i - b.i)
      .slice(0, maxMatches)
      .map((m) => m.command);
    active = 0;
    list.replaceChildren(
      ...matches.map((command, i) => {
        const li = document.createElement("li");
        li.id = "palette-option-" + i;
        li.setAttribute("role", "option");
        li.dataset.index = String(i);
        const label = document.createElement("span");
        label.textContent = command.label;
        const hint = document.createElement("span");
        hint.className = "hint";
        hint.textContent = command.hint ? command.group + " · " + command.hint : command.group;
        li.append(label, hint);
        return li;
      }),
    );
    list.hidden = matches.length === 0;
    none.hidden = matches.length > 0;
    highlight();
  }

  function highlight() {
    const input = $("#palette-input");
    const options = $$("#palette-list [role=option]");
    options.forEach((li, i) => li.setAttribute("aria-selected", String(i === active)));
    if (options[active]) {
      input.setAttribute("aria-activedescendant", options[active].id);
      options[active].scrollIntoView({ block: "nearest" });
    } else {
      input.removeAttribute("aria-activedescendant");
    }
  }

  function openPalette() {
    const dialog = $("#palette");
    if (!dialog) return;
    const other = $("dialog[open]");
    if (other && other !== dialog) other.close();
    commands = allCommands();
    const input = $("#palette-input");
    input.value = "";
    renderPalette();
    if (!dialog.open) dialog.showModal();
    input.focus();
  }

  function runMatch(i) {
    const command = matches[i];
    if (!command) return;
    $("#palette").close();
    command.run();
  }

  function paletteKeys(ev) {
    if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
      ev.preventDefault();
      if (matches.length > 0) {
        active = (active + (ev.key === "ArrowDown" ? 1 : -1) + matches.length) % matches.length;
        highlight();
      }
    } else if (ev.key === "Enter") {
      ev.preventDefault();
      runMatch(active);
    }
  }

  function searchKeys(ev) {
    if (ev.key === "Escape") {
      ev.preventDefault();
      if (ev.target.value !== "") {
        setValue(ev.target, "");
        refetchTimeline();
      }
      ev.target.blur();
    } else if (ev.key === "Enter" || ev.key === "ArrowDown") {
      ev.preventDefault();
      const first = visibleLinks()[0];
      if (first) focusLink(first);
    }
  }

  // ---- The keyboard ----

  const sequenceWindow = 1500; // ms to type the letter after g
  let gAt = 0;

  document.addEventListener("keydown", (ev) => {
    if (ev.defaultPrevented || ev.isComposing) return;
    // Ctrl+K or Cmd+K opens the palette from anywhere, a text box included,
    // and closes it again.
    if ((ev.ctrlKey || ev.metaKey) && !ev.altKey && !ev.shiftKey && ev.key.toLowerCase() === "k") {
      ev.preventDefault();
      const palette = $("#palette");
      if (palette && palette.open) palette.close();
      else openPalette();
      return;
    }
    if (ev.ctrlKey || ev.metaKey || ev.altKey) return;
    const target = ev.target;
    if (target && target.id === "palette-input") {
      paletteKeys(ev);
      return;
    }
    if ($("dialog[open]")) return; // a dialog handles its own keys; Esc closes it
    if (target && target.id === "timeline-search") {
      searchKeys(ev);
      return;
    }
    if (isTyping(target)) return;

    if (gAt && Date.now() - gAt < sequenceWindow) {
      gAt = 0;
      const link = $$("#nav a[data-key]").find((a) => a.dataset.key === ev.key);
      if (link) {
        ev.preventDefault();
        go(link);
      }
      return;
    }
    gAt = 0;
    switch (ev.key) {
      case "j":
        ev.preventDefault();
        move(1);
        break;
      case "k":
        ev.preventDefault();
        move(-1);
        break;
      case "/":
        ev.preventDefault();
        focusSearch();
        break;
      case "f":
        ev.preventDefault();
        toggleFailures();
        break;
      case "g":
        ev.preventDefault();
        gAt = Date.now();
        break;
      case "?":
        ev.preventDefault();
        openDialog("shortcuts");
        break;
    }
  });

  document.addEventListener("input", (ev) => {
    if (ev.target.id === "timeline-search") {
      ev.target.setAttribute("value", ev.target.value);
      refetchTimeline();
    } else if (ev.target.id === "palette-input") {
      renderPalette();
    }
  });

  // ---- Copy as curl, copy a token (UI-07) ----
  // The text sits in the button's data-copy attribute. It goes to the
  // clipboard as text and is never parsed or inserted into the page.

  const announce = (text) => {
    const el = $("#announce");
    if (el) el.textContent = text;
  };

  // copyByCommand is the fallback where the Clipboard API is not offered,
  // such as Greenroom reached with --allow-host over plain HTTP, which is
  // not a secure context.
  function copyByCommand(text) {
    const area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.select();
    let ok = false;
    try {
      ok = document.execCommand("copy");
    } catch {
      ok = false;
    }
    area.remove();
    return ok;
  }

  async function copy(button) {
    const label = button.dataset.label || button.textContent;
    button.dataset.label = label;
    let ok = false;
    if (navigator.clipboard && window.isSecureContext) {
      try {
        await navigator.clipboard.writeText(button.dataset.copy);
        ok = true;
      } catch {
        ok = false;
      }
    }
    if (!ok) ok = copyByCommand(button.dataset.copy);
    button.textContent = ok ? "Copied" : "Could not copy";
    announce(ok ? label.replace(/^Copy/, "Copied") + "." : "The browser did not allow copying here.");
    setTimeout(() => {
      button.textContent = label;
    }, 1500);
  }

  document.addEventListener("click", (ev) => {
    const el = ev.target instanceof Element ? ev.target : null;
    if (!el) return;
    const copyButton = el.closest("button[data-copy]");
    if (copyButton) {
      copy(copyButton);
      return;
    }
    const opener = el.closest("[data-dialog]");
    if (opener) {
      if (opener.dataset.dialog === "palette") openPalette();
      else openDialog(opener.dataset.dialog);
      return;
    }
    if (el.closest("#failures-only")) {
      toggleFailures();
      return;
    }
    const option = el.closest("#palette-list [role=option]");
    if (option) {
      runMatch(Number(option.dataset.index));
      return;
    }
    // A click on a dialog's backdrop closes it.
    if (el instanceof HTMLDialogElement) {
      const r = el.getBoundingClientRect();
      if (ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom) el.close();
    }
  });

  // The controls above work only with this script, so they start hidden.
  for (const el of $$("[data-dialog], #failures-only, .timeline-search")) el.hidden = false;
  if (apple) for (const kbd of $$("kbd[data-mod]")) kbd.textContent = "⌘";
  markCurrent();

  // ---- Live updates (UI-04) ----

  const setLive = (text) => {
    const el = $("#live");
    if (el) el.textContent = text;
  };
  // A launch changes its exchange several times in a few milliseconds. The
  // views refresh at most every 150 ms, and always once after the last
  // change: a throttle that dropped events inside its window, as htmx's
  // does, would leave a view without the last one.
  const refreshEvery = 150;
  const changed = new Set();
  let cooling = false;
  let pending = false;

  function refresh() {
    pending = false;
    const ids = Array.from(changed);
    changed.clear();
    // The timeline, and the Services section's activity, listen for this
    // event and refetch themselves.
    document.body.dispatchEvent(new CustomEvent("gr:exchange", { detail: { ids } }));
    // Refresh the detail pane if it shows a changed exchange, unless its
    // replay form is open: that would throw away the claims being edited.
    const detail = $("[data-exchange-detail]");
    const editing = detail && detail.querySelector("details.replay[open]");
    if (detail && !editing && ids.includes(detail.dataset.exchangeDetail) && window.htmx) {
      window.htmx.ajax("GET", "/exchanges/" + encodeURIComponent(detail.dataset.exchangeDetail), {
        target: "#detail",
        swap: "innerHTML",
      });
    }
    cooling = true;
    setTimeout(() => {
      cooling = false;
      if (pending) refresh();
    }, refreshEvery);
  }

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
    changed.add(id);
    if (cooling) pending = true;
    else refresh();
  });
})();
