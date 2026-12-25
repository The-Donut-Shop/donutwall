// Small helpers that touch the page only when something really changed: it is redrawn every second, day and night.
// Everything that comes from a machine is set as text, never as HTML.

export const text = (el, t) => { t = String(t ?? ''); if (el.textContent !== t) el.textContent = t; };
export const html = (el, h) => { if (el._html !== h) el.innerHTML = el._html = h; };   // only for markup that is written here
export const cls = (el, c) => { if (el.className !== c) el.className = c; };
export const css = (el, name, v) => { v = String(v); if (el.style.getPropertyValue(name) !== v) el.style.setProperty(name, v); };

export function make(tag, className = '', markup = '') {
  const el = document.createElement(tag);
  if (className) el.className = className;
  if (markup) el.innerHTML = markup;
  return el;
}

// Gives an element the colour of a machine: --c in the style sheet. `other` is the rest of its class names.
export function paint(el, m, other = '') {
  cls(el, `mc${m.alt ? ' alt' : ''}${other && ' ' + other}`);
  css(el, '--m', m.color);
}

// The coloured square of a machine and its name.
export function tag(el, m, label = m.short, other = '') {
  paint(el, m, 'key' + (other && ' ' + other));
  if (!el.firstElementChild) el.replaceChildren(make('span'));
  text(el.firstElementChild, label);
}

// Keeps `n` children in `box` and hands each of them with its own children to `fill`.
export function list(box, n, markup, fill) {
  while (box.childElementCount > n) box.lastElementChild.remove();
  while (box.childElementCount < n) box.insertAdjacentHTML('beforeend', markup);
  for (let i = 0; i < n; i++) fill(box.children[i], box.children[i].children, i);
}

// A number with a small unit, as [number, unit].
export function figure(el, [n, unit]) {
  if (!el.firstElementChild) el.replaceChildren('', make('small'));
  if (el.firstChild.data !== String(n)) el.firstChild.data = n;
  text(el.firstElementChild, unit);
}
