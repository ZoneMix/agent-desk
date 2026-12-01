// The phone layout. Below PHONE_PX page pixels the sidebar becomes a drawer
// over a scrim, one pane shows at a time, and the projects panel fills the
// window. Media queries cannot decide this: they see terminal-browser's
// unzoomed viewport, so the page measures itself after its own zoom.
import { isPhone } from './menus.js';

const PHONE_PX = 720;
const app = () => document.getElementById('app');

export function setDrawer(open) {
  app().classList.toggle('drawer-open', Boolean(open) && isPhone());
}

export const drawerOpen = () => app().classList.contains('drawer-open');

// Switch layouts when the page crosses the width; onChange runs on a switch.
export function fitPhone(onChange) {
  const phone = innerWidth / (window.agentdeskZoom || 1) < PHONE_PX;
  if (phone === isPhone()) return;
  document.documentElement.classList.toggle('phone', phone);
  setDrawer(false);
  onChange?.();
}
