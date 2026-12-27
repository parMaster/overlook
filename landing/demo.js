// stands in for overlook's server, so the real page runs without one; it is put in before the page's own script
(() => {
  const {replies, reviewHead} = JSON.parse(document.getElementById('demo-replies').textContent);
  const tell = (message) => parent.postMessage(message, '*');
  const press = (key, more) => document.dispatchEvent(new KeyboardEvent('keydown', {key, bubbles: true, cancelable: true, ...more}));

  // one note is there from the start, so Submit works with the first click; a demo opened after a submit has none
  const NOTED = 'agterm.go';
  const lines = replies['file|' + NOTED + '||'].text.split('\n');
  const at = lines.findIndex((l) => l.includes('!errors.As(err, &exit)'));
  const first = {id: 'first', path: NOTED, open: NOTED, version: 'disk', sign: ' ', first: at + 1, last: at + 1,
    text: 'Say here why an ExitError is fine: the exit code already tells the caller.',
    quote: lines[at], before: lines[at - 1], after: lines[at + 1], stale: false};
  let draft = {notes: location.search ? [] : [first], editing: null};

  // the notes in the form that the agent reads; nothing goes stale here, since the files never change
  const reviewText = (notes) => {
    const cmp = (a, b) => (a < b ? -1 : a > b ? 1 : 0);
    const sorted = [...notes].sort((a, b) => cmp(a.path, b.path) || a.first - b.first || a.last - b.last);
    return [reviewHead, ...sorted.map((n) => {
      const range = n.first === n.last ? n.first : n.first + '-' + n.last;
      const head = n.first ? '## ' + n.path + ':' + range + ' (' + n.sign + ')' + (n.version.endsWith('staged') && n.version !== 'old-unstaged' ? ' staged' : '') : '## ' + n.path + ' (file-level)';
      const quote = n.first ? n.quote.split('\n').map((l) => ('> ' + l).trimEnd()) : [];
      return [head, ...quote, n.text].join('\n') + '\n';
    })].join('\n');
  };

  const post = {
    notes: (data) => { draft = data; return {}; },
    settle: (data) => data,
    submit: ({notes}) => { tell({type: 'submit', review: reviewText(notes), count: notes.length}); return {}; },
    close: () => { tell({type: 'close'}); return {}; },
  };
  window.fetch = async (address, init) => {
    const url = new URL(address);
    const name = url.pathname.slice(1);
    const get = (key) => url.searchParams.get(key) || '';
    const reply = init ? post[name](init.body ? JSON.parse(init.body) : null) : name === 'notes' ? draft :
      replies[[name, get('path'), get('old'), get('group')].join('|')] || {message: 'This file is not in the demo.'};
    return new Response(JSON.stringify(reply));
  };

  // the browser's own version also scrolls the landing page around the frame, in Firefox even from a sandbox
  Element.prototype.scrollIntoView = function ({block = 'start'} = {}) {
    let box = this.parentElement;
    while (box && !/auto|scroll/.test(getComputedStyle(box).overflowY)) box = box.parentElement;
    if (!box) return;
    const outer = box.getBoundingClientRect();
    const own = this.getBoundingClientRect();
    const above = own.top - outer.top - box.clientTop;
    const below = own.bottom - outer.top - box.clientTop - box.clientHeight;
    if (block === 'center') box.scrollTop += (above + below) / 2;
    else if (block === 'start' || above < 0) box.scrollTop += above;
    else if (below > 0) box.scrollTop += Math.min(above, below);
  };

  // a web link would load inside the frame
  document.addEventListener('click', (ev) => {
    const link = ev.target.closest('a[href]');
    if (link && /^https?:/i.test(link.getAttribute('href'))) { link.target = '_blank'; link.rel = 'noopener'; }
  }, true);
  // ⌘P has no counterpart in the page for keyboards without ⌘; on a Mac ⌃P moves up in a list
  if (!/Mac|iP(hone|ad)/.test(navigator.platform)) {
    window.addEventListener('keydown', (ev) => {
      if (!ev.ctrlKey || ev.metaKey || ev.altKey || ev.shiftKey || ev.key !== 'p' || !document.getElementById('toc').hidden) return;
      ev.preventDefault();
      ev.stopImmediatePropagation();
      press('p', {metaKey: true});
    }, true);
  }

  // the landing page's "Try it" buttons, which use the page as a visitor would
  const find = (text) => {
    const query = document.querySelector('.toc-q');
    query.value = text;
    query.dispatchEvent(new Event('input'));
  };
  const pause = () => new Promise((resolve) => { setTimeout(resolve, 150); });
  const open = async (path) => {
    press('p', {metaKey: true});
    find(path);
    press('Enter');
    await pause();
  };
  const tours = {
    note: async () => {
      await open('git_blame.go');
      const line = Array.from(document.querySelectorAll('.cl')).find((el) => el.textContent.includes('_, out, err'));
      // a click at the left edge counts as one on the line number
      line.dispatchEvent(new MouseEvent('click', {bubbles: true, clientX: line.getBoundingClientRect().right - 1}));
      press('a');
    },
    changes: async () => { document.getElementById('files-tab').click(); await open('agterm.go'); press(']'); },
    diff: async () => { document.getElementById('changes-tab').click(); await open('agterm.go'); press('d'); },
    find: async () => { press('p', {metaKey: true}); find('ghtest'); },
    search: async () => { await open('git.go'); press('/'); find('resolve'); },
    markdown: async () => { document.getElementById('files-tab').click(); await open('README.md'); },
  };
  window.addEventListener('message', (ev) => {
    if (ev.source === parent && Object.hasOwn(tours, ev.data)) tours[ev.data]();
  });
  window.addEventListener('load', () => { setTimeout(() => tell({type: 'ready'}), 300); });
})();
