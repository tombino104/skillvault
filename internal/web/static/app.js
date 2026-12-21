"use strict";

const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const store = {
  get(k, d) { try { return localStorage.getItem(k) || d; } catch { return d; } },
  set(k, v) { try { localStorage.setItem(k, v); } catch { /* nessun salvataggio */ } },
};

// ---------- Anteprima Markdown (tutto il testo passa da esc: niente HTML dai file) ----------

function esc(s) {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
}

function fmt(s) {
  s = s.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
  s = s.replace(/(^|[\s(])\*([^*\s][^*]*?)\*(?=$|[\s).,;:!?])/g, "$1<em>$2</em>");
  return s.replace(/\[([^\]]+)\]\(((?:https?:\/\/|\/|#)[^\s)]*)\)/g,
    (_, t, u) => `<a href="${u}" target="_blank" rel="noopener noreferrer">${t}</a>`);
}

function inline(s) {
  return s.split(/(`[^`]+`)/).map((p, i) => (i % 2 ? `<code>${esc(p.slice(1, -1))}</code>` : fmt(esc(p)))).join("");
}

const LIST = /^\s*([-*+]|\d+\.)\s+/;

function renderMarkdown(src) {
  src = src.replace(/\r\n/g, "\n");
  let head = "";
  const m = src.match(/^---\n([\s\S]*?)\n---\n?/);
  if (m) {
    src = src.slice(m[0].length);
    const rows = m[1].split("\n").filter((l) => /^[A-Za-z_-]+:/.test(l)).map((l) => {
      const i = l.indexOf(":");
      return `<dt>${esc(l.slice(0, i))}</dt><dd>${inline(l.slice(i + 1).trim())}</dd>`;
    });
    head = `<dl class="fm-view">${rows.join("")}</dl>`;
  }
  const lines = src.split("\n");
  const out = [];
  let i = 0;
  while (i < lines.length) {
    const l = lines[i];
    let h;
    if (/^```/.test(l)) {
      const buf = [];
      for (i++; i < lines.length && !/^```/.test(lines[i]); i++) buf.push(lines[i]);
      i++;
      out.push(`<pre><code>${esc(buf.join("\n"))}</code></pre>`);
    } else if ((h = l.match(/^(#{1,6})\s+(.*)$/))) {
      out.push(`<h${h[1].length}>${inline(h[2])}</h${h[1].length}>`);
      i++;
    } else if (/^(-{3,}|\*{3,})\s*$/.test(l)) {
      out.push("<hr>");
      i++;
    } else if (/^>\s?/.test(l)) {
      const buf = [];
      while (i < lines.length && /^>\s?/.test(lines[i])) buf.push(lines[i++].replace(/^>\s?/, ""));
      out.push(`<blockquote>${inline(buf.join(" "))}</blockquote>`);
    } else if (LIST.test(l)) {
      const ord = /^\s*\d+\./.test(l);
      const items = [];
      while (i < lines.length && LIST.test(lines[i])) items.push(lines[i++].replace(LIST, ""));
      const tag = ord ? "ol" : "ul";
      out.push(`<${tag}>${items.map((t) => `<li>${inline(t)}</li>`).join("")}</${tag}>`);
    } else if (!l.trim()) {
      i++;
    } else {
      const buf = [];
      while (i < lines.length && lines[i].trim() && !/^(```|#{1,6}\s|>)/.test(lines[i]) && !LIST.test(lines[i])) {
        buf.push(lines[i++]);
      }
      if (!buf.length) buf.push(lines[i++]);
      out.push(`<p>${inline(buf.join(" "))}</p>`);
    }
  }
  return head + out.join("\n");
}

// ---------- Frontmatter: campi nome e descrizione collegati al testo ----------

function fmRange(text) {
  const lines = text.split("\n");
  if (lines[0].trim() !== "---") return null;
  for (let i = 1; i < lines.length; i++) if (lines[i].trim() === "---") return { lines, end: i };
  return null;
}

function fmGet(text, key) {
  const r = fmRange(text);
  const none = { found: false, value: "", multi: false };
  if (!r) return none;
  for (let i = 1; i < r.end; i++) {
    const m = r.lines[i].match(new RegExp("^" + key + ":\\s*(.*)$"));
    if (!m) continue;
    let v = m[1].trim();
    const multi = /^[>|]/.test(v);
    v = v.replace(/^["']|["']$/g, "");
    return { found: true, value: multi ? "" : v, multi, line: i };
  }
  return none;
}

function fmSet(text, key, value) {
  const r = fmRange(text);
  const line = `${key}: ${value}`;
  if (!r) return `---\n${line}\n---\n${text}`;
  const g = fmGet(text, key);
  if (g.found) r.lines[g.line] = line;
  else r.lines.splice(r.end, 0, line);
  return r.lines.join("\n");
}

// ---------- Editor ----------

const area = $("#content");
const editor = $("#editor");
if (area && editor && window.CodeMirror) {
  const path = editor.elements.path.value;
  const cm = CodeMirror.fromTextArea(area, {
    mode: path.endsWith(".md") ? "markdown" : null,
    lineNumbers: true,
    lineWrapping: true,
    readOnly: area.readOnly,
  });
  const save = $("#save");
  let dirty = false;
  let fromField = false;
  if (save) save.disabled = true;

  const nameIn = $("#fm-name");
  const descIn = $("#fm-desc");
  const fields = nameIn ? [[nameIn, "name"], [descIn, "description"]] : [];

  function fieldsFromDoc() {
    for (const [el, key] of fields) {
      const g = fmGet(cm.getValue(), key);
      if (document.activeElement !== el) el.value = g.value;
      el.disabled = area.readOnly || g.multi;
      el.title = g.multi ? "Descrizione su più righe: modificala nel testo" : "";
    }
  }

  function docFromField(el, key) {
    let v = el.value.replace(/\s+/g, " ").trim();
    if (/: |^[>|&*!%@`'"#[\]{}-]/.test(v)) v = `"${v.replace(/"/g, "'")}"`;
    const pos = cm.getCursor();
    const sc = cm.getScrollInfo();
    fromField = true;
    cm.setValue(fmSet(cm.getValue(), key, v));
    cm.setCursor(pos);
    cm.scrollTo(sc.left, sc.top);
    fromField = false;
  }
  for (const [el, key] of fields) el.addEventListener("input", () => docFromField(el, key));
  fieldsFromDoc();

  // Modifica, affiancata o solo anteprima
  const views = $$("[data-view]");
  const prev = $("#preview");
  const split = $("#split");
  const pane = $("#preview-pane");
  let timer;
  const render = () => { prev.innerHTML = renderMarkdown(cm.getValue()); };
  function setView(v) {
    pane.hidden = v === "edit";
    $("#edit-pane").hidden = v === "preview";
    split.classList.toggle("on", v === "split");
    editor.classList.toggle("reading", v === "preview");
    views.forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.view === v)));
    if (!pane.hidden) render();
    cm.refresh();
  }
  views.forEach((b) => b.addEventListener("click", () => {
    store.set("sv-view", b.dataset.view);
    setView(b.dataset.view);
  }));
  if (views.length) setView(store.get("sv-view", "split"));
  document.addEventListener("sv-layout", () => cm.refresh());

  cm.on("change", () => {
    dirty = true;
    if (save) save.disabled = false;
    if (!fromField) fieldsFromDoc();
    if (pane && !pane.hidden) {
      clearTimeout(timer);
      timer = setTimeout(render, 150);
    }
  });
  editor.addEventListener("submit", () => (dirty = false));
  window.addEventListener("beforeunload", (e) => dirty && e.preventDefault());
  // Ctrl/Cmd + S salva una nuova versione.
  document.addEventListener("keydown", (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
      e.preventDefault();
      if (dirty) {
        cm.save();
        editor.requestSubmit();
      }
    }
  });
}

