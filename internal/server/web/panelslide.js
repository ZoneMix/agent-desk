// Sliding a chat's side panel (chatpanel.js) in and out beside the chat
// panes. Beside the chats, its column grows or shrinks while the panel
// keeps its open width, so the chats give way smoothly and nothing in the
// panel reflows; on a phone it slides over them.
import { isPhone } from './menus.js';
import { animate, ms } from './panelmotion.js';

export const WIDTH_MIN = 300; // the panel is never narrower
export const MAIN_MIN = 360; // nor does it leave a chat narrower than this

// root: the panel. isOpen(): whether it shows. width(): its chosen width.
export function createPanelSlide(root, { isOpen, width }) {
  let wasOpen = false; // open at the last mount; a change slides
  let away = null; // the timer that ends a slide

  // The panel's width once open: its own, or less so each chat keeps MAIN_MIN.
  function openWidth(box) {
    const most = box.clientWidth - MAIN_MIN * (box.classList.contains('split') ? 2 : 1);
    return Math.min(width(), Math.max(WIDTH_MIN, most));
  }

  // After a slide: a closed panel leaves the page.
  function endSlide(box) {
    clearTimeout(away);
    away = null;
    box.classList.remove('panel-sliding');
    root.style.minWidth = '';
    if (!isOpen()) root.remove();
  }

  // Slide the panel in (opening) or out.
  function slide(box, opening) {
    const d = ms('--dur-slow');
    clearTimeout(away);
    if (!d) { endSlide(box); return; }
    if (isPhone()) {
      const off = { transform: 'translateX(100%)' };
      const shown = { transform: 'none' };
      // Sliding away, it holds its last frame until it leaves the page.
      animate(root, opening ? [off, shown] : [shown, off], '--dur-slow', !opening)
        .then((held) => { if (held) { endSlide(box); held.cancel(); } });
    } else {
      root.style.minWidth = `${opening ? openWidth(box) : root.offsetWidth}px`;
      box.classList.add('panel-sliding');
    }
    away = setTimeout(() => endSlide(box), d);
  }

  // Put the panel beside the panes in box, or take it away when closed.
  function place(box) {
    const on = isOpen();
    if (on) {
      if (root.parentElement !== box) box.append(root);
      if (!wasOpen) slide(box, true);
      box.classList.add('with-panel');
    } else if (wasOpen) {
      if (root.parentElement !== box) box.append(root); // the redraw around it just took it out
      slide(box, false);
      box.classList.remove('with-panel');
    } else if (away) {
      if (root.parentElement !== box) box.append(root); // still sliding out
    } else {
      box.classList.remove('with-panel');
      root.remove();
    }
    wasOpen = on;
  }

  return { place };
}
