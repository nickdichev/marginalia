import { mount } from '/static/lib/pele.js';

const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
const narrow = () => matchMedia('(max-width: 820px)').matches;

const layout = $('#layout');
const main = $('#main');
const rail = $('#rail');
const toc = $('#toc');

const S = {
  docs: [],
  doc: null,
  threads: [],
  me: '',
  filter: 'open',
  pending: null, // { line, lineEnd, quote, range? }
  active: null,
  replying: null,
  view: 'rendered',
  source: null,
  mounted: [],
  stale: new Set(),
  anchors: new Map(),
  railOpen: !narrow(),
  selection: null,
  hoverBlock: null,
  selecting: false, // index bulk-select mode
  selected: new Set(),
  lastPick: null, // last toggled doc id, for shift-click ranges
};

async function api(path, opts = {}) {
  const r = await fetch(path, {
    method: opts.method || 'GET',
    headers: opts.body ? { 'content-type': 'application/json' } : {},
    body: opts.body ? JSON.stringify(opts.body) : undefined,
  });
  if (!r.ok) throw new Error((await r.text()) || r.statusText);
  return (r.headers.get('content-type') || '').includes('json') ? r.json() : r.text();
}

function ago(t) {
  const s = (Date.now() - new Date(t).getTime()) / 1000;
  if (s < 45) return 'just now';
  const units = [[60, 'm', 60], [3600, 'h', 24], [86400, 'd', 30], [2592000, 'mo', 12], [31536000, 'y', Infinity]];
  for (const [secs, u, lim] of units) {
    const n = Math.round(s / secs);
    if (n < lim) return `${Math.max(n, 1)}${u} ago`;
  }
  return '';
}

const shortPath = (p) => p.replace(/^\/(home|Users)\/[^/]+/, '~');

function toast(msg) {
  const t = $('#toast');
  t.textContent = msg;
  t.hidden = false;
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => (t.hidden = true), 1800);
}

async function copy(text, msg = 'Copied') {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    const ta = Object.assign(document.createElement('textarea'), { value: text });
    document.body.append(ta);
    ta.select();
    document.execCommand('copy');
    ta.remove();
  }
  toast(msg);
}