// ---------- Conferme e pulsanti vari ----------

document.addEventListener("submit", (e) => {
  const msg = e.submitter?.dataset.confirm || e.target.dataset.confirm;
  if (msg && !confirm(msg)) e.preventDefault();
});

$("[data-back]")?.addEventListener("click", (e) => {
  e.preventDefault();
  history.back();
});

// ---------- Aspetto ----------

const root = document.documentElement;
const SETTINGS = { theme: "sv-theme", accent: "sv-accent", size: "sv-size" };

function mark() {
  for (const k of Object.keys(SETTINGS)) {
    $$(`[data-${k}-set]`).forEach((b) => b.setAttribute("aria-pressed", String(b.dataset[k + "Set"] === root.dataset[k])));
  }
}

function setLook(kind, value) {
  root.dataset[kind] = value;
  store.set(SETTINGS[kind], value);
  mark();
}

document.addEventListener("click", (e) => {
  const b = e.target.closest("[data-theme-set], [data-accent-set], [data-size-set]");
  if (b) {
    const kind = Object.keys(SETTINGS).find((k) => b.dataset[k + "Set"]);
    setLook(kind, b.dataset[kind + "Set"]);
  } else if (!e.target.closest(".menu")) {
    $(".menu")?.removeAttribute("open");
  }
});
mark();

// ---------- Selezione di più skill ----------

const bulk = $("#bulk");

