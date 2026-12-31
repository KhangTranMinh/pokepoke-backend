// Dialogs for the admin pages, with no library. Without this script every link
// and form works as a full page.
//
//   <a data-dialog>              the page it points to is shown in a dialog
//   <form data-dialog>           the answer to it is shown in a dialog
//   [data-dialog-content]        the part of a page a dialog shows
//   [data-dialog-also]           notices and errors shown above that part
//   [data-flash]                 kept on screen after a finished change
//   a[data-cancel], [data-close] back one step / close
//
// Inside a dialog every form is sent with fetch. A POST that the server answers
// with a redirect is a finished change: the dialog closes and the page under it
// is read again. Never put a dialog on a page that reloads itself (Overview).
(() => {
  'use strict';
  const LOGIN = '/admin/login';
  let dialog, body, problem, flashBox, opener;
  let back = []; // earlier steps of the open dialog
  let dirty = false, busy = false, ticket = 0;

  const el = (tag, className, text) => {
    const n = document.createElement(tag);
    if (className) n.className = className;
    if (text) n.textContent = text;
    return n;
  };
  const inDialog = (n) => Boolean(dialog) && dialog.contains(n);

  function create() {
    if (dialog) return;
    dialog = el('dialog', 'modal');
    // Opening puts the focus on the dialog, not in a field: Escape, Tab and a
    // screen reader start from there.
    dialog.tabIndex = -1;
    const close = el('button', 'ghost modal-close', '\u00d7');
    close.type = 'button';
    close.setAttribute('data-close', '');
    close.setAttribute('aria-label', 'Close');
    problem = el('p', 'banner modal-problem');
    problem.setAttribute('role', 'alert');
    body = el('div', 'modal-body');
    dialog.append(close, problem, body);
    document.body.append(dialog);
    dialog.addEventListener('close', closed);
    dialog.addEventListener('input', () => { dirty = true; });
    // A click outside closes only a dialog in which nothing was typed; the
    // press must start outside too, so that selecting text does not close it.
    const outside = (e) => {
      const r = dialog.getBoundingClientRect();
      return e.target === dialog && (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom);
    };
    let pressedOutside = false;
    dialog.addEventListener('mousedown', (e) => { pressedOutside = outside(e); });
    dialog.addEventListener('click', (e) => {
      if (pressedOutside && outside(e) && !dirty && !busy && back.length === 0) dialog.close();
    });
  }

  function open(from) {
    create();
    if (dialog.open) return;
    // After the page is read again the node is a new one: find it by where it leads.
    const href = from.getAttribute('href');
    const action = from.form && from.form.getAttribute('action');
    let selector = null;
    if (href) selector = 'main a[data-dialog][href="' + CSS.escape(href) + '"]';
    else if (action) selector = 'main form[action="' + CSS.escape(action) + '"] button';
    opener = { node: from, selector };
    body.replaceChildren(el('p', 'muted', 'Loading\u2026'));
    report('');
    back = [];
    dirty = false;
    dialog.showModal();
    dialog.focus({ preventScroll: true });
  }

  function closed() {
    if (dialog.open) return;
    ticket++;
    busy = false;
    back = [];
    body.replaceChildren();
    focusOpener();
  }

  function focusOpener() {
    if (!opener) return;
    let target = opener.node;
    if (!target.isConnected && opener.selector) target = document.querySelector(opener.selector);
    if (target && target.isConnected) target.focus({ preventScroll: true });
  }

  function report(text) {
    problem.textContent = text;
    problem.hidden = !text;
    if (text) problem.scrollIntoView({ block: 'nearest' });
  }

  // read fetches a page. An ended session goes to the login page: null.
  async function read(url, init) {
    const res = await fetch(url, Object.assign({ credentials: 'same-origin' }, init));
    if (new URL(res.url, location.href).pathname === LOGIN) {
      location.assign(LOGIN);
      return null;
    }
    const text = await res.text();
    const html = (res.headers.get('Content-Type') || '').startsWith('text/html');
    return { res, text, doc: html ? new DOMParser().parseFromString(text, 'text/html') : null };
  }

  function step(page, url) {
    const status = page.res.status;
    const part = page.doc && page.doc.querySelector('main [data-dialog-content]');
    if (status >= 500 || !page.doc) {
      report('The server answered ' + status + ': ' + (page.doc ? '' : page.text.trim().slice(0, 300) + '. ') + 'Nothing in this window was lost.');
      clearLoading(url);
      return;
    }
    if (!part) {
      const alerts = Array.from(page.doc.querySelectorAll('main [role=alert]'), (a) => a.textContent.trim());
      report(alerts.join(' ') || 'This can not be shown here (status ' + status + ').');
      clearLoading(url);
      return;
    }
    const view = el('div');
    for (const n of page.doc.querySelectorAll('main [data-dialog-also]')) view.append(document.importNode(n, true));
    view.append(document.importNode(part, true));
    const current = body.firstElementChild;
    const isConfirm = view.querySelector('[data-cancel]') !== null;
    const wasConfirm = current && current.querySelector('[data-cancel]') !== null;
    if (isConfirm && !wasConfirm && current && current.tagName === 'DIV') back.push(current);
    if (!isConfirm && wasConfirm) back = [];
    body.replaceChildren(view);
    report('');
    dirty = status >= 400; // a refused form shows what was typed
    dialog.scrollTop = 0;
    name(view);
    // Only a refused form moves the focus into a field: the first wrong one.
    const invalid = status >= 400 && view.querySelector('[aria-invalid]');
    (invalid || dialog).focus({ preventScroll: true });
  }

  // clearLoading drops the "Loading" line; for a page it offers to open it.
  function clearLoading(url) {
    if (body.firstElementChild.tagName !== 'P') return;
    const link = el('a', '', 'Open as a page');
    link.href = url;
    body.replaceChildren(...(url ? [link] : []));
  }

  function name(view) {
    const heading = view.querySelector('h2, h3, h4');
    dialog.setAttribute('aria-label', heading ? heading.textContent.trim().replace(/\s+/g, ' ') : 'Details');
  }

  // refresh reads the page under the dialog again, in place.
  async function refresh(fallback) {
    const y = window.scrollY;
    try {
      const page = await read(location.href);
      if (!page) return;
      const next = page.res.ok && page.doc && page.doc.querySelector('main');
      if (!next) {
        location.assign(fallback); // the page under the dialog is gone
        return;
      }
      for (const n of next.querySelectorAll('[data-flash]')) n.remove();
      document.querySelector('main').replaceWith(document.importNode(next, true));
      window.scrollTo(window.scrollX, y);
      focusOpener();
    } catch (e) {
      location.assign(fallback);
    }
  }

  function flash(nodes) {
    if (flashBox) flashBox.remove();
    if (nodes.length === 0) return;
    flashBox = el('div', 'flash');
    flashBox.setAttribute('role', 'status');
    const close = el('button', 'ghost flash-close', '\u00d7');
    close.type = 'button';
    close.setAttribute('aria-label', 'Dismiss');
    const box = flashBox;
    close.addEventListener('click', () => box.remove());
    flashBox.append(close, ...nodes);
    document.body.append(flashBox);
  }

  function finished(page) {
    const notes = page.doc ? Array.from(page.doc.querySelectorAll('[data-flash]'), (n) => document.importNode(n, true)) : [];
    if (dialog.open) dialog.close();
    flash(notes);
    refresh(page.res.url);
  }

  // send loads one step of the dialog.
  async function send(url, init, button) {
    const mine = ++ticket;
    const post = Boolean(init && init.method === 'POST');
    busy = true;
    if (button) button.disabled = true;
    report('');
    try {
      const page = await read(url, init);
      if (!page) return;
      // A change that was made counts even when the dialog was closed meanwhile.
      if (post && page.res.redirected && page.res.ok) finished(page);
      else if (mine === ticket) step(page, post ? '' : url);
    } catch (e) {
      if (mine !== ticket) return;
      report('No answer from the server. Check the connection and try again' +
        (post ? '; look at the list before sending a change twice.' : '.'));
      clearLoading(post ? '' : url);
    } finally {
      if (mine === ticket) busy = false;
      if (button) button.disabled = false;
    }
  }

  document.addEventListener('click', (e) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    if (inDialog(e.target)) {
      if (e.target.closest('[data-close]')) {
        e.preventDefault();
        dialog.close();
        return;
      }
      if (e.target.closest('a[data-cancel]')) {
        e.preventDefault();
        if (back.length === 0) {
          dialog.close();
          return;
        }
        body.replaceChildren(back.pop());
        name(body);
        report('');
        dirty = true; // the form is as it was typed
        dialog.focus({ preventScroll: true });
        return;
      }
    }
    const link = e.target.closest('a[data-dialog]');
    if (!link) return;
    e.preventDefault();
    if (busy) return;
    open(link);
    send(link.href);
  });

  document.addEventListener('submit', (e) => {
    const form = e.target;
    if (!inDialog(form) && !form.hasAttribute('data-dialog')) return;
    e.preventDefault();
    if (busy) return;
    const button = e.submitter;
    const data = new URLSearchParams(new FormData(form, button));
    // getAttribute: a field named "action" or "method" would hide the property.
    const url = new URL(form.getAttribute('action') || location.href, location.href);
    const post = (form.getAttribute('method') || 'get').toLowerCase() === 'post';
    if (!inDialog(form)) open(button || form);
    if (post) {
      send(url.href, { method: 'POST', body: data }, button);
    } else {
      url.search = data.toString();
      send(url.href, undefined, button);
    }
  });
})();