function fmtBody(s) {
  return esc(s)
    .replace(/`([^`\n]+)`/g, '<code>$1</code>')
    .replace(/\*\*([^*\n]+)\*\*/g, '<b>$1</b>')
    .replace(/(https?:\/\/[^\s<]+)/g, '<a href="$1" target="_blank" rel="noopener">$1</a>');
}

const lineLabel = (t) => `L${t.line}${t.lineEnd > t.line ? `–${t.lineEnd}` : ''}`;

/* ---------------- routing ---------------- */

function route() {
  const m = location.pathname.match(/^\/d\/([^/]+)/);
  if (m) openDoc(decodeURIComponent(m[1]));
  else showIndex();
}

document.addEventListener('click', (e) => {
  const a = e.target.closest('a[href]');
  if (!a || e.defaultPrevented || e.metaKey || e.ctrlKey || e.shiftKey || a.target) return;
  const url = new URL(a.href, location.href);
  if (url.origin !== location.origin) return;
  if (url.pathname !== '/' && !url.pathname.startsWith('/d/')) return;
  if (url.pathname === location.pathname && url.hash) return;
  e.preventDefault();
  history.pushState(null, '', url.pathname + url.hash);
  toc.classList.remove('open');
  route();
});
window.addEventListener('popstate', route);

/* ---------------- index ---------------- */

async function showIndex() {
  teardown();
  S.doc = null;
  S.threads = [];
  layout.className = 'layout index';
  $('#crumb').textContent = '';
  for (const id of ['view-toggle', 'rail-toggle']) $('#' + id).hidden = true;
  rail.hidden = true;
  document.title = 'Marginalia';
  S.selecting = false;
  S.selected.clear();
  S.docs = await api('/api/docs');
  renderIndex();
}

function renderIndex() {
  const open = S.docs.reduce((n, d) => n + d.open, 0);
  const ids = new Set(S.docs.map((d) => d.id));
  for (const id of S.selected) if (!ids.has(id)) S.selected.delete(id);
  const n = S.selected.size;
  const all = n === S.docs.length && n > 0;
  const tools = !S.docs.length
    ? ''
    : S.selecting
      ? `<div class="select-bar"><label class="check"><input type="checkbox" data-act="select-all" ${all ? 'checked' : ''}> ${n} selected</label>
          <span class="spacer"></span>
          <button class="btn small ghost" data-act="select-cancel">Cancel</button>
          <button class="btn small danger" data-act="select-delete" ${n ? '' : 'disabled'}>Delete${n ? ` ${n}` : ''}</button></div>`
      : `<button class="btn small ghost" data-act="select-start">Select</button>`;
  main.innerHTML = `<div class="index-wrap">
    <div class="index-head"><h1>Documents</h1>${S.selecting ? '' : tools}</div>
    <p class="sub">${S.docs.length} documents · ${open} open comment${open === 1 ? '' : 's'}</p>
    ${S.selecting ? tools : ''}
    <div class="doc-list ${S.selecting ? 'selecting' : ''}">${S.docs
      .map(
        (d) => `<a class="doc-card ${S.selected.has(d.id) ? 'selected' : ''}" href="/d/${encodeURIComponent(d.id)}" data-id="${esc(d.id)}">
          ${S.selecting ? `<input type="checkbox" class="pick" tabindex="-1" ${S.selected.has(d.id) ? 'checked' : ''} aria-label="Select ${esc(d.title)}">` : ''}
          <div>${d.label ? `<span class="label">${esc(d.label)}</span><br>` : ''}<span class="t">${esc(d.title)}</span></div>
          <div class="p">${esc(shortPath(d.path))}</div>
          <div class="meta">${d.open ? `<span class="pill">${d.open} open</span>` : d.resolved ? `<span class="pill dim">${d.resolved} resolved</span>` : ''}<div>${ago(d.mod)}</div></div>
        </a>`,
      )
      .join('')}</div></div>`;
}

function setSelecting(on) {
  S.selecting = on;
  S.selected.clear();
  S.lastPick = null;
  renderIndex();
}

// Removes docs from disk (and their comments) after a confirm listing paths.
async function deleteDocs(ids) {
  const docs = S.docs.filter((d) => ids.includes(d.id));
  if (!docs.length) return false;
  const list = docs.slice(0, 12).map((d) => `  ${shortPath(d.path)}`).join('\n') + (docs.length > 12 ? `\n  …and ${docs.length - 12} more` : '');
  const what = docs.length === 1 ? 'this file' : `these ${docs.length} files`;
  if (!confirm(`Delete ${what} from disk? This can't be undone.\n\n${list}`)) return false;
  let res;
  try {
    res = await api('/api/docs', { method: 'DELETE', body: { ids: docs.map((d) => d.id) } });
  } catch (err) {
    toast(`Failed: ${err.message}`);
    return false;
  }
  toast(
    res.errors?.length
      ? `Deleted ${res.deleted.length}, ${res.errors.length} failed: ${res.errors[0]}`
      : `Deleted ${res.deleted.length} file${res.deleted.length === 1 ? '' : 's'}`,
  );
  return true;
}

/* ---------------- document ---------------- */

async function openDoc(id, { keepScroll = false } = {}) {
  const y = scrollY;
  const same = S.doc?.id === id;
  let d;
  try {
    d = await api(`/api/docs/${encodeURIComponent(id)}`);
  } catch {
    teardown();
    S.doc = null;
    layout.className = 'layout index';
    main.innerHTML = `<div class="index-wrap"><h1>Not found</h1><p class="sub">No document “${esc(id)}”. <a href="/">All documents</a></p></div>`;
    return;
  }
  if (!same) {
    S.pending = null;
    S.active = null;
    S.replying = null;
    S.view = 'rendered';
  }
  if (S.pending) delete S.pending.range;
  S.doc = d;
  S.threads = d.threads;
  S.source = null;
  if (!S.docs.length) S.docs = await api('/api/docs');

  layout.className = 'layout';
  $('#crumb').textContent = d.label || d.title;
  document.title = `${d.title} · marginalia`;
  for (const id of ['view-toggle', 'rail-toggle']) $('#' + id).hidden = false;
  $('#view-toggle').textContent = S.view === 'source' ? 'Rendered' : 'Source';
  applyRail();

  await renderBody();
  renderToc();
  renderRail();

  if (keepScroll) scrollTo(0, y);
  else if (location.hash) document.getElementById(decodeURIComponent(location.hash.slice(1)))?.scrollIntoView();
  else scrollTo(0, 0);
}

