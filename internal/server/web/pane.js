// One chat pane: header (title, model, effort, mode, status, menu), the
// conversation, a live prompt card, and the composer with the same controls.
import { get, post } from './api.js';
import { createAttachments, registerPane, splitImages, takeImages, unregisterPane, wireImages, withImages } from './attach.js';
import { isBypass, turnOnBypass } from './bypass.js';
import { createHelperChip } from './helpers.js';
import { taskChip } from './tasks.js';
import { h, icon, toast } from './dom.js';
import { isPhone, popover } from './menus.js';
import { wireComposerKeys } from './composerkeys.js';
import { createBoxMemory, norm } from './drafts.js';
import { continueBanner } from './continuebanner.js';
import { createHistory, noteSent } from './history.js';
import { createJumpEnd } from './jumpend.js';
import { activeWork, divider, renderMessages, waitingCard, workingCard } from './messages.js';
import { shownState, waitingLabel } from './chatstate.js';
import { setToolsHidden, TOOLPREFS_EVENT, toolsHidden } from './toolprefs.js';
import { sliding } from './disclose.js';
import { createQueue, MAX_QUEUE } from './queue.js';
import { createResearch } from './research.js';
import { effortChip, modeChip, modelChip, openEffortMenu, openModeMenu, openModelMenu } from './modelmenu.js';
import { isFreeText, promptCard, promptContext } from './promptcard.js';
import { editInline, editingIn, renameChat, titleOf } from './rename.js';
import { createSuggestion } from './suggest.js';
import { createSlashComplete } from './slashcomplete.js';
import { openUsage, usageRing } from './usage.js';

const STATE = { blocked: 'Needs you', working: 'Working', done: 'Done', idle: 'Idle', error: 'Error' };
const STICK_PX = 140;
const JUMP_PX = 300; // a scroll up this far at once is a deliberate jump
const EARLIER_PX = 400; // this close to the top, earlier history loads
const END_PX = 64; // this close to the bottom counts as at the end (padding and late layout leave a few px)
const SLIDE_WAIT_MS = 220; // a redraw during a slide retries after this
const PENDING_MS = 60 * 1000; // a sent message's dim bubble waits this long for the transcript
const ATTACH = '__attach_image'; // the + menu's own item, not a slash command

// Where typing goes into text: digits there are text, never answers.
export const isTextField = (t) => t instanceof Element && (t.matches('input, textarea, select') || t.isContentEditable);

