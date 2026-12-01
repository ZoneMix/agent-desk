// Motion for the side panels, timed by the shared variables in styles.css
// (--dur-fast, --dur, --dur-slow, --ease-out), which drop to 0 when the
// system asks for reduced motion. terminal-browser gets none (each frame
// costs CPU there).
const root = () => document.documentElement;

// A duration variable in milliseconds; 0 means don't animate.
export function ms(name) {
  if (root().classList.contains('tb')) return 0;
  const v = getComputedStyle(root()).getPropertyValue(name).trim();
  const n = parseFloat(v);
  if (!Number.isFinite(n) || n <= 0) return 0;
  return v.endsWith('ms') ? n : v.endsWith('s') ? n * 1000 : n;
}

export const easing = () => getComputedStyle(root()).getPropertyValue('--ease-out').trim() || 'ease-out';

// el.animate with the shared timing; resolves when done (or at once when
// motion is off). A cancelled animation counts as done. hold keeps the last
// frame until the element goes (for something sliding away).
export function animate(el, frames, dur = '--dur', hold = false) {
  const duration = ms(dur);
  if (!duration || !el.isConnected) return Promise.resolve();
  const a = el.animate(frames, { duration, easing: easing(), fill: hold ? 'forwards' : 'none' });
  return a.finished.then(() => (hold ? a : null), () => null);
}

// A view coming into sight fades in quickly.
export const fadeIn = (el) => animate(el, [{ opacity: 0 }, { opacity: 1 }], '--dur-fast');