function teardown() {
  for (const m of S.mounted) m.destroy?.();
  S.mounted = [];
  $('#gutter-add').hidden = true;
  $('#sel-add').hidden = true;
  if (window.CSS?.highlights) CSS.highlights.clear();
}

async function renderBody() {
  teardown();
  const d = S.doc;
  const fm = d.frontmatter?.length
    ? `<details class="frontmatter"><summary>Frontmatter · ${d.frontmatter.length} fields</summary><dl>${d.frontmatter
        .map((kv) => `<dt>${esc(kv.key)}</dt><dd>${esc(kv.value)}</dd>`)
        .join('')}</dl></details>`
    : '';
  let content;
  if (S.view === 'source') {
    S.source ??= await api(`/api/docs/${encodeURIComponent(d.id)}/raw`);
    content = `<div class="source" id="article">${S.source
      .split('\n')
      .map((l, i) => `<div class="ln" data-line="${i + 1}" data-line-end="${i + 1}">${esc(l) || ' '}</div>`)
      .join('')}</div>`;
  } else {
    content = `<article class="markdown" id="article">${d.html}</article>`;
  }
  main.innerHTML = `<div class="doc-wrap"><div class="doc-head"><div class="path-row"><div class="path" title="Click to copy path">${esc(d.path)}</div>
    <button class="btn small ghost danger" data-act="del-doc" title="Delete this file from disk">Delete</button></div>${fm}</div>${content}</div>`;
  enhance();
  paintAnchors();
}

function enhance() {
  const art = $('#article');
  for (const h of $$('h1[id],h2[id],h3[id],h4[id]', art)) {
    h.insertAdjacentHTML('beforeend', `<a class="anchor" href="#${esc(h.id)}" aria-hidden="true">#</a>`);
  }
  for (const b of $$('.code-block', art)) {
    b.insertAdjacentHTML('beforeend', '<button class="copy-btn" data-act="copy-code">Copy</button>');
  }
  for (const block of $$('.mermaid-block', art)) {
    const src = $('.mermaid-src', block).textContent;
    const host = document.createElement('div');
    host.className = 'pele-host';
    block.prepend(host);
    block.insertAdjacentHTML(
      'beforeend',
      '<div class="mm-tools"><button class="copy-btn" data-act="mm-src">Source</button><button class="copy-btn" data-act="mm-copy">Copy</button></div>',
    );
    const fail = (err) => {
      host.innerHTML = `<div class="pele-error">${esc(err?.message || err)}</div>`;
      block.classList.add('show-src');
    };
    try {
      S.mounted.push(mount(host, src, { zoom: 'auto', autoDirection: true, onError: fail }));
    } catch (err) {
      fail(err);
    }
  }
}

function renderToc() {
  if (!S.doc) return;
  const heads = S.doc.toc.filter((h) => h.level >= 2 && h.level <= 4);
  const list = heads.length ? heads : S.doc.toc;
  toc.innerHTML = `
    <h4>Documents</h4>
    <ul>${S.docs
      .map(
        (d) =>
          `<li><a href="/d/${encodeURIComponent(d.id)}" class="${d.id === S.doc.id ? 'current' : ''}" title="${esc(d.title)}">${
            d.open ? `<span class="doc-count">${d.open}</span>` : ''
          }${esc(d.label || d.title)}</a></li>`,
      )
      .join('')}</ul>
    ${list.length ? `<h4>On this page</h4><ul>${list.map((h) => `<li class="l${h.level}"><a href="#${esc(h.id)}">${esc(h.text)}</a></li>`).join('')}</ul>` : ''}`;
  spy();
}

