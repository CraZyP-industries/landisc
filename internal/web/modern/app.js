(() => {
  "use strict";
  let images = [];
  let slots = [];
  const $ = (id) => document.getElementById(id);
  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

  function msg(t, bad) {
    const m = $("msg");
    m.textContent = t || "";
    m.style.color = bad ? "var(--bad)" : "var(--ok)";
  }

  async function api(p, o) {
    const r = await fetch(p, o);
    const j = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(j.error ? j.error.message : r.statusText);
    return j;
  }

  function fmtBytes(n) {
    n = Number(n) || 0;
    const u = ["B", "KB", "MB", "GB", "TB"];
    let i = 0;
    while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
    return (i === 0 ? n : n.toFixed(1)) + " " + u[i];
  }

  function fmtClass(f) {
    f = (f || "").toLowerCase();
    if (f.includes("hfs")) return "mac";
    if (f.includes("udf") && !f.includes("iso9660")) return "udf";
    if (f.startsWith("bin")) return "bin";
    if (f.includes("iso9660")) return "iso";
    return "";
  }

  function badges(im) {
    let h = "";
    if (im.format) h += '<span class="badge ' + fmtClass(im.format) + '">' + esc(im.format) + "</span> ";
    if (im.platform) h += '<span class="badge">' + esc(im.platform) + "</span> ";
    if (im.mac && im.platform !== "mac") h += '<span class="badge mac">mac</span>';
    return h;
  }

  function fmtUptime(s) {
    s = Number(s) || 0;
    const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60);
    if (d) return d + "d " + h + "h";
    if (h) return h + "h " + m + "m";
    return m + "m " + (s % 60) + "s";
  }

  async function loadStatus() {
    try {
      const st = await api("/api/v1/status");
      $("ver").textContent = st.version || "";
      const pct = st.cache_max ? Math.min(100, (100 * st.cache_bytes) / st.cache_max) : 0;
      const svc = Object.entries(st.services || {}).map(([k, v]) => esc(k) + (v ? " ✓" : " ✗")).join(" · ");
      $("status").innerHTML =
        '<div class="stat"><b>' + esc(st.slots) + '</b><span>slots</span></div>' +
        '<div class="stat"><b>' + esc(st.images) + '</b><span>images in library</span></div>' +
        '<div class="stat"><b>' + fmtUptime(st.uptime_seconds) + '</b><span>uptime</span></div>' +
        '<div class="stat"><b>' + fmtBytes(st.cache_bytes) + " / " + fmtBytes(st.cache_max) + '</b><span>view cache</span><div class="bar"><i style="width:' + pct.toFixed(1) + '%"></i></div></div>' +
        (svc ? '<div class="stat"><b>' + svc + '</b><span>services</span></div>' : "");
    } catch (e) { /* status is optional */ }
  }

  function renderSlots() {
    const opts = images.map((i) => '<option value="' + esc(i.path) + '">' + i.index + ": " + esc(i.path) + (i.label ? " (" + esc(i.label) + ")" : "") + "</option>").join("");
    $("slots").innerHTML = slots.map((s) => {
      const loaded = images.find((i) => i.path === s.image);
      const sel = opts.replace('value="' + esc(s.image) + '"', 'value="' + esc(s.image) + '" selected');
      return '<div class="card ' + esc(s.state) + '">' +
        "<h3><span>" + esc(s.name) + '</span><span class="badge state-' + esc(s.state) + '">' + esc(s.state) + "</span></h3>" +
        '<div class="disc">' + (s.image ? esc(s.label || s.image) : "<i>empty</i>") + "</div>" +
        '<div class="muted">' + esc(s.image || "-") + " · gen " + esc(s.generation) + (s.loaded_by ? " · by " + esc(s.loaded_by) : "") + "</div>" +
        (loaded ? '<div class="row">' + badges(loaded) + "</div>" : "") +
        (s.last_error ? '<div style="color:var(--bad)">' + esc(s.last_error) + "</div>" : "") +
        '<select id="sel-' + esc(s.name) + '" aria-label="Image for ' + esc(s.name) + '">' + sel + "</select>" +
        '<div class="row"><button data-load="' + esc(s.name) + '">Load</button>' +
        '<button class="secondary" data-eject="' + esc(s.name) + '">Eject</button>' +
        '<a href="/slots/' + encodeURIComponent(s.name) + '/">PC view</a>' +
        '<a href="/mac/' + encodeURIComponent(s.name) + '/">Mac view</a>' +
        (s.image ? '<a href="#" data-detail="' + esc(s.image) + '">Details</a>' : "") +
        "</div></div>";
    }).join("");
  }

  async function loadSlots() {
    slots = await api("/api/v1/slots");
    renderSlots();
  }

  function fillFilters() {
    const plats = [...new Set(images.map((i) => i.platform).filter(Boolean))].sort();
    const fmts = [...new Set(images.map((i) => i.format).filter(Boolean))].sort();
    const keep = (sel, vals, all) => {
      const cur = sel.value;
      sel.innerHTML = '<option value="">' + all + "</option>" + vals.map((v) => '<option value="' + esc(v) + '">' + esc(v) + "</option>").join("");
      sel.value = cur;
    };
    keep($("plat"), plats, "All platforms");
    keep($("fmt"), fmts, "All formats");
  }

  function renderLib() {
    const q = $("q").value.toLowerCase();
    const plat = $("plat").value;
    const fmt = $("fmt").value;
    const list = images.filter((i) =>
      (!q || (i.path + " " + (i.label || "")).toLowerCase().includes(q)) &&
      (!plat || i.platform === plat) &&
      (!fmt || i.format === fmt));
    $("lib").innerHTML = list.map((i) =>
      "<tr><td>" + i.index + '</td><td class="path"><a href="#" data-detail="' + esc(i.path) + '">' + esc(i.path) + "</a></td><td>" + esc(i.label) +
      "</td><td>" + badges({ format: i.format }) + "</td><td>" + esc(i.platform) + (i.mac && i.platform !== "mac" ? " mac" : "") + "</td><td>" + fmtBytes(i.size) +
      '</td><td><a href="/images/' + encodeURI(i.path) + '">Download</a></td></tr>').join("");
    $("libcount").textContent = list.length + " of " + images.length + " images";
  }

  async function loadLib() {
    images = await api("/api/v1/library");
    fillFilters();
    renderLib();
    renderSlots();
  }

  function showDetails(path) {
    const i = images.find((x) => x.path === path);
    if (!i) return;
    const inSlots = slots.filter((s) => s.image === path).map((s) => s.name);
    $("d-title").textContent = i.label || i.path;
    $("d-body").innerHTML =
      "<dt>Path</dt><dd>" + esc(i.path) + "</dd>" +
      "<dt>Library #</dt><dd>" + i.index + "</dd>" +
      "<dt>Format</dt><dd>" + badges(i) + "</dd>" +
      "<dt>Platform</dt><dd>" + esc(i.platform || "-") + "</dd>" +
      "<dt>Mac volume</dt><dd>" + (i.mac ? "yes (HFS/HFS+)" : "no") + "</dd>" +
      "<dt>Size</dt><dd>" + fmtBytes(i.size) + "</dd>" +
      "<dt>Modified</dt><dd>" + esc(i.mtime ? new Date(i.mtime).toLocaleString() : "-") + "</dd>" +
      "<dt>Loaded in</dt><dd>" + (inSlots.length ? esc(inSlots.join(", ")) : "-") + "</dd>" +
      '<dt>Download</dt><dd><a href="/images/' + encodeURI(i.path) + '">raw image</a></dd>';
    $("details").hidden = false;
  }

  async function load(n) {
    const img = $("sel-" + n).value;
    if (!img) return;
    try {
      const s = await api("/api/v1/slots/" + encodeURIComponent(n), { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ image: img }) });
      msg("Loaded " + s.image + " into " + s.name + ". Refresh the folder on your computer.");
    } catch (e) { msg(e.message, true); }
    loadSlots(); loadStatus();
  }

  async function eject(n) {
    try { await api("/api/v1/slots/" + encodeURIComponent(n), { method: "DELETE" }); msg("Ejected " + n); }
    catch (e) { msg(e.message, true); }
    loadSlots(); loadStatus();
  }

  document.addEventListener("click", (ev) => {
    const t = ev.target;
    if (t.dataset && t.dataset.load) load(t.dataset.load);
    if (t.dataset && t.dataset.eject) eject(t.dataset.eject);
    if (t.dataset && t.dataset.detail) { ev.preventDefault(); showDetails(t.dataset.detail); }
    if (t.classList && t.classList.contains("close")) $("details").hidden = true;
  });
  $("q").addEventListener("input", renderLib);
  $("plat").addEventListener("change", renderLib);
  $("fmt").addEventListener("change", renderLib);
  $("rescan").addEventListener("click", async () => {
    try { await api("/api/v1/library/rescan", { method: "POST" }); await loadLib(); msg("Library rescanned"); }
    catch (e) { msg(e.message, true); }
  });

  function live(state, text) {
    const l = $("live");
    l.className = "pill " + state;
    l.textContent = text;
  }

  function connectEvents() {
    if (!window.EventSource) { live("off", "polling"); setInterval(() => { loadSlots(); loadStatus(); }, 3000); return; }
    const es = new EventSource("/api/v1/events");
    es.addEventListener("hello", () => live("on", "live"));
    es.addEventListener("slots", (e) => {
      try { slots = JSON.parse(e.data); renderSlots(); loadStatus(); } catch (_) {}
    });
    es.onerror = () => live("off", "reconnecting…");
    es.onopen = () => live("on", "live");
  }

  (async () => {
    await loadStatus();
    try { await loadLib(); await loadSlots(); } catch (e) { msg(e.message, true); }
    connectEvents();
    setInterval(loadStatus, 10000);
  })();

  let clients = [];
  let hardware = [];

  function absURL(path) {
    return location.origin + path;
  }

  function fillBootLinks() {
    const ipxe = $("ipxe-url");
    const mac = $("mac-url");
    if (ipxe) ipxe.textContent = absURL("/boot/landisc.ipxe");
    if (mac) mac.textContent = absURL("/boot/mac");
  }

  function showTab(name) {
    const discs = name !== "boot";
    $("panel-discs").hidden = !discs;
    $("panel-boot").hidden = discs;
    $("tab-discs").classList.toggle("on", discs);
    $("tab-boot").classList.toggle("on", !discs);
    $("tab-discs").setAttribute("aria-selected", discs ? "true" : "false");
    $("tab-boot").setAttribute("aria-selected", discs ? "false" : "true");
    if (!discs) loadBoot();
  }

  function imageOptions(selected) {
    let h = '<option value="">(Auto)</option>';
    for (const i of images) {
      const sel = selected && selected === i.path ? " selected" : "";
      h += '<option value="' + esc(i.path) + '"' + sel + ">" + i.index + ": " + esc(i.path) + (i.label ? " (" + esc(i.label) + ")" : "") + "</option>";
    }
    return h;
  }

  function profileName(c) {
    if (c.profile && c.profile.name) return c.profile.name;
    if (c.matched_rule) return c.matched_rule;
    return "-";
  }

  function renderClients() {
    const box = $("clients");
    if (!clients.length) {
      box.innerHTML = '<p class="muted">No clients yet. Add a MAC above, or wait for a machine to network-boot.</p>';
      $("clientcount").textContent = "0 clients";
      return;
    }
    box.innerHTML = clients.map((c) => {
      const mac = c.mac || "";
      const seen = c.last_seen ? new Date(c.last_seen).toLocaleString() : "never";
      const smbios = [c.manufacturer, c.product].filter(Boolean).join(" / ") || "-";
      const ap = [c.arch, c.platform].filter(Boolean).join(" / ") || "-";
      return '<div class="card client-card" data-mac="' + esc(mac) + '">' +
        '<h3><span class="client-mac">' + esc(mac) + "</span>" + (c.pinned ? '<span class="badge">pinned</span>' : "") + "</h3>" +
        '<div class="muted">SMBIOS: ' + esc(smbios) + "</div>" +
        '<div class="muted">Arch / platform: ' + esc(ap) + "</div>" +
        '<div class="muted">Profile: ' + esc(profileName(c)) + "</div>" +
        '<div class="muted">Last seen: ' + esc(seen) + "</div>" +
        (c.recommended_installer ? '<div class="muted">Suggested: ' + esc(c.recommended_installer) + "</div>" : "") +
        '<label>Label<input data-field="label" value="' + esc(c.label || "") + '"></label>' +
        '<label>Recommended image<select data-field="recommended_image">' + imageOptions(c.recommended_image || "") + "</select></label>" +
        '<label>OS family<input data-field="os_family" list="os-families" value="' + esc(c.os_family || "") + '" placeholder="winxp, macos9, linux"></label>' +
        '<div class="row"><button type="button" data-save="' + esc(mac) + '">Save</button><span class="saved" data-saved="' + esc(mac) + '"></span></div>' +
        "</div>";
    }).join("");
    $("clientcount").textContent = clients.length + (clients.length === 1 ? " client" : " clients");
  }

  function renderHardware() {
    const q = ($("hwq").value || "").toLowerCase();
    const list = hardware.filter((e) => {
      const hay = [e.name, e.manufacturer, (e.products || []).join(" "), e.era, e.arch, e.platform, (e.os_families || []).join(" ")].join(" ").toLowerCase();
      return !q || hay.includes(q);
    });
    $("hardware").innerHTML = list.map((e) =>
      "<tr><td>" + esc(e.name) + "</td><td>" + esc(e.manufacturer || "-") + "</td><td>" + esc((e.products || []).join(", ")) +
      "</td><td>" + esc(e.era || "-") + "</td><td>" + esc([e.arch, e.platform].filter(Boolean).join(" / ")) +
      "</td><td>" + esc((e.os_families || []).join(", ")) + "</td></tr>").join("");
    $("hwcount").textContent = list.length + " of " + hardware.length + " profiles";
  }

  async function loadBoot() {
    try {
      if (!images.length) images = await api("/api/v1/library");
      clients = await api("/api/v1/boot/clients");
      hardware = await api("/api/v1/boot/hardware");
      renderClients();
      renderHardware();
    } catch (e) { msg(e.message, true); }
  }

  async function saveClient(mac, card) {
    const label = card.querySelector('[data-field="label"]').value;
    const image = card.querySelector('[data-field="recommended_image"]').value;
    const os = card.querySelector('[data-field="os_family"]').value;
    const note = card.querySelector("[data-saved]");
    try {
      await api("/api/v1/boot/clients/" + encodeURIComponent(mac), {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ label: label, os_family: os, recommended_image: image })
      });
      if (note) note.textContent = "Saved";
      msg("Saved " + mac);
      await loadBoot();
    } catch (e) {
      if (note) note.textContent = e.message;
      msg(e.message, true);
    }
  }

  async function copyText(id) {
    const text = $(id).textContent;
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) await navigator.clipboard.writeText(text);
      else {
        const ta = document.createElement("textarea");
        ta.value = text;
        document.body.appendChild(ta);
        ta.select();
        document.execCommand("copy");
        ta.remove();
      }
      msg("Copied " + text);
    } catch (e) { msg("Copy failed", true); }
  }

  document.addEventListener("click", (ev) => {
    const t = ev.target;
    if (t.dataset && t.dataset.tab) showTab(t.dataset.tab);
    if (t.dataset && t.dataset.copy) copyText(t.dataset.copy);
    if (t.dataset && t.dataset.save) {
      const card = t.closest(".client-card");
      if (card) saveClient(t.dataset.save, card);
    }
  });
  $("hwq").addEventListener("input", renderHardware);
  $("add-client").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const mac = $("new-mac").value.trim();
    const label = $("new-label").value.trim();
    if (!mac) { msg("Enter a MAC address", true); return; }
    try {
      await api("/api/v1/boot/clients/" + encodeURIComponent(mac), {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ label: label })
      });
      $("new-mac").value = "";
      $("new-label").value = "";
      msg("Pinned " + mac);
      await loadBoot();
    } catch (e) { msg(e.message, true); }
  });
  fillBootLinks();

})();