function updateBulk() {
  if (!bulk) return;
  const n = $$(".pick:checked").length;
  $("#bulk-n").textContent = n;
  bulk.hidden = n === 0;
}

document.addEventListener("change", (e) => {
  if (e.target.matches(".pick")) updateBulk();
  if (e.target.id === "selall") {
    $$(".pick").forEach((c) => (c.checked = e.target.checked));
    updateBulk();
  }
});
document.body.addEventListener("htmx:afterSwap", () => {
  const all = $("#selall");
  if (all) all.checked = false;
  updateBulk();
});

// ---------- Trascina un file per importarlo ----------

const drop = $("#drop");
const importForm = $('form[action="/import"]');
let depth = 0;
const hasFiles = (e) => e.dataTransfer && [...e.dataTransfer.types].includes("Files");

if (importForm && drop) {
  const opts = { capture: true };
  window.addEventListener("dragenter", (e) => {
    if (!hasFiles(e)) return;
    e.preventDefault();
    depth++;
    const sel = importForm.elements.group;
    $("#drop-where").textContent = sel?.selectedOptions[0] ? `Nell'agente «${sel.selectedOptions[0].text}»` : "";
    drop.hidden = false;
  }, opts);
  window.addEventListener("dragover", (e) => {
    if (!hasFiles(e)) return;
    e.preventDefault();
    e.stopPropagation();
  }, opts);
  window.addEventListener("dragleave", () => {
    depth = Math.max(0, depth - 1);
    if (!depth) drop.hidden = true;
  }, opts);
  window.addEventListener("drop", (e) => {
    if (!hasFiles(e)) return;
    e.preventDefault();
    e.stopPropagation();
    depth = 0;
    drop.hidden = true;
    const f = [...e.dataTransfer.files].find((x) => /\.(md|zip)$/i.test(x.name));
    if (!f) {
      alert("Sono ammessi solo file .md o .zip.");
      return;
    }
    const dt = new DataTransfer();
    dt.items.add(f);
    importForm.elements.file.files = dt.files;
    importForm.requestSubmit();
  }, opts);
}

// ---------- Ricerca rapida (Ctrl+K) ----------

const pal = $("#palette");
const palQ = $("#pal-q");
const palList = $("#pal-list");
let palItems = [];
let palShown = [];
let palSel = 0;

const ACTIONS = [
  { K: "azione", L: "Nuova skill", run: () => { const d = $$("details").find((x) => x.textContent.trim().startsWith("+ Nuova skill")); if (d) { d.open = true; $("input", d)?.focus(); } } },
  { K: "azione", L: "Importa un file", run: () => { const d = $$("details").find((x) => x.textContent.trim().startsWith("Importa")); if (d) { d.open = true; } } },
  { K: "azione", L: "Cestino", U: "/?trash=1" },
  { K: "azione", L: "Account", U: "/account" },
  { K: "tema", L: "Tema automatico", run: () => setLook("theme", "auto") },
  { K: "tema", L: "Tema chiaro", run: () => setLook("theme", "light") },
  { K: "tema", L: "Tema scuro", run: () => setLook("theme", "dark") },
  { K: "tema", L: "Tema Nord", run: () => setLook("theme", "nord") },
  { K: "tema", L: "Tema Solarized", run: () => setLook("theme", "solarized") },
];

function paletteRender() {
  const words = palQ.value.toLowerCase().split(/\s+/).filter(Boolean);
  palShown = palItems.filter((it) => {
    const hay = `${it.L} ${it.S || ""} ${it.K}`.toLowerCase();
    return words.every((w) => hay.includes(w));
  }).slice(0, 40);
  palSel = Math.min(palSel, Math.max(0, palShown.length - 1));
  palList.replaceChildren(...palShown.map((it, i) => {
    const li = document.createElement("li");
    li.className = i === palSel ? "sel" : "";
    const a = document.createElement("strong");
    a.textContent = it.L;
    const b = document.createElement("span");
    b.textContent = [it.K, it.S].filter(Boolean).join(" · ");
    li.append(a, b);
    li.addEventListener("click", () => paletteGo(it));
    return li;
  }));
  $(".sel", palList)?.scrollIntoView({ block: "nearest" });
}

function paletteGo(it) {
  pal.close();
  if (it.run) it.run();
  else if (it.U) location.href = it.U;
}

async function paletteOpen() {
  if (!pal || pal.open) return;
  palQ.value = "";
  palSel = 0;
  palItems = [...ACTIONS];
  pal.showModal();
  paletteRender();
  try {
    const res = await fetch("/palette.json", { credentials: "same-origin" });
    if (res.ok) palItems = [...(await res.json()).map((x) => ({ K: x.K, L: x.L, S: x.S, U: x.U })), ...ACTIONS];
  } catch { /* resta l'elenco delle azioni */ }
  paletteRender();
}