function spy() {
  const links = $$('ul li a[href^="#"]', toc);
  let cur = null;
  for (const a of links) {
    const h = document.getElementById(decodeURIComponent(a.getAttribute('href').slice(1)));
    if (h && h.getBoundingClientRect().top < 110) cur = a;
  }
  for (const a of links) a.classList.toggle('active', a === cur);
}
addEventListener('scroll', () => requestAnimationFrame(spy), { passive: true });

/* ---------------- anchors & highlights ---------------- */

function blockFor(t) {
  const art = $('#article');
  if (!art) return null;
  const exact = $$(`[data-line="${t.line}"]`, art);
  if (exact.length) return exact[exact.length - 1];
  let best = null;
  for (const el of $$('[data-line]', art)) {
    if (+el.dataset.line <= t.line && +el.dataset.lineEnd >= t.line) best = el;
  }
  return best;
}

function findText(root, quote) {
  const skip = '.mm-tools,.copy-btn,.anchor,.pele-host,.mermaid-src';
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode: (n) => (n.parentElement.closest(skip) ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT),
  });
  const nodes = [];
  const starts = [];
  let text = '';
  for (let n; (n = walker.nextNode()); ) {
    starts.push(text.length);
    nodes.push(n);
    text += n.data;
  }
  const words = quote.trim().split(/\s+/).filter(Boolean).map((w) => w.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
  if (!words.length || !nodes.length) return null;
  const m = new RegExp(words.join('\\s*')).exec(text);
  if (!m) return null;
  const at = (i) => {
    let k = starts.length - 1;
    while (k > 0 && starts[k] > i) k--;
    return [nodes[k], Math.min(i - starts[k], nodes[k].data.length)];
  };
  const range = document.createRange();
  range.setStart(...at(m.index));
  range.setEnd(...at(m.index + m[0].length));
  return range;
}

function paintAnchors() {
  const art = $('#article');
  if (!art) return;
  for (const el of $$('.has-thread', art)) el.classList.remove('has-thread');
  const quoteRanges = [];
  const activeRanges = [];
  S.stale = new Set();
  S.anchors = new Map();
  for (const t of S.threads) {
    if (t.resolved && t.id !== S.active) continue;
    let el = blockFor(t);
    let range = null;
    if (t.quote) {
      range = (el && findText(el, t.quote)) || findText(art, t.quote);
      if (!range) S.stale.add(t.id);
      else if (!el || !el.contains(range.startContainer)) el = range.startContainer.parentElement.closest('[data-line]');
    }
    if (!el) {
      S.stale.add(t.id);
      continue;
    }
    el.classList.add('has-thread');
    S.anchors.set(t.id, el);
    if (range) (t.id === S.active ? activeRanges : quoteRanges).push(range);
  }
  if (S.pending?.range) activeRanges.push(S.pending.range);
  if (window.CSS?.highlights && window.Highlight) {
    CSS.highlights.set('mg-quote', new Highlight(...quoteRanges));
    CSS.highlights.set('mg-active', new Highlight(...activeRanges));
  }
  for (const c of $$('.card[data-tid]', rail)) {
    $('.stale', c)?.toggleAttribute('hidden', !S.stale.has(c.dataset.tid));
  }
}

function flash(el) {
  if (!el) return;
  el.classList.remove('flash');
  void el.offsetWidth;
  el.classList.add('flash');
}

function activate(tid, { scrollDoc = true, scrollCard = false } = {}) {
  S.active = tid;
  for (const c of $$('.card[data-tid]', rail)) c.classList.toggle('active', c.dataset.tid === tid);
  paintAnchors();
  const el = S.anchors.get(tid);
  if (scrollDoc && el) {
    el.scrollIntoView({ behavior: 'smooth', block: 'center' });
    flash(el);
    if (narrow()) setRail(false);
  }
  if (scrollCard) $(`.card[data-tid="${tid}"]`, rail)?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
}

