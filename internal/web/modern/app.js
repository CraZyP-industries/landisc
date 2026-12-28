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
})();