// opts (all optional), for a pane inside a project:
//   title(chat), subtitle(chat): header text in place of the chat's own
//   headExtra(): more header buttons; header: false hides the header
//   placeholder: the composer's text when the agent is free
//   name: how the agent is called in "... is working" (default: its folder)
//   embedded: drop Open beside and Archive from the menu
export function createPane(host, opts = {}) {
  const root = h('section', { class: `pane${opts.embedded ? ' embedded' : ''}` });
  const header = h('header', { class: 'pane-head', hidden: opts.header === false });
  const list = h('div', { class: 'messages' });
  const scroller = h('div', { class: 'scroller' }, list);
  // Never sideways: a drag-select or a resize can still nudge a clipped column.
  scroller.addEventListener('scroll', () => { if (scroller.scrollLeft) scroller.scrollLeft = 0; }, { passive: true });
  // While the chat sits at its end, it stays there when the box below grows
  // or shrinks (more lines typed, a queued message, an image), instead of
  // the last lines sliding under it and snapping back on the next update.
  // It asks where the end was against the old height, since a scroll event
  // can fire mid-resize and misreport it.
  let height = 0;
  const scrollerRO = new ResizeObserver(() => {
    const gap = scroller.scrollHeight - scroller.scrollTop - height;
    if (height && gap < END_PX) scroller.scrollTop = scroller.scrollHeight;
    height = scroller.clientHeight;
  });
  scrollerRO.observe(scroller);
  // Following the end: while the chat sits at its end, content that grows
  // after a draw (images loading, a long reply laid out) keeps it there, so a
  // chat opens at its end rather than short of it. Scrolling away, or opening
  // a folded run to read it, stops following until the end is reached again.
  // Only the person (or a jump such as find) stops it: growth below moves
  // the end without any scroll, and small corrections are not a choice.
  let followEnd = true;
  let lastTop = 0;
  const stopFollowing = () => { followEnd = false; };
  scroller.addEventListener('wheel', (e) => { if (e.deltaY < 0) stopFollowing(); }, { passive: true });
  scroller.addEventListener('touchmove', stopFollowing, { passive: true });
  scroller.addEventListener('pointerdown', (e) => { if (e.target === scroller) stopFollowing(); }); // its scroll bar
  scroller.addEventListener('keydown', (e) => { if (['ArrowUp', 'PageUp', 'Home'].includes(e.key)) stopFollowing(); });
  scroller.addEventListener('scroll', () => {
    if (scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < END_PX) followEnd = true;
    else if (lastTop - scroller.scrollTop > JUMP_PX) followEnd = false; // jumped up (find, a link)
    lastTop = scroller.scrollTop;
  }, { passive: true });
  list.addEventListener('click', (e) => { if (e.target.closest?.('summary, .tr-collapse')) followEnd = false; });
  const listRO = new ResizeObserver(() => { if (followEnd && !sliding()) scroller.scrollTop = scroller.scrollHeight; });
  listRO.observe(list);
  const footer = h('footer', { class: 'pane-foot' });
  const input = h('textarea', { rows: 1, placeholder: 'Message', spellcheck: 'true' });
  // Commands and skills as you type "/" (slashcomplete.js). Made before the
  // box's other keys are wired, so its keys come first.
  const slashBox = createSlashComplete({ input, key: () => key, changed: () => { autosize(); memory.draft(); } });
  // The box stays in the page for the pane's life: moving it would drop
  // focus each time live updates redraw the bar around it.
  const queueBox = h('div', { class: 'queue', hidden: true });
  const bar = h('div', { class: 'composer-bar' });
  const bypassNote = h('div', { class: 'bypass-note', hidden: true }, icon('shield', 'icon tiny'), 'Bypass permissions on');
  const attachments = createAttachments(() => { memory.chips(); renderFooter(); });
  const fileInput = h('input', { type: 'file', accept: 'image/*', multiple: true, hidden: true });
  const composer = h('div', { class: 'composer' }, bypassNote, attachments.root, slashBox.root, bar, fileInput);
  const jumpEnd = createJumpEnd(scroller, list); // the arrow to the end while scrolled up (jumpend.js)
  root.append(header, scroller, jumpEnd.root, footer);

  let key = null;
  let messages = [];
  let pending = [];
  let size = -1;
  let moreHistory = false; // the engine holds earlier messages than these
  let loadingEarlier = false;
  let notice = null;
  // The helpers chip opens the side panel on Helpers (host.openPanel).
  const helperChip = createHelperChip(() => renderHeader(), () => host.openPanel?.(api, 'helpers'));
  // The header's state; finished with helpers still running reads as waiting.
  const statePill = (c) => {
    const s = shownState(c);
    return h('span', { class: `pill ${s}` }, h('span', { class: 'dot' }), s === 'waiting' ? waitingLabel(c) : STATE[s] ?? s);
  };
  // The box survives a relaunch, per chat, kept by the engine (drafts.js);
  // Up and Down recall earlier prompts (history.js).
  let draftFailed = false; // one report per run of failed saves, not one per key
  const memory = createBoxMemory({
    input, attachments, key: () => key,
    load: (k) => get('/api/draft', { key: k }).catch((err) => { toast(`The saved draft could not be loaded: ${err.message}`, 'error'); return null; }),
    save: (k, box) => post('/api/draft', { key: k, ...box }).then(() => { draftFailed = false; return true; }, (err) => {
      if (!draftFailed) toast(`The draft was not saved: ${err.message}`, 'error');
      draftFailed = true;
      return false;
    }),
    filled: () => { autosize(); renderSuggestion(); },
  });
  const history = createHistory({ input, key: () => key, messages: () => messages, onShow: () => { autosize(); renderSuggestion(); }, onStart: () => memory.flush() });
  // Queued messages: the engine keeps and sends them (queue.js shows them).
  const outbox = createQueue({
    key: () => key, chat: () => chat(), interrupt,
    call: (path, body) => post(path, body).catch((err) => { toast(err.message, 'error'); return null; }),
    pending: (text, on) => {
      pending = on ? [...pending, { kind: 'user', text, pending: true, at: Date.now() }] : pending.filter((p) => p.text !== text);
      renderList(on);
    },
    beforeEdit: () => memory.flush(),
    edit: (text) => editQueued(text),
  });

  // A queued message taken back (a click on it, or Up in the empty box):
  // its text goes after anything already typed, a blank line between, its
  // images become chips again, and the caret waits at the end.
  function editQueued(message) {
    const { text, images } = splitImages(message);
    const typed = input.value.trimEnd();
    input.value = typed && text ? `${typed}\n\n${text}` : typed || text;
    const have = new Set(attachments.ready().map((c) => c.name));
    images.filter((img) => !have.has(img.name)).forEach((img) => attachments.addUploaded(img));
    autosize();
    input.focus();
    input.setSelectionRange(input.value.length, input.value.length);
    input.scrollTop = input.scrollHeight;
    memory.draft(true);
    renderSuggestion();
  }

  const chat = () => (key ? host.chat(key) : null);
  const isAgent = () => chat()?.kind === 'agent' || Boolean(key?.startsWith('agent:') || key?.startsWith('acp:'));
  const isAcp = () => chat()?.transport === 'acp' || Boolean(key?.startsWith('acp:'));
  const near = () => scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < STICK_PX;

  async function act(path, body, done) {
    try {
      const out = await post(path, { key, ...body });
      if (done) toast(done);
      return out;
    } catch (err) {
      toast(err.message, 'error');
      return null;
    }
  }

  const modelMenu = (anchor, above) => openModelMenu(anchor, chat(), act, { above });
  const effortMenu = (anchor, above) => openEffortMenu(anchor, chat(), act, { above });
  // A restart in bypass mode gives the agent a new key; host.rekey follows it
  // (inside a project, the project's own state moves the pane instead).
  const bypass = () => turnOnBypass(key, chat(), (next) => host.rekey?.(api, next));
  const modeMenu = (anchor, above) => openModeMenu(anchor, chat(), act, { above, onBypass: bypass });
  const usageMenu = (anchor) => openUsage(anchor, { key, chat, project: (id) => host.project?.(id) ?? null });
  // The + menu: attach an image, then the agent's skills and commands.
  async function slashMenu(anchor) {
    let items = [];
    try {
      items = (await get('/api/slash', { key })).items ?? [];
    } catch (err) {
      toast(err.message, 'error'); // the image item still works
    }
    const attach = { label: 'Attach image', detail: 'PNG, JPEG, GIF or WebP', value: ATTACH };
    popover(anchor, [attach, ...(items.length ? [{ divider: true }] : []), ...items.map((s) => ({ label: s.Command, detail: s.Description, value: s.Command }))],
      (it) => {
        if (it.value === ATTACH) { fileInput.click(); return; }
        input.value = `${it.value} `;
        autosize();
        input.focus();
      },
      { title: 'Skills and commands', filter: true, above: true });
  }
  function moreMenu(anchor) {
    const c = chat();
    const items = [
      ...(isAgent() && !isAcp() ? [
        ...(host.openPanel ? [{ label: 'Live Rex view', value: 'live-rex' }] : []),
        { label: 'Show in Rex', value: 'reveal' },
      ] : []),
      ...(canRename() ? [{ label: 'Rename…', value: 'rename' }, { label: 'Reset name', detail: 'Back to the automatic name', value: 'reset-name' }] : []),
      ...(key ? [{ label: toolsHidden(key) ? 'Show tool activity' : 'Hide tool activity', detail: 'Just this chat', value: 'toggle-tools' }] : []),
      ...(opts.embedded ? [] : [
        ...(isPhone() ? [] : [{ label: 'Open beside', value: 'beside' }]), // a phone shows one pane
        { divider: true },
        { label: c?.archived ? 'Unarchive' : 'Archive', value: 'archive' },
        ...(isAgent() ? [{ label: 'Archive and stop', value: 'archive-stop' }, { label: 'Stop agent', value: 'stop', danger: true }] : []),
      ]),
    ];
    popover(anchor, items, (it) => {
      if (it.value === 'live-rex') host.openPanel?.(api, 'rex');
      else if (it.value === 'rename') setTimeout(startRename, 0); // after the menu closes and gives focus back
      else if (it.value === 'reset-name') renameChat(key, '');
      else if (it.value === 'toggle-tools') setToolsHidden(key, !toolsHidden(key));
      else host.chatAction(key, it.value, api);
    }, { align: 'right' });
  }

  // A pane showing its chat's own title (not a project's name) can rename it.
  const canRename = () => Boolean(key && chat() && !opts.title && opts.header !== false);
  function startRename() {
    if (canRename()) editInline(header.querySelector('h1'), titleOf(chat()), (v) => renameChat(key, v));
  }

  function renderHeader() {
    if (editingIn(header)) return; // keep the name being typed
    const c = chat();
    const extra = [...(opts.headExtra?.() ?? []), ...(host.headExtra?.(api) ?? [])];
    if (!c) {
      header.replaceChildren(h('div', { class: 'head-main' }, h('h1', {}, opts.title?.(null) ?? (key ? 'Session ended' : 'Agent Desk'))),
        ...(extra.length ? [h('div', { class: 'head-side' }, extra)] : []));
      return;
    }
    const shortBranch = (b) => b.replace(/^agentdesk\//, '');
    const controls = c.kind === 'agent'
      ? [modelChip(c, (e) => modelMenu(e.currentTarget)), effortChip(c, (e) => effortMenu(e.currentTarget)), modeChip(c, (e) => modeMenu(e.currentTarget), 'head-mode')].filter(Boolean)
      : [h('span', { class: 'sub' }, 'Claude Desktop, read-only')];
    header.replaceChildren(
      h('div', { class: 'head-main' }, h('h1', { title: canRename() ? `${c.cwd}\nDouble-click to rename` : c.cwd, ondblclick: canRename() ? startRename : null }, opts.title?.(c) ?? titleOf(c)),
        h('div', { class: 'head-sub' }, controls,
          c.worktreeBranch ? h('span', { class: 'tag-pill tag-wt', title: `Git worktree branch: ${c.worktreeBranch}` }, `Worktree: ${shortBranch(c.worktreeBranch)}`) : null,
          h('span', { class: 'sub' }, opts.subtitle?.(c) ?? c.project))),
      // Helpers, tasks, ACP badge, state, the side panel, then the menu.
      h('div', { class: 'head-side' },
        helperChip(c),
        taskChip(c, () => host.openPanel?.(api, 'tasks')),
        c.transport === 'acp' ? h('span', { class: 'tag-pill tag-acp', title: c.dormant ? 'Saved ACP session (resumes on send)' : 'Native ACP session' }, c.dormant ? 'ACP (saved)' : 'ACP') : null,
        c.kind === 'agent' ? statePill(c) : null,
        extra,
        h('button', { type: 'button', class: 'icon-btn', title: 'More', onclick: (e) => moreMenu(e.currentTarget) }, icon('more')),
        host.canClose() ? h('button', { type: 'button', class: 'icon-btn', title: 'Close pane', onclick: () => host.closePane(api) }, icon('close')) : null));
  }

  // "Type something." opens a one-line box in the card. The draft lives here
  // so a redraw keeps what you typed; Enter answers with it, esc closes it.
  let freeDraft = null; // { n, text }
  function openFree(n) {
    freeDraft = { n, text: freeDraft?.n === n ? freeDraft.text : '' };
    drawn = null;
    renderList();
    list.querySelector('.pc-free-input')?.focus();
  }
  const free = () => ({
    draft: freeDraft,
    onOpen: openFree,
    onInput: (text) => { if (freeDraft) freeDraft.text = text; },
    onClose: () => { freeDraft = null; drawn = null; renderList(); },
    onSubmit: async (n, text) => {
      if (!text.trim()) return;
      if (await act('/api/answer', { n, text: text.trim() })) { freeDraft = null; drawn = null; renderList(); }
    },
  });

  // Live updates arrive every few seconds. Redraw only when something shown
  // changed, so a text selection, an open lightbox or a scroll position
  // survive while the agent is quiet.
  let drawn = null;
  let hidThought = { key: null, at: -1 }; // the thinking the Working line showed at the last draw
  let held = null; // a redraw waiting for a tool output to finish sliding
  function renderList(forceBottom = false) {
    if (!forceBottom && sliding()) {
      clearTimeout(held);
      held = setTimeout(() => renderList(), SLIDE_WAIT_MS);
      return;
    }
    const stick = forceBottom || near();
    const c = chat();
    const seen = new Set(messages.filter((m) => m.kind === 'user').slice(-10).map((m) => norm(m.text)));
    // A dim bubble goes once the transcript has it, or after PENDING_MS
    // (the transcript may word it differently, as with images).
    const left = pending.filter((p) => !seen.has(norm(p.text)) && Date.now() - (p.at ?? Date.now()) < PENDING_MS);
    if (left.length !== pending.length) pending = left;
    const sig = [key, c?.state, c?.prompt ? JSON.stringify(c.prompt) : '', c?.model, c?.effort, c?.helpers];
    if (!forceBottom && drawn && drawn.messages === messages && drawn.pending === pending && drawn.sig.every((v, i) => v === sig[i])) return;
    drawn = { messages, pending, sig };
    const live = [];
    if (!c?.prompt) freeDraft = null;
    const isWorking = !c?.prompt && c?.state === 'working';
    const work = isWorking ? activeWork(messages) : null;
    if (c?.prompt) live.push(promptCard(c, { ...promptContext(c, messages), onAnswer: (n) => act('/api/answer', { n }, null), free: free() }));
    else if (c?.state === 'working') {
      const hideTools = toolsHidden(key);
      live.push(workingCard(interrupt, {
        doing: hideTools ? work.doing : '',
        thoughts: work.thoughts,
        tools: hideTools ? work.tools : [],
        chatKey: key,
      }));
    } else if (shownState(c) === 'waiting') live.push(waitingCard(c, () => host.openPanel?.(api, 'helpers')));
    const intro = !key ? h('div', { class: 'empty' }, h('p', {}, 'Pick a chat on the left, or start a new one.')) : null;
    const earlier = moreHistory ? h('div', { class: 'earlier' }, h('button', { type: 'button', class: 'link', disabled: loadingEarlier, onclick: () => loadEarlier() }, loadingEarlier ? 'Loading earlier messages…' : 'Show earlier messages')) : null;
    // The active turn's thinking (and hidden tools) live under the Working dropdown
    // while the agent works, then fade back in as one unified Thinking dropdown.
    const hideFrom = work ? work.start : -1;
    const revealFrom = hideFrom < 0 && hidThought.key === key ? hidThought.at : -1;
    hidThought = { key, at: hideFrom };
    list.replaceChildren(...[earlier, divider(c, messages[0]?.ts), ...renderMessages([...messages, ...pending], c, { hideFrom, revealFrom }), ...live, intro].filter(Boolean));
    if (stick) scroller.scrollTop = scroller.scrollHeight;
  }

  // Hiding or showing tool activity redraws the chat it belongs to.
  const onToolPrefs = (e) => {
    if (key && e.detail?.chatKey === key && list.isConnected) { drawn = null; renderList(); }
  };
  window.addEventListener(TOOLPREFS_EVENT, onToolPrefs);

  // Earlier history: scrolling near the top (or the button there) asks the
  // engine for more; the view stays on what was on screen as it fills in.
  async function loadEarlier() {
    if (!key || !moreHistory || loadingEarlier) return;
    const k = key;
    loadingEarlier = true;
    drawn = null;
    renderList();
    const before = { height: scroller.scrollHeight, top: scroller.scrollTop };
    try {
      const data = await get('/api/messages', { key: k, earlier: 1 });
      if (k !== key) return;
      size = data.size;
      moreHistory = Boolean(data.more);
      messages = data.messages ?? [];
    } catch (err) {
      toast(err.message, 'error');
    } finally {
      loadingEarlier = false;
    }
    if (k !== key) return;
    drawn = null;
    renderList();
    scroller.scrollTop = before.top + (scroller.scrollHeight - before.height);
  }
  scroller.addEventListener('scroll', () => { if (moreHistory && !loadingEarlier && scroller.scrollTop < EARLIER_PX) loadEarlier(); }, { passive: true });

  function applyDelta(d) {
    if (!d || d.key !== key) return false;
    if (size === d.size) return true;
    if (size !== d.baseRev || typeof d.from !== 'number' || d.from < 0 || d.from > messages.length) {
      return false;
    }
    messages = [...messages.slice(0, d.from), ...(d.messages ?? [])];
    size = d.size;
    renderList();
    return true;
  }

  async function loadMessages(force) {
    const c = chat();
    if (!key || (!force && c && c.size === size)) return;
    if (!force && !c && size !== -1) return; // a closed conversation does not change
    try {
      const data = await get('/api/messages', { key });
      const first = size === -1;
      size = data.size;
      moreHistory = Boolean(data.more);
      messages = data.messages ?? [];
      renderList(first);
    } catch (err) {
      if (!/no conversation/.test(err.message)) toast(err.message, 'error');
      renderList(true);
    }
  }

  function autosize() {
    input.style.height = 'auto';
    // Not laid out yet (a pane being built): keep the natural height.
    if (input.scrollHeight) input.style.height = `${Math.min(input.scrollHeight, 220)}px`;
    slashBox.sync(); // the command highlight follows text set from code too
  }

  function placeholder(c) {
    if (!c.inPane) return 'This agent is not at its prompt right now';
    if (c.state === 'working') return `${opts.name ?? c.project} is working. Enter queues your message`;
    if (c.prompt) return 'Answer above, or type to queue a message';
    return opts.placeholder ?? (c.frontDesk ? 'Ask the Front Desk' : 'Message');
  }

  function renderFooter() {
    const c = chat();
    if (!c) { footer.replaceChildren(); return; }
    if (c.kind === 'desktop') {
      footer.replaceChildren(continueBanner(c, act, () => renderFooter())); // Continue in Rex (continuebanner.js)
      return;
    }
    input.placeholder = placeholder(c);
    const busy = c.state === 'working';
    const send = busy
      ? h('button', { type: 'button', class: 'send stop', title: 'Stop (esc)', onclick: interrupt }, icon('stop', 'icon'))
      : h('button', { type: 'button', class: 'send', title: 'Send (enter)', onclick: submit }, icon('up', 'icon'));
    bypassNote.hidden = !isBypass(c);
    composer.classList.toggle('bypass', isBypass(c));
    renderSuggestion();
    bar.replaceChildren(
      h('button', { type: 'button', class: 'icon-btn', title: 'Skills and commands (/)', onclick: (e) => slashMenu(e.currentTarget) }, icon('plus')),
      ...[
        modelChip(c, (e) => modelMenu(e.currentTarget, true), 'small'),
        effortChip(c, (e) => effortMenu(e.currentTarget, true), 'small'),
        modeChip(c, (e) => modeMenu(e.currentTarget, true), 'small'),
        research.chip(c), // deep research, when the chat has that skill (research.js)
      ].filter(Boolean),
      h('span', { class: 'spacer' }), usageRing(c, usageMenu) ?? '', send); // no ring yet: nothing, not "null"
    if (footer.firstChild !== queueBox || footer.lastChild !== composer) { footer.replaceChildren(queueBox, suggestion.root, composer); autosize(); }
    outbox.render(queueBox); // in the page, so its list can keep its scroll
  }

  const research = createResearch({ key: () => key, changed: () => renderFooter() });

  // The suggested next prompt: Send goes through submit like typed text.
  const suggestion = createSuggestion({
    send: (text) => { input.value = text; submit(); },
    edit: (text) => { input.value = text; autosize(); renderSuggestion(); input.focus(); },
  });
  function renderSuggestion() { suggestion.render(chat(), !input.value.trim()); }

  // Images go with the text as [Image: path] lines. Every message goes
  // through the engine's queue: it is sent at once when the agent is at its
  // prompt, or waits. The box keeps the text and images until the engine
  // has saved it, so a failure or a reload loses nothing.
  let submitting = false; // a second Enter while the first is on its way adds nothing
  async function submit() {
    const c = chat();
    const text = input.value;
    const images = attachments.ready();
    if (!c || submitting || (!text.trim() && !images.length)) return;
    if (attachments.busy()) { toast('Wait for the images to finish uploading.', 'error'); return; }
    const full = research.apply(c, withImages(text, images)); // the deep-research command goes first while it is on
    if (outbox.full()) {
      toast(`Up to ${MAX_QUEUE} messages can wait in the queue.`, 'error');
      return;
    }
    const at = key;
    submitting = true;
    const out = await outbox.add(full).finally(() => { submitting = false; });
    if (!out || key !== at) return;
    history.reset();
    noteSent(at, text);
    if (input.value === text) input.value = ''; // anything typed since stays
    attachments.clear();
    autosize();
    memory.draft(true);
    renderFooter();
  }

  wireImages({ root, input, fileInput, attachments, ready: () => Boolean(key) });

  function interrupt() {
    if (chat()?.state === 'working') act('/api/key', { name: 'escape' }, 'Interrupted.');
  }

  wireComposerKeys(input, {
    history, outbox, memory, suggestion, submit,
    refresh: () => { autosize(); renderSuggestion(); },
    slash: () => slashMenu(input),
    cycleMode: () => isAgent() && act('/api/key', { name: 'shift+tab' }, 'Switched permission mode.'),
  });

  function show(next) {
    history.settle();
    memory.flush(); // the chat being left keeps what was typed
    key = next;
    followEnd = true; // a chat opens at its end and stays there while it loads
    messages = [];
    moreHistory = false;
    pending = [];
    history.reset();
    memory.restore(next); // filled once the engine answers
    requestAnimationFrame(autosize); // once the box is laid out
    size = -1;
    freeDraft = null;
    takeImages(next).forEach((image) => attachments.addUploaded(image)); // taken while it was closed
    update();
    loadMessages(true);
  }

  function update() {
    outbox.sync(); // dim bubbles for queued messages on their way
    renderHeader();
    renderFooter();
    renderList();
    loadMessages(false);
  }

  // Keys for the active pane. 1 to 9 answer its prompt, but never from a
  // text field (a message may start with a digit), never with a modifier
  // held, and only within the prompt's options. Esc interrupts a working agent.
  function onKey(e) {
    const c = chat();
    const digit = /^[1-9]$/.test(e.key) && !e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey;
    const opt = digit ? c?.prompt?.options.find((o) => o.n === Number(e.key)) : null;
    if (opt && !isTextField(e.target) && !isTextField(document.activeElement)) {
      e.preventDefault();
      if (isFreeText(opt.label)) openFree(opt.n); else act('/api/answer', { n: opt.n });
      return true;
    }
    if (e.key === 'Escape' && c?.state === 'working') { interrupt(); return true; }
    return false;
  }

  // A strip under the header (for example, "the orchestrator is stopped").
  function setNotice(node) {
    notice?.remove();
    notice = node ?? null;
    if (notice) header.after(notice);
  }

  const api = {
    root, show, update, onKey, setNotice,
    key: () => key,
    attach: (image) => attachments.addUploaded(image),
    // Re-attaching a pane resets its scroll; show the latest again.
    scrollToEnd: () => { scroller.scrollTop = scroller.scrollHeight; },
    chatChanged: (k, delta) => { if (k === key && !applyDelta(delta)) loadMessages(true); },
    focus: () => input.focus(),
    setActive: (on) => root.classList.toggle('active', on),
    destroy: () => {
      clearTimeout(held);
      memory.flush();
      memory.destroy();
      jumpEnd.destroy();
      outbox.destroy();
      window.removeEventListener(TOOLPREFS_EVENT, onToolPrefs);
      scrollerRO.disconnect();
      listRO.disconnect();
      unregisterPane(api);
    },
  };
  root.addEventListener('mousedown', () => host.focusPane(api));
  registerPane(api);
  return api;
}