if (pal) {
  palQ.addEventListener("input", () => { palSel = 0; paletteRender(); });
  palQ.addEventListener("keydown", (e) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      palSel = (palSel + (e.key === "ArrowDown" ? 1 : -1) + palShown.length) % Math.max(1, palShown.length);
      paletteRender();
    } else if (e.key === "Enter" && palShown[palSel]) {
      e.preventDefault();
      paletteGo(palShown[palSel]);
    }
  });
  pal.addEventListener("click", (e) => { if (e.target === pal) pal.close(); });
  $("#open-palette")?.addEventListener("click", paletteOpen);
}

document.addEventListener("keydown", (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
    e.preventDefault();
    paletteOpen();
    return;
  }
  // "/" porta alla ricerca nell'elenco.
  if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey) return;
  if (e.target.closest("input, textarea, select, .CodeMirror")) return;
  const box = $('input[type="search"]');
  if (box) {
    e.preventDefault();
    box.focus();
  }
});

// ---------- Colonne ridimensionabili ----------

const LIMITS = { "--w1": [160, 420, 220], "--w2": [220, 620, 300] };
const main = $("main");

function setWidth(v, px) {
  const [lo, hi] = LIMITS[v];
  px = Math.round(Math.min(hi, Math.max(lo, px)));
  root.style.setProperty(v, px + "px");
  store.set("sv" + v, px);
}
const widthOf = (v) => parseInt(getComputedStyle(root).getPropertyValue(v), 10) || LIMITS[v][2];

$$(".resizer").forEach((r) => {
  const v = r.dataset.var;
  r.addEventListener("pointerdown", (e) => {
    e.preventDefault();
    r.setPointerCapture(e.pointerId);
    r.classList.add("drag");
  });
  r.addEventListener("pointermove", (e) => {
    if (!r.classList.contains("drag")) return;
    const left = main.getBoundingClientRect().left;
    setWidth(v, v === "--w1" ? e.clientX - left : e.clientX - left - widthOf("--w1"));
  });
  const end = () => r.classList.remove("drag");
  r.addEventListener("pointerup", end);
  r.addEventListener("pointercancel", end);
  r.addEventListener("dblclick", () => setWidth(v, LIMITS[v][2]));
  r.addEventListener("keydown", (e) => {
    if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
      e.preventDefault();
      setWidth(v, widthOf(v) + (e.key === "ArrowRight" ? 16 : -16));
    }
  });
});

// ---------- Pannelli: menu, elenco, schermo intero ----------

function flag(name, on) {
  if (on) root.dataset[name] = "1";
  else delete root.dataset[name];
  store.set("sv-" + name, on ? "1" : "0");
  $("#full")?.setAttribute("aria-pressed", String(root.dataset.full === "1"));
  document.dispatchEvent(new Event("sv-layout"));
}
$$("[data-panel]").forEach((b) => b.addEventListener("click", () => {
  const name = b.dataset.panel === "nav" ? "nonav" : "nolist";
  const hidden = root.dataset[name] === "1" || root.dataset.full === "1";
  if (root.dataset.full) flag("full", false);
  flag(name, !hidden);
}));
$("#full")?.addEventListener("click", () => flag("full", root.dataset.full !== "1"));
$("#full")?.setAttribute("aria-pressed", String(root.dataset.full === "1"));
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && root.dataset.full && !$("#palette")?.open) flag("full", false);
});

// Le categorie restano aperte o chiuse come le hai lasciate.
let folders = {};
try { folders = JSON.parse(store.get("sv-folders", "{}")); } catch { /* si riparte da capo */ }
$$("details.folder").forEach((d) => {
  if (!("keep" in d.dataset)) d.open = !!folders[d.dataset.folder];
  d.addEventListener("toggle", () => {
    folders[d.dataset.folder] = d.open;
    store.set("sv-folders", JSON.stringify(folders));
  });
});

// ---------- Grafo: da una skill si torna dove si era ----------

try {
  const params = new URLSearchParams(location.search);
  if (params.get("view") === "graph") sessionStorage.setItem("sv-graph", location.pathname + location.search);
  else if (!params.get("s")) sessionStorage.removeItem("sv-graph");
  const back = $(".tograph");
  const saved = sessionStorage.getItem("sv-graph");
  if (back && saved?.startsWith("/?")) {
    back.href = saved;
    back.hidden = false;
  }
} catch { /* senza memoria di sessione resta il tasto indietro del browser */ }

// ---------- Menu sul telefono ----------

$("#burger")?.addEventListener("click", () => document.body.classList.toggle("nav-open"));