/* ---------------- rail ---------------- */

function applyRail() {
  rail.hidden = !S.railOpen;
  layout.classList.toggle('no-rail', !S.railOpen);
}
function setRail(open) {
  S.railOpen = open;
  applyRail();
}

function renderRail() {
  if (!S.doc) return;
  // keep in-progress drafts across re-renders (live updates, other devices)
  const drafts = {};
  for (const ta of $$('textarea[data-draft]', rail)) drafts[ta.dataset.draft] = ta.value;
  const focused = document.activeElement?.dataset?.draft;

  const open = S.threads.filter((t) => !t.resolved);
  $('#rail-count').textContent = open.length;
  const counts = { open: open.length, resolved: S.threads.length - open.length, all: S.threads.length };
  const list = S.threads.filter((t) => S.filter === 'all' || (S.filter === 'open') === !t.resolved);

  const composer = S.pending
    ? `<div class="card composer">
        <div class="loc"><a data-act="goto-pending">${lineLabel(S.pending)}</a><span class="spacer"></span><span class="hint">as ${esc(S.me)}</span></div>
        ${S.pending.quote ? `<div class="quote">${esc(S.pending.quote)}</div>` : ''}
        <textarea class="input" data-draft="new" placeholder="Leave a note…"></textarea>
        <div class="actions"><span class="hint">⌘↵ save · Esc cancel</span><span class="spacer"></span>
          <button class="btn small ghost" data-act="cancel">Cancel</button>
          <button class="btn small primary" data-act="create">Comment</button></div>
      </div>`
    : '';

  const cards = list
    .map(
      (t) => `<div class="card ${t.resolved ? 'resolved' : ''} ${t.id === S.active ? 'active' : ''}" data-tid="${t.id}">
        <div class="loc"><a data-act="goto">${lineLabel(t)}</a><span class="stale" ${S.stale.has(t.id) ? '' : 'hidden'} title="The quoted text is no longer in the document">outdated</span>
          <span class="spacer"></span>${t.resolved ? '<span class="pill dim">resolved</span>' : ''}</div>
        ${t.quote ? `<div class="quote">${esc(t.quote)}</div>` : ''}
        ${t.comments
          .map(
            (c) => `<div class="cmt" data-cid="${c.id}"><div class="who"><b>${esc(c.author)}</b><time title="${esc(new Date(c.created).toLocaleString())}">${ago(c.created)}</time>
              <button class="x" data-act="del-comment" title="Delete comment">✕</button></div><div class="body">${fmtBody(c.body)}</div></div>`,
          )
          .join('')}
        ${
          S.replying === t.id
            ? `<textarea class="input" data-draft="reply:${t.id}" placeholder="Reply…"></textarea>
               <div class="actions"><span class="spacer"></span><button class="btn small ghost" data-act="cancel-reply">Cancel</button><button class="btn small primary" data-act="reply">Reply</button></div>`
            : `<button class="reply-stub" data-act="open-reply">Reply…</button>`
        }
        <div class="actions"><button class="btn small" data-act="resolve">${t.resolved ? 'Reopen' : 'Resolve'}</button><span class="spacer"></span>
          <button class="btn small ghost danger" data-act="del-thread">Delete</button></div>
      </div>`,
    )
    .join('');

  const empty = !list.length && !S.pending
    ? `<div class="empty">${S.filter === 'resolved' ? 'Nothing resolved yet.' : 'No comments yet.'}<br>Select text, or hover a block and click <b>+</b>, to start a thread.${
        S.view === 'rendered' ? '' : ''
      }</div>`
    : '';

  rail.innerHTML = `<div class="rail-head"><h3>Comments</h3>
      <button class="btn small ghost" data-act="copy-comments" ${open.length ? '' : 'disabled'} title="Copy open comments as markdown (agent-ready)">Copy open</button>
      ${narrow() ? '<button class="icon-btn" data-act="close-rail" aria-label="Close">✕</button>' : ''}</div>
    <div class="seg">${['open', 'resolved', 'all']
      .map((f) => `<button data-filter="${f}" class="${S.filter === f ? 'on' : ''}">${f[0].toUpperCase() + f.slice(1)} ${counts[f]}</button>`)
      .join('')}</div>
    ${composer}${cards}${empty}`;

  for (const ta of $$('textarea[data-draft]', rail)) if (drafts[ta.dataset.draft]) ta.value = drafts[ta.dataset.draft];
  const f = focused ? $(`textarea[data-draft="${focused}"]`, rail) : null;
  f?.focus();
}

