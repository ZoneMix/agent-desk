// The message box's own keys. Up in an empty box first takes back the newest
// queued message to edit (queue.js: the engine moves it into the draft and
// the pane puts it in the box); then Up and Down walk through earlier
// prompts and esc restores the draft (history.js). Tab takes the suggestion,
// Enter sends, shift+tab cycles the mode. "/" is typed like any other
// character; slashcomplete.js lists the commands it can start.
// Keys history uses stop here, so they never reach menus or prompt answers.
const plain = (e) => !(e.altKey || e.metaKey || e.ctrlKey || e.shiftKey);

// refresh(): resize the box and redraw around it.
export function wireComposerKeys(input, { history, outbox, memory, suggestion, refresh, submit, slash, cycleMode }) {
  const fill = (text) => { input.value = text; refresh(); };

  input.addEventListener('input', () => {
    history.onInput();
    refresh();
    if (!history.browsing()) memory.draft();
  });

  input.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowUp' && plain(e) && !input.value && !history.browsing()) {
      // The pane puts it in the box once the engine answers (queue.js).
      if (outbox.pullLast()) {
        e.preventDefault();
        e.stopPropagation();
        return;
      }
    }
    if (history.onKey(e)) { e.preventDefault(); e.stopPropagation(); return; }
    // Tab in the empty box takes the suggestion, as in Claude Code.
    if (e.key === 'Tab' && !e.shiftKey && !input.value && suggestion.current()) {
      e.preventDefault();
      fill(suggestion.current());
      return;
    }
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); submit(); }
    if (e.key === 'Tab' && e.shiftKey && cycleMode()) e.preventDefault();
  });
}
