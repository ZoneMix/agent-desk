// A round arrow just above the message box while the chat is scrolled up
// from its end. It fades in and out, and glides the chat to its end.
import { h, svgEl } from './dom.js';

const SHOW_PX = 240; // this far above the end shows the button
const ARROW = ['M12 5v14', 'M6 13l6 6 6-6'];

// No glide when the user asks for less motion, or in terminal-browser (each frame costs CPU there).
const still = () => matchMedia('(prefers-reduced-motion: reduce)').matches || document.documentElement.classList.contains('tb');

function arrow() {
  const svg = svgEl('svg', { viewBox: '0 0 24 24', class: 'icon', 'aria-hidden': 'true' });
  for (const d of ARROW) svg.append(svgEl('path', { d }));
  return svg;
}

// scroller: the chat's scrolling box; list: its content, watched for growth.
// root goes between the scroller and the box below it; it takes no room.
export function createJumpEnd(scroller, list) {
  const button = h('button', { type: 'button', class: 'jump-end', title: 'Jump to the end', 'aria-label': 'Jump to the end of the chat' }, arrow());
  const root = h('div', { class: 'jump-anchor' }, button);
  let frame = 0;
  const sync = () => {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(() => {
      const away = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight;
      button.classList.toggle('on', scroller.isConnected && away > SHOW_PX);
    });
  };
  button.addEventListener('click', () => {
    scroller.scrollTo({ top: scroller.scrollHeight, behavior: still() ? 'auto' : 'smooth' });
  });
  scroller.addEventListener('scroll', sync, { passive: true });
  const watch = new ResizeObserver(sync);
  watch.observe(scroller);
  watch.observe(list);
  const destroy = () => {
    cancelAnimationFrame(frame);
    scroller.removeEventListener('scroll', sync);
    watch.disconnect();
  };
  return { root, sync, destroy };
}
