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
  s = s.replace(/~~([^~]+)~~/g, "<del>$1</del>");
  s = s.replace(/(^|[\s(])\*([^*\s][^*]*?)\*(?=$|[\s).,;:!?])/g, "$1<em>$2</em>");
  return s.replace(/\[([^\]]+)\]\(((?:https?:\/\/|\/|#)[^\s)]*)\)/g,
    (_, t, u) => `<a href="${u}" target="_blank" rel="noopener noreferrer">${t}</a>`);
}

function inline(s) {
  return s.split(/(`[^`]+`)/).map((p, i) => (i % 2 ? `<code>${esc(p.slice(1, -1))}</code>` : fmt(esc(p)))).join("");
}

const LIST = /^\s*([-*+]|\d+\.)\s+/;
const RULE = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/; // riga sotto l'intestazione di una tabella

// cells divide una riga di tabella; le barre dentro `codice` o con \\ non separano.
function cells(line) {
  const out = line.trim().replace(/^\|/, "").replace(/\|$/, "").match(/(?:`[^`]*`|\\\||[^|])*(\||$)/g) || [];
  if (out.length > 1 && out[out.length - 1] === "") out.pop();
  return out.map((c) => c.replace(/\|$/, "").replace(/\\\|/g, "|").trim());
}

const isTable = (lines, i) => lines[i].includes("|") && i + 1 < lines.length && lines[i + 1].includes("-") && RULE.test(lines[i + 1]);

function table(head, rule, rows) {
  const align = cells(rule).map((c) => (c.endsWith(":") ? (c.startsWith(":") ? "center" : "right") : ""));
  const row = (list, tag) => `<tr>${align.map((a, n) => `<${tag}${a ? ` class="${a}"` : ""}>${inline(list[n] || "")}</${tag}>`).join("")}</tr>`;
  return `<div class="tablewrap"><table><thead>${row(cells(head), "th")}</thead><tbody>${rows.map((r) => row(cells(r), "td")).join("")}</tbody></table></div>`;
}

// list costruisce elenchi annidati in base al rientro.
function list(items) {
  let html = "";
  const open = []; // livelli aperti: rientro e tipo
  for (const { depth, tag, text } of items) {
    while (open.length && depth < open[open.length - 1].depth) html += `</li></${open.pop().tag}>`;
    const top = open[open.length - 1];
    if (!top || depth > top.depth) {
      html += `<${tag}>`;
      open.push({ depth, tag });
    } else html += "</li>";
    const task = text.match(/^\[([ xX])\]\s+(.*)$/);
    html += task
      ? `<li class="task"><input type="checkbox" disabled${task[1] === " " ? "" : " checked"}> ${inline(task[2])}`
      : `<li>${inline(text)}`;
  }
  while (open.length) html += `</li></${open.pop().tag}>`;
  return html;
}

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
    if (/^\s*```/.test(l)) {
      const buf = [];
      for (i++; i < lines.length && !/^\s*```/.test(lines[i]); i++) buf.push(lines[i]);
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
    } else if (isTable(lines, i)) {
      const rows = [];
      let j = i + 2;
      while (j < lines.length && lines[j].trim() && lines[j].includes("|")) rows.push(lines[j++]);
      out.push(table(l, lines[i + 1], rows));
      i = j;
    } else if (LIST.test(l)) {
      const items = [];
      while (i < lines.length) {
        const line = lines[i];
        if (LIST.test(line)) {
          items.push({
            depth: line.match(/^\s*/)[0].replace(/\t/g, "    ").length,
            tag: /^\s*\d+\./.test(line) ? "ol" : "ul",
            text: line.replace(LIST, ""),
          });
        } else if (items.length && /^\s+\S/.test(line) && !/^\s*```/.test(line)) {
          items[items.length - 1].text += " " + line.trim(); // continua la voce
        } else break;
        i++;
      }
      out.push(list(items));
    } else if (!l.trim()) {
      i++;
    } else {
      const buf = [];
      while (i < lines.length && lines[i].trim() && !/^(```|#{1,6}\s|>)/.test(lines[i]) && !LIST.test(lines[i]) && !(buf.length && isTable(lines, i))) {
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
  { K: "azione", L: "Nuova skill", run: () => { const d = $$("details").find((x) => x.textContent.trim().startsWith("Nuova skill")); if (d) { d.open = true; $("input", d)?.focus(); } } },
  { K: "azione", L: "Importa un file", run: () => { const d = $$("details").find((x) => x.textContent.trim().startsWith("Importa")); if (d) { d.open = true; } } },
  { K: "azione", L: "Cestino", U: "/?trash=1" },
  { K: "azione", L: "Impostazioni", U: "/account" },
  { K: "azione", L: "Vista a grafo", U: "/?view=graph" },
  { K: "guida", L: "Guida: per iniziare", U: "/guide" },
  { K: "guida", L: "Guida: scrivere le skill", U: "/guide/skill" },
  { K: "guida", L: "Guida: versioni", U: "/guide/versioni" },
  { K: "guida", L: "Guida: agenti e categorie", U: "/guide/agenti" },
  { K: "guida", L: "Guida: collegare Hermes", U: "/guide/hermes" },
  { K: "guida", L: "Guida: abbinare gli agenti e doppioni", U: "/guide/abbina" },
  { K: "guida", L: "Guida: agenti AI (MCP)", U: "/guide/mcp" },
  { K: "guida", L: "Guida: backup e cestino", U: "/guide/backup" },
  { K: "guida", L: "Guida: account e aspetto", U: "/guide/account" },
  { K: "guida", L: "Guida: installazione", U: "/guide/installa" },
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
  const q = palQ.value.trim();
  if (q) palShown.push({ K: "ricerca", L: `Cerca «${q}» dentro le skill`, U: "/?q=" + encodeURIComponent(q) });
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

// ---------- Trascina un agente in un'altra categoria ----------

const move = $("#move");
if (move) {
  let agent = null;
  const clear = () => $$(".folder.over").forEach((f) => f.classList.remove("over"));
  $$("[data-agent]").forEach((a) => {
    a.addEventListener("dragstart", (e) => {
      agent = a;
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData("text/plain", a.dataset.agent);
    });
    a.addEventListener("dragend", () => { agent = null; clear(); });
  });
  $$("details.folder").forEach((f) => {
    const other = () => agent && !f.contains(agent);
    f.addEventListener("dragover", (e) => {
      if (!other()) return;
      e.preventDefault();
      if (!f.classList.contains("over")) { clear(); f.classList.add("over"); }
    });
    f.addEventListener("drop", (e) => {
      if (!other()) return;
      e.preventDefault();
      move.action = `/groups/${agent.dataset.agent}/category`;
      move.elements.category.value = f.dataset.folder;
      move.requestSubmit();
    });
  });
}

// ---------- Grafo: trascina, zoom, centra ----------

const gbox = $("#graph");
if (gbox) {
  const svg = $("svg", gbox);
  const world = $("#world");
  const W = +svg.dataset.w, H = +svg.dataset.h;
  const key = "sv-view" + location.search;
  let v = { x: 0, y: 0, k: 1 };
  const draw = () => {
    world.setAttribute("transform", `translate(${v.x} ${v.y}) scale(${v.k})`);
    try { sessionStorage.setItem(key, JSON.stringify(v)); } catch { /* pazienza */ }
  };
  const clamp = (k) => Math.min(3, Math.max(0.2, k));
  const zoom = (factor, cx, cy) => {
    const k = clamp(v.k * factor);
    v.x = cx - ((cx - v.x) * k) / v.k;
    v.y = cy - ((cy - v.y) * k) / v.k;
    v.k = k;
    draw();
  };
  const fit = (max) => {
    const r = svg.getBoundingClientRect();
    v.k = clamp(Math.min(max, r.width / W, r.height / H));
    v.x = (r.width - W * v.k) / 2;
    v.y = Math.max(0, (r.height - H * v.k) / 2);
    draw();
  };
  let saved;
  try { saved = JSON.parse(sessionStorage.getItem(key)); } catch { saved = null; }
  if (saved) { v = saved; draw(); }
  else {
    // All'apertura si adatta alla larghezza, senza rimpicciolire sotto il leggibile.
    const r = svg.getBoundingClientRect();
    v.k = Math.max(0.7, Math.min(1, r.width / W));
    v.x = Math.max(0, (r.width - W * v.k) / 2);
    draw();
  }
  gbox.addEventListener("click", (e) => {
    const b = e.target.closest("[data-g]");
    if (!b) return;
    const r = svg.getBoundingClientRect();
    if (b.dataset.g === "in") zoom(1.25, r.width / 2, r.height / 2);
    else if (b.dataset.g === "out") zoom(0.8, r.width / 2, r.height / 2);
    else if (b.dataset.g === "fit") fit(1.5);
    else zoom(1 / v.k, r.width / 2, r.height / 2);
  });
  svg.addEventListener("wheel", (e) => {
    e.preventDefault();
    const r = svg.getBoundingClientRect();
    zoom(Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.0015)), e.clientX - r.left, e.clientY - r.top);
  }, { passive: false });
  const pointers = new Map();
  let moved = 0;
  svg.addEventListener("pointerdown", (e) => {
    if (!pointers.size) moved = 0;
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
  });
  svg.addEventListener("pointermove", (e) => {
    const p = pointers.get(e.pointerId);
    if (!p) return;
    const dx = e.clientX - p.x, dy = e.clientY - p.y;
    const other = [...pointers].find(([id]) => id !== e.pointerId)?.[1];
    if (other) { // due dita: pizzica
      const r = svg.getBoundingClientRect();
      const before = Math.hypot(p.x - other.x, p.y - other.y);
      const after = Math.hypot(e.clientX - other.x, e.clientY - other.y);
      if (before) zoom(after / before, (other.x + e.clientX) / 2 - r.left, (other.y + e.clientY) / 2 - r.top);
    } else {
      moved += Math.abs(dx) + Math.abs(dy);
      if (moved > 4) {
        svg.setPointerCapture(e.pointerId);
        v.x += dx;
        v.y += dy;
        draw();
      }
    }
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
  });
  const up = (e) => pointers.delete(e.pointerId);
  svg.addEventListener("pointerup", up);
  svg.addEventListener("pointercancel", up);
  // Dopo un trascinamento il rilascio non deve aprire il nodo.
  svg.addEventListener("click", (e) => { if (moved > 4) { e.preventDefault(); moved = 0; } }, true);
  svg.addEventListener("dragstart", (e) => e.preventDefault());
}

// ---------- Righello delle versioni: si apre sulla versione mostrata ----------

const here = $(".ruler .here");
if (here) {
  const ruler = here.parentElement;
  ruler.scrollLeft = here.offsetLeft - ruler.clientWidth / 2;
}

// ---------- Menu sul telefono ----------

$("#burger")?.addEventListener("click", () => document.body.classList.toggle("nav-open"));

// Campi da copiare: un clic seleziona tutto.
document.addEventListener("click", (e) => {
  if (!e.target.matches("[data-select]")) return;
  if (e.target.select) e.target.select(); else getSelection().selectAllChildren(e.target);
});