function startComposer(p) {
  S.pending = p;
  S.active = null;
  S.filter = S.filter === 'resolved' ? 'open' : S.filter;
  setRail(true);
  renderRail();
  paintAnchors();
  flash(blockFor(p));
  const ta = $('textarea[data-draft="new"]', rail);
  ta?.focus();
  ta?.scrollIntoView({ block: 'nearest' });
}

async function mutate(path, method, body) {
  try {
    S.threads = await api(`/api/docs/${encodeURIComponent(S.doc.id)}${path}`, { method, body });
  } catch (err) {
    toast(`Failed: ${err.message}`);
    return false;
  }
  renderRail();
  paintAnchors();
  return true;
}

rail.addEventListener('click', async (e) => {
  const f = e.target.closest('[data-filter]');
  if (f) {
    S.filter = f.dataset.filter;
    renderRail();
    return;
  }
  const btn = e.target.closest('[data-act]');
  const card = e.target.closest('.card[data-tid]');
  const tid = card?.dataset.tid;
  const act = btn?.dataset.act;

  if (!act) {
    if (card && !e.target.closest('textarea,a,button')) activate(tid);
    return;
  }
  switch (act) {
    case 'copy-comments':
      copyComments();
      break;
    case 'close-rail':
      setRail(false);
      break;
    case 'goto':
      activate(tid);
      break;
    case 'goto-pending': {
      const el = blockFor(S.pending);
      el?.scrollIntoView({ behavior: 'smooth', block: 'center' });
      flash(el);
      break;
    }
    case 'cancel':
      S.pending = null;
      renderRail();
      paintAnchors();
      break;
    case 'create': {
      const body = $('textarea[data-draft="new"]', rail).value.trim();
      if (!body) return;
      const { line, lineEnd, quote } = S.pending;
      $('textarea[data-draft="new"]', rail).value = '';
      S.pending = null;
      if (S.filter === 'resolved') S.filter = 'open';
      await mutate('/threads', 'POST', { line, lineEnd, quote, body });
      refreshDocs();
      break;
    }
    case 'open-reply':
      S.replying = tid;
      renderRail();
      $(`textarea[data-draft="reply:${tid}"]`, rail)?.focus();
      break;
    case 'cancel-reply':
      S.replying = null;
      renderRail();
      break;
    case 'reply': {
      const ta = $(`textarea[data-draft="reply:${tid}"]`, rail);
      const body = ta.value.trim();
      if (!body) return;
      ta.value = '';
      S.replying = null;
      await mutate(`/threads/${tid}/comments`, 'POST', { body });
      break;
    }
    case 'resolve': {
      const t = S.threads.find((x) => x.id === tid);
      if (S.active === tid) S.active = null;
      await mutate(`/threads/${tid}`, 'PATCH', { resolved: !t.resolved });
      refreshDocs();
      break;
    }
    case 'del-thread':
      if (confirm('Delete this thread?')) {
        await mutate(`/threads/${tid}`, 'DELETE');
        refreshDocs();
      }
      break;
    case 'del-comment': {
      const cid = e.target.closest('.cmt').dataset.cid;
      if (confirm('Delete this comment?')) {
        await mutate(`/threads/${tid}/comments/${cid}`, 'DELETE');
        refreshDocs();
      }
      break;
    }
  }
});

rail.addEventListener('keydown', (e) => {
  const ta = e.target.closest('textarea[data-draft]');
  if (!ta) return;
  if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
    e.preventDefault();
    ta.closest('.card').querySelector('.btn.primary')?.click();
  } else if (e.key === 'Escape') {
    ta.closest('.card').querySelector('[data-act="cancel"],[data-act="cancel-reply"]')?.click();
  }
});

