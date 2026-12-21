// The shell delegates file operations to app.js so menu and toolbar actions
// share the same availability checks, destination binding and review dialogs.
workspaceUI = (() => {
  const paths = {
    anchor: 'M15 5a3 3 0 1 1-6 0 3 3 0 1 1 6 0M12 8v13M7 11h10M2 14l3-2 2 3M22 14l-3-2-2 3M5 13q0 6 7 8 7-2 7-8',
    down: 'M6 9l6 6 6-6',
    up: 'M12 20V4M5 11l7-7 7 7',
    plus: 'M12 4v16M4 12h16',
    x: 'M5 5l14 14M19 5 5 19',
    refresh: 'M20 10a8 8 0 0 0-14-4L3 9m0-6v6h6M4 14a8 8 0 0 0 14 4l3-3m0 6v-6h-6',
    pencil: 'M3 21l5-1L21 7l-4-4L4 16zM14 6l4 4',
    search: 'M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0M15 15l6 6',
    bucket: 'M3 6a9 3.5 0 1 0 18 0 9 3.5 0 1 0-18 0M3 6v12a9 3.5 0 0 0 18 0V6M3 12a9 3.5 0 0 0 18 0',
    folder: 'M2 6q0-2 2-2h6l3 3h7q2 0 2 2v9q0 2-2 2H4q-2 0-2-2z',
    'new-folder': 'M13 20H4q-2 0-2-2V6q0-2 2-2h6l3 3h7q2 0 2 2v4M18 14v8m-4-4h8',
    file: 'M5 2h9l5 5v15H5zM14 2v6h5M8 12h8m-8 4h6',
    sheet: 'M5 2h9l5 5v15H5zM14 2v6h5M8 11h8v7H8zM8 14.5h8M12 11v7',
    upload: 'M8 21H4V2h9l5 5v4M13 2v6h5M16 22V12m-5 5 5-5 5 5',
    download: 'M8 21H4V2h9l5 5v4M13 2v6h5M16 12v10m-5-5 5 5 5-5',
    delete: 'M8 21H4V2h9l5 5v4M13 2v6h5M13 14l8 8m0-8-8 8',
    play: 'M6 4v16l14-8z',
    clock: 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0M12 7v5l4 2',
    failure: 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0M9 9l6 6m0-6-6 6',
    check: 'M3 12l5 5L20 5',
    list: 'M3 6h1m4 0h13M3 12h1m4 0h13M3 18h1m4 0h13',
  };
  function icon(name) {
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns, 'svg');
    const path = document.createElementNS(ns, 'path');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('class', 'icon icon-' + name);
    path.setAttribute('d', paths[name]);
    svg.append(path);
    return svg;
  }
  for (const node of document.querySelectorAll('[data-icon]')) node.prepend(icon(node.dataset.icon));

  const menus = [...document.querySelectorAll('#menubar > details')];
  const commands = document.querySelectorAll('[data-command]');
  function closeMenus(except) {
    for (const menu of document.querySelectorAll('#menubar details[open], #buckets details[open]')) {
      if (!except || !menu.contains(except)) menu.open = false;
    }
  }
  function syncCommands() {
    for (const item of commands) item.disabled = $(item.dataset.command).disabled;
  }
  for (const item of commands) item.onclick = () => $(item.dataset.command).click();
  document.addEventListener('click', event => {
    const target = event.target;
    if (target.closest('summary')) {
      closeMenus(target);
      syncCommands();
    } else if (!target.closest('select, .menu label, #account-switch')) {
      // A native dialog returns focus to the element that had it at showModal.
      // Keep that target visible after the menu and any submenu are closed.
      const menu = target.closest('#menubar > details[open], #buckets details[open]');
      if (menu) menu.querySelector('summary').focus({preventScroll: true});
      closeMenus();
    }
  }, true);
  document.addEventListener('focusin', event => closeMenus(event.target));
  document.addEventListener('keydown', event => {
    if (event.key !== 'Escape' || document.querySelector('dialog[open]')) return;
    const current = event.target.closest('details[open]') || menus.find(m => m.open);
    if (current && current.matches('#menubar details, #buckets details')) {
      current.open = false;
      current.querySelector('summary').focus();
    }
  });
  $('account-switch').onclick = () => {
    const accounts = $('accounts-menu');
    closeMenus(accounts);
    accounts.open = true;
    accounts.querySelector('summary').focus();
  };
  function accountsChanged() {
    $('quick-accounts').replaceChildren(...connectionProfiles.map(p => {
      const item = button(p.Name, () => selectConnection(p));
      item.title = p.Name;
      item.prepend(icon('bucket'));
      return item;
    }));
  }
  function update() {
    $('bucket-pane').hidden = !profile;
    $('account-start').hidden = !!profile;
    $('remove-bucket').disabled = !bucket || deleting;
    $('refresh-buckets').disabled = !profile;
    $('edit-path').disabled = $('search-toggle').disabled = !bucket;
    if (!bucket) {
      setBar('edit-path', false);
      setBar('search-toggle', false);
    }
    $('search-toggle').classList.toggle('filtered', !!objectFilter);
    $('search-toggle').title = objectFilter ? 'Filtered by prefix: ' + objectFilter : 'Find by prefix';
    syncCommands();
  }
  function setBar(id, open) {
    const control = $(id), bar = $(control.getAttribute('aria-controls'));
    bar.hidden = !open;
    control.setAttribute('aria-expanded', String(open));
    if (open) {
      const input = bar.querySelector('input');
      input.focus();
      input.select();
    }
  }
  for (const id of ['edit-path', 'search-toggle']) {
    const control = $(id);
    control.onclick = () => {
      const open = control.getAttribute('aria-expanded') !== 'true';
      setBar(id, open);
      if (!open) control.focus({preventScroll: true});
    };
  }
  $('remove-bucket').onclick = action(async () => {
    if (profile && bucket && !deleting) await deleteBucket(profile, bucket);
  });
  $('refresh-buckets').onclick = action(refreshBuckets);
  const locationBar = $('location');
  let locationEnd = 0;
  function revealLocation({navigation = false} = {}) {
    const previousEnd = locationEnd;
    locationEnd = locationBar.scrollWidth - locationBar.clientWidth;
    let next = locationEnd;
    if (!navigation) {
      if (locationEnd === previousEnd) return;
      // Follow the end unless the user scrolled back while loading.
      const left = locationBar.scrollLeft;
      if (left < previousEnd - 1) next = left;
      // Keep the focused link fully visible without scrolling the page.
      const focused = locationBar.querySelector('.breadcrumb:focus');
      if (focused) {
        const bar = locationBar.getBoundingClientRect(), link = focused.getBoundingClientRect();
        const min = left + link.right - bar.right, max = left + link.left - bar.left;
        next = Math.max(min, Math.min(max, next));
      }
    }
    locationBar.scrollLeft = next;
  }
  new ResizeObserver(() => revealLocation()).observe(locationBar);
  $('performance').onclick = () => {
    $('performance-dialog').showModal();
    $('tuning-panel').open = true;
  };
  $('performance-dialog').onclose = () => { $('tuning-panel').open = false; };
  $('about').onclick = () => $('about-dialog').showModal();

  const panel = $('transfer-panel');
  function showTab(tasks) {
    panel.open = true;
    $('tasks-view').hidden = !tasks;
    $('details').hidden = tasks;
    $('tasks-tab').setAttribute('aria-pressed', String(tasks));
    $('properties-tab').setAttribute('aria-pressed', String(!tasks));
    if (!tasks && selectionInspector) selectionInspector.open = true;
  }
  for (const id of ['tasks-tab', 'properties-tab']) {
    $(id).onclick = event => {
      event.preventDefault();
      showTab(id === 'tasks-tab');
    };
  }
  $('toggle-panel').onclick = () => { panel.open = !panel.open; };
  panel.ontoggle = () => {
    $('toggle-panel').textContent = panel.open ? 'Hide bottom panel' : 'Show bottom panel';
  };

  const filters = document.querySelectorAll('#task-filters button');
  let filter = 'all', latest = [];
  function applyFilter() {
    const counts = new Map();
    for (const t of latest) {
      counts.set(t.Status, (counts.get(t.Status) || 0) + 1);
      transferRows.get(t.ID).row.hidden = filter !== 'all' && t.Status !== filter;
    }
    for (const item of filters) {
      const key = item.dataset.filter, count = key === 'all' ? latest.length : counts.get(key) || 0;
      item.querySelector('span').textContent = '(' + count + ')';
      item.setAttribute('aria-pressed', String(key === filter));
    }
    $('no-matches').hidden = !latest.length || filter === 'all' || counts.has(filter);
  }
  for (const item of filters) item.onclick = () => { filter = item.dataset.filter; applyFilter(); };
  const sampleLifetime = 5000;
  let rateExpiry;
  function clearRates() {
    clearTimeout(rateExpiry);
    for (const entry of transferRows.values()) {
      entry.sample = null;
      entry.speed.textContent = '—';
    }
    $('total-speed').textContent = '';
  }
  function updateTasks(list, reveal, previousFocus) {
    latest = list;
    const now = performance.now();
    let speed = 0;
    for (const t of list) {
      const entry = transferRows.get(t.ID);
      const total = Math.max(0, Number(t.Total) || 0);
      const done = Math.max(0, Number(t.Done) || 0);
      const previous = entry.sample;
      const running = t.Status === 'running';
      // Rates cover one continuous observation interval. A resumed checkpoint,
      // retry or a backgrounded WebView must not masquerade as network speed.
      const delta = done - (previous?.done || 0);
      const elapsed = now - (previous?.time || 0);
      const rate = running && previous && delta >= 0 && elapsed >= 250 && elapsed < sampleLifetime &&
        previous.resumed === t.ResumedBytes ? delta * 1000 / elapsed : null;
      entry.sample = running ? {done, resumed: t.ResumedBytes, time: now} : null;
      speed += rate || 0;
      entry.size.textContent = total || t.Status === 'completed' ? formatBytes(total || done) : '—';
      entry.percent.textContent = t.Status === 'completed' ? '100%' :
        total && done < total ? Math.floor(done / total * 100) + '%' : '—';
      entry.speed.textContent = rate == null ? '—' : formatBytes(rate) + '/s';
      entry.row.dataset.direction = t.Direction;
      entry.name.title = entry.context.textContent;
    }
    $('task-count').textContent = '(' + list.length + ')';
    $('total-speed').textContent = speed ? '≈ ' + formatBytes(speed) + '/s' : '';
    // A stalled request never reaches the error handler. Expire the last
    // observation even if the next poll has yet to return.
    clearTimeout(rateExpiry);
    if (list.some(t => t.Status === 'running')) rateExpiry = setTimeout(clearRates, sampleLifetime);
    if (reveal) filter = 'all';
    applyFilter();
    if (reveal) {
      showTab(true);
      const pane = document.querySelector('.task-scroll');
      const row = transferRows.get(reveal.ID).row;
      const header = pane.querySelector('.task-columns');
      pane.scrollTop += row.getBoundingClientRect().top - header.getBoundingClientRect().bottom;
    }
    // A status change can remove Retry or Cancel. Keep keyboard users in
    // Tasks without moving focus onto a different file's action.
    if (previousFocus && !previousFocus.isConnected && document.activeElement === document.body) {
      $('task-filters').querySelector('[aria-pressed=true]').focus({preventScroll: true});
    }
  }
  accountsChanged();
  update();
  applyFilter();
  return {icon, accountsChanged, update, updateTasks, clearRates, revealLocation};
})();