async function refreshDocs() {
  S.docs = await api('/api/docs');
  if (S.doc && !S.docs.some((d) => d.id === S.doc.id)) {
    // deleted (here or on another device) or gone from disk
    history.replaceState(null, '', '/');
    toast('Document was removed');
    return showIndex();
  }
  if (S.doc) renderToc();
  else renderIndex();
}

/* ---------------- creating comments from the document ---------------- */

const gutter = $('#gutter-add');
const selBtn = $('#sel-add');
const elOf = (n) => (n.nodeType === 1 ? n : n.parentElement);

document.addEventListener('mousemove', (e) => {
  const art = $('#article');
  if (!art || e.target === gutter) return;
  const el = e.target.closest?.('[data-line]');
  if (!el || !art.contains(el)) {
    if (!e.target.closest?.('#main')) gutter.hidden = true;
    return;
  }
  S.hoverBlock = el;
  const r = el.getBoundingClientRect();
  const ar = art.getBoundingClientRect();
  gutter.style.top = `${r.top + scrollY + Math.min(r.height / 2 - 12, 2)}px`;
  gutter.style.left = `${ar.left + scrollX - 38}px`;
  gutter.hidden = false;
});

gutter.addEventListener('click', () => {
  const el = S.hoverBlock;
  if (!el) return;
  startComposer({ line: +el.dataset.line, lineEnd: +el.dataset.lineEnd, quote: '' });
});

function checkSelection() {
  const art = $('#article');
  const sel = getSelection();
  if (!art || !sel.rangeCount || sel.isCollapsed) {
    selBtn.hidden = true;
    return;
  }
  const r = sel.getRangeAt(0);
  const text = sel.toString().trim();
  if (!text || !art.contains(r.commonAncestorContainer)) {
    selBtn.hidden = true;
    return;
  }
  S.selection = { range: r.cloneRange(), text };
  const rect = r.getBoundingClientRect();
  const left = Math.min(Math.max(rect.left + rect.width / 2 - 45, 8), innerWidth - 110);
  selBtn.style.left = `${left + scrollX}px`;
  selBtn.style.top = `${rect.bottom + scrollY + 8}px`;
  selBtn.hidden = false;
}
document.addEventListener('mouseup', () => setTimeout(checkSelection, 0));
let selTimer;
document.addEventListener('selectionchange', () => {
  clearTimeout(selTimer);
  selTimer = setTimeout(checkSelection, 300);
});

selBtn.addEventListener('mousedown', (e) => e.preventDefault());
selBtn.addEventListener('click', () => {
  const { range, text } = S.selection || {};
  if (!range) return;
  const startEl = elOf(range.startContainer).closest('[data-line]');
  const endEl = elOf(range.endContainer).closest('[data-line]');
  const line = +(startEl?.dataset.line || endEl?.dataset.line || 1);
  const lineEnd = Math.max(+(endEl?.dataset.lineEnd || line), line);
  selBtn.hidden = true;
  getSelection().removeAllRanges();
  startComposer({ line, lineEnd, quote: text.slice(0, 600), range });
});

/* ---------------- document clicks & chrome ---------------- */

main.addEventListener('click', async (e) => {
  const act = e.target.closest('[data-act]')?.dataset.act;
  if (!S.doc) {
    // index: bulk select
    if (act === 'select-start') return setSelecting(true);
    if (act === 'select-cancel') return setSelecting(false);
    if (act === 'select-all') {
      if (S.selected.size === S.docs.length) S.selected.clear();
      else for (const d of S.docs) S.selected.add(d.id);
      return renderIndex();
    }
    if (act === 'select-delete') {
      if (await deleteDocs([...S.selected])) setSelecting(false);
      return;
    }
    const card = S.selecting && e.target.closest('.doc-card');
    if (!card) return;
    e.preventDefault(); // don't navigate while selecting
    const id = card.dataset.id;
    const on = !S.selected.has(id);
    const ids = S.docs.map((d) => d.id);
    const [a, b] = [ids.indexOf(S.lastPick), ids.indexOf(id)];
    const range = e.shiftKey && a >= 0 ? ids.slice(Math.min(a, b), Math.max(a, b) + 1) : [id];
    for (const x of range) on ? S.selected.add(x) : S.selected.delete(x);
    S.lastPick = id;
    renderIndex();
    return;
  }
  if (act === 'del-doc') {
    // the server's "docs" event may already have moved us to the index
    if ((await deleteDocs([S.doc.id])) && location.pathname !== '/') {
      history.pushState(null, '', '/');
      route();
    }
    return;
  }
  if (act === 'copy-code') {
    copy($('pre', e.target.closest('.code-block')).textContent, 'Code copied');
    return;
  }
  if (act === 'mm-src') {
    e.target.closest('.mermaid-block').classList.toggle('show-src');
    return;
  }
  if (act === 'mm-copy') {
    copy($('.mermaid-src', e.target.closest('.mermaid-block')).textContent, 'Diagram source copied');
    return;
  }
  if (e.target.closest('.doc-head .path')) {
    copy(S.doc.path, 'Path copied');
    return;
  }
  if (!getSelection().isCollapsed || e.target.closest('a,button,summary')) return;
  const el = e.target.closest('.has-thread');
  if (!el) return;
  const tid = [...S.anchors].find(([, a]) => a === el)?.[0];
  if (!tid) return;
  setRail(true);
  if (S.filter !== 'all' && S.threads.find((t) => t.id === tid)?.resolved !== (S.filter === 'resolved')) {
    S.filter = 'all';
    renderRail();
  }
  activate(tid, { scrollDoc: false, scrollCard: true });
});

$('#rail-toggle').addEventListener('click', () => setRail(!S.railOpen));
$('#toc-toggle').addEventListener('click', () => toc.classList.toggle('open'));
$('#theme-toggle').addEventListener('click', () => {
  const t = document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark';
  document.documentElement.dataset.theme = t;
  try {
    localStorage.setItem('marginalia.theme', t);
  } catch {}
});
$('#view-toggle').addEventListener('click', async () => {
  S.view = S.view === 'source' ? 'rendered' : 'source';
  $('#view-toggle').textContent = S.view === 'source' ? 'Rendered' : 'Source';
  await renderBody();
});
async function copyComments() {
  const md = await api(`/api/docs/${encodeURIComponent(S.doc.id)}/comments.md`);
  if (!md.trim()) return toast('No open comments');
  copy(md, `Copied ${S.threads.filter((t) => !t.resolved).length} open thread(s) as markdown`);
}
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && !e.target.closest('textarea')) {
    selBtn.hidden = true;
    toc.classList.remove('open');
    if (!S.doc && S.selecting) setSelecting(false);
    if (S.active) {
      S.active = null;
      renderRail();
      paintAnchors();
    }
  }
});
let wasNarrow = narrow();
addEventListener('resize', () => {
  if (narrow() !== wasNarrow) {
    wasNarrow = narrow();
    setRail(!wasNarrow);
    if (S.doc) renderRail();
  }
});

/* ---------------- live updates ---------------- */

function connect() {
  const es = new EventSource('/api/events');
  const live = $('#live');
  es.onopen = () => live.classList.add('on');
  es.onerror = () => live.classList.remove('on');
  es.onmessage = async ({ data }) => {
    if (data === 'docs') {
      refreshDocs();
    } else if (S.doc && data === `doc:${S.doc.id}`) {
      await openDoc(S.doc.id, { keepScroll: true });
      toast('Reloaded from disk');
    } else if (S.doc && data === `comments:${S.doc.id}`) {
      S.threads = await api(`/api/docs/${encodeURIComponent(S.doc.id)}/threads`);
      renderRail();
      paintAnchors();
    } else if (data.startsWith('comments:')) {
      refreshDocs();
    }
  };
}

api('/api/me').then((m) => (S.me = m.name));
connect();
route();
