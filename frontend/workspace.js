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
    stop: 'M5 5h14v14H5z',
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
      // An HTML dialog returns focus to the element that had it at showModal.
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
  const accounts = $('accounts-menu');
  const switcher = accounts.querySelector('summary');
  if (desktopShell) {
    // The Windows title bar already identifies Harbor. Reuse the existing
    // Accounts disclosure so the name and menu share a single focus target.
    document.body.classList.add('desktop-workspace');
    switcher.append(...$('account-switch').children);
    switcher.setAttribute('aria-describedby', 'workspace-description');
    $('menubar').append($('workspace-description'));
    document.querySelector('.app-header').remove();
  } else {
    $('account-switch').onclick = () => {
      closeMenus(accounts);
      accounts.open = true;
      switcher.focus();
    };
  }
  function accountsChanged() {
    $('quick-accounts').replaceChildren(...connectionProfiles.map(p => {
      const item = button('', () => {
        if (desktopShell) switcher.focus();
        return selectConnection(p);
      });
      labelConnection(item,p);
      item.prepend(icon('bucket'));
      return item;
    }));
  }
  function update() {
    if (desktopShell) {
      const name = $('workspace-name').textContent;
      switcher.title = name ? name+' · '+$('workspace-description').textContent : 'Choose a connection';
    }
    $('bucket-pane').hidden = !profile;
    $('account-start').hidden = !!profile;
    $('remove-bucket').disabled = !bucket || deleting;
    $('new-folder').disabled = !currentListing();
    $('download-bucket').disabled = !currentListing();
    $('upload-folders').disabled=$('upload-files').disabled=$('upload').disabled;
    $('open-object').disabled=!selected;
    $('open-object').title=selected?.Folder?'Open folder':'Open a temporary copy in the default application';
    $('select-loaded').disabled=!currentListing()||!objects.length;
    $('invert-selection').disabled=$('select-loaded').disabled||!selectedKeys.size;
    $('file-properties').disabled=!selectedKeys.size;
    if (aside.hidden!== (!!profile&&layout.hideBuckets===true) || $('toggle-buckets').disabled===!!profile) arrange();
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
    if (profile && bucket && !deleting) {
      const identity=currentListing()?listingContext.ConnectionIdentity:connectionProfiles.find(p=>p.ID===profile)?.Identity;
      await deleteBucket(profile, bucket, identity);
    }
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
  const tabs=[...$('dock-tabs').querySelectorAll('[role=tab]')];
  const tabPanel=tab=>$(tab.getAttribute('aria-controls'));
  let activeTab=$('tasks-tab'), inspected=null, panelRequest=0;
  let inspectionController=null;
  function cancelInspection(){
    panelRequest++;
    inspected=null;
    inspectionController?.abort();
    inspectionController=null;
  }
  // Store status transitions, not a fresh entry for each progress poll.
  const events=[],taskEvents=new Map();
  let initialTasks=true;
  function table(view,columns,rows){
    const grid=document.createElement('table');
    const header=grid.createTHead().insertRow();
    for(const label of columns){
      const th=document.createElement('th');th.scope='col';th.textContent=label;header.append(th);
    }
    const body=grid.createTBody();
    for(const values of rows){
      const row=body.insertRow();
      for(const value of values)row.insertCell().textContent=value;
    }
    view.append(grid);
  }
  function note(view,text,style=''){
    const p=document.createElement('p');p.className=style;p.textContent=text;view.append(p);
  }
  function renderEvents(){
    const view=$('events-view');view.replaceChildren();
    if(!events.length){note(view,'No transfer events yet.');return;}
    table(view,['Time','Event','Details'],events);
  }
  function logEvent(label,detail,refresh=true){
    events.unshift([new Date().toLocaleTimeString(),label,detail]);
    if(events.length>500)events.length=500;
    if(refresh&&activeTab===$('events-tab')&&panel.open)renderEvents();
  }
  function logTransfers(list){
    let changed=false;
    for(const t of list){
      const state=JSON.stringify([t.Status,t.Error,t.SaveError,t.CleanupError]);
      if(taskEvents.get(t.ID)===state)continue;
      taskEvents.set(t.ID,state);
      // Existing history remains in Completed. Do not time-stamp past
      // successes as new work every time the workspace starts.
      if(initialTasks&&t.Status==='completed'&&!t.SaveError&&!t.CleanupError)continue;
      const type=t.Direction==='upload'?'Upload':t.OpenCopy?'Temporary download':'Download';
      const details=[t.Bucket+'/'+t.Key,t.Error,t.SaveError,t.CleanupError,t.SavedPath].filter(Boolean);
      logEvent(type+' '+t.Status,details.join(' · '),false);
      changed=true;
    }
    initialTasks=false;
    if(changed&&activeTab===$('events-tab')&&panel.open)renderEvents();
  }
  const columns={
    permissions:['Grantee','Type','Permission'],
    headers:['Header','Value'],
    tags:['Key','Value'],
    versions:['Version ID','Status','Last modified','Bytes']
  };
  function inspectSelection(force=false){
    const tab=activeTab,view=tabPanel(tab);
    const kind=tab.id.replace(/-tab$/,'');
    if(!panel.open||['events','tasks','properties'].includes(kind))return;
    const target=listingContext,item=selected;
    if(!force&&inspected?.target===target&&inspected?.item===item&&inspected?.tab===tab)return;
    cancelInspection();
    inspected={target,item,tab};
    const request=panelRequest;
    view.replaceChildren();
    if(!currentListing()||!item||item.Folder){
      note(view,'Select one file to view '+tab.textContent.toLowerCase()+'.');
      return;
    }
    const title='s3://'+target.Bucket+'/'+item.Key;
    note(view,title,'panel-key');
    if(kind==='preview'&&item.Size===0){note(view,'This file is empty.');return;}
    note(view,'Loading…');
    const current=()=>request===panelRequest&&tab===activeTab&&target===listingContext&&selected===item&&currentListing(target)&&panel.open;
    // Moving through the list with the keyboard should not fetch every file.
    setTimeout(async()=>{
      if(!current())return;
      const controller=new AbortController();
      inspectionController=controller;
      try{
        const response=await api('object-info',{ProfileID:target.ProfileID,ConnectionIdentity:target.ConnectionIdentity,
          Bucket:target.Bucket,Key:item.Key,ETag:item.ETag||'',Kind:kind},controller.signal);
        if(!current())return;
        view.replaceChildren();note(view,title,'panel-key');
        if(kind==='preview'){
          if(response.Text){const text=document.createElement('pre');text.textContent=response.Text;view.append(text);}
          if(response.Image&&/^data:image\/(png|jpeg|gif|webp);base64,/.test(response.Image)){
            const image=document.createElement('img');image.alt='Preview of '+item.Key;
            image.onerror=()=>{if(current()){image.remove();note(view,'Unable to display this image.')}};
            image.src=response.Image;view.append(image);
          }
        }else if(response.Rows?.length)table(view,columns[kind],response.Rows);
        else note(view,'No '+kind+' returned for this file.');
        if(response.Notice)note(view,response.Notice);
      }catch(error){
        if(!current())return;
        view.replaceChildren();note(view,title,'panel-key');
        note(view,'Could not load '+tab.textContent.toLowerCase()+'. '+error.message,'panel-error');
        view.append(button('Retry',()=>inspectSelection(true)));
      }finally{
        if(inspectionController===controller)inspectionController=null;
      }
    },120);
  }
  function showTab(tab){
    activeTab=tab;cancelInspection();
    panel.open=true;
    for(const other of tabs){
      const active=other===tab;
      other.tabIndex=active?0:-1;
      other.setAttribute('aria-selected',String(active));
      tabPanel(other).hidden=!active;
    }
    if(tab===$('properties-tab')&&selectionInspector)selectionInspector.open=true;
    if(tab===$('events-tab'))renderEvents();
    inspectSelection();
    arrange();
  }
  for(const [i,tab] of tabs.entries()){
    tab.onclick=e=>{e.preventDefault();showTab(tab);};
    tab.onkeydown=e=>{
      const next={ArrowRight:(i+1)%tabs.length,ArrowLeft:(i+tabs.length-1)%tabs.length,Home:0,End:tabs.length-1}[e.key];
      if(next===undefined)return;
      e.preventDefault();showTab(tabs[next]);tabs[next].focus();
    };
  }
  $('toggle-panel').onclick = () => { panel.open = !panel.open; };
  // A popup delegates to the same commands as the toolbar and menubar.
  // Keep a snapshot of its target so a late listing cannot retarget an action.
  const popup = $('action-menu');
  let invoker = null;
  function dismiss(restore = false) {
    if (popup.hidden) return;
    popup.hidden = true;
    $('upload').setAttribute('aria-expanded', 'false');
    if (restore && invoker?.isConnected) invoker.focus({preventScroll:true});
    invoker = null;
  }
  function showPopup(event, origin, entries, flyout = false) {
    event.preventDefault();
    event.stopPropagation();
    closeMenus();
    dismiss();
    invoker = origin;
    popup.replaceChildren();
    for (const entry of entries) {
      if (!entry) {
        popup.append(document.createElement('hr'));
        continue;
      }
      const [label, shortcut, run, disabled, glyph] = entry;
      const item = button(label, () => { dismiss(true); return run(); });
      item.disabled = !!disabled;
      item.setAttribute('role','menuitem');
      if (glyph) item.prepend(icon(glyph));
      if (shortcut) {
        const hint = document.createElement('kbd');
        hint.textContent = shortcut;
        item.append(hint);
      }
      popup.append(item);
    }
    popup.hidden = false;
    const r = origin.getBoundingClientRect();
    const keyboard = !event.clientX && !event.clientY;
    const x = flyout || keyboard ? r.left : event.clientX;
    let y = flyout || keyboard ? r.bottom : event.clientY;
    if (flyout && y + popup.offsetHeight > innerHeight) y = r.top - popup.offsetHeight;
    popup.style.left = Math.max(4,Math.min(x,innerWidth-popup.offsetWidth-5))+'px';
    popup.style.top = Math.max(4,Math.min(y,innerHeight-popup.offsetHeight-5))+'px';
    popup.querySelector('button:enabled')?.focus({preventScroll:true});
    if (flyout) $('upload').setAttribute('aria-expanded','true');
  }
  document.addEventListener('pointerdown', e => {
    if (!popup.contains(e.target) && !(invoker===$('upload') && invoker.contains(e.target))) dismiss();
  }, true);
  document.addEventListener('focusin', e => {
    if (!popup.contains(e.target) && e.target !== invoker) dismiss();
  });
  window.addEventListener('resize', () => dismiss());
  window.addEventListener('blur', () => dismiss());
  popup.oncontextmenu = e => e.preventDefault();
  document.addEventListener('keydown', e => {
    if (!popup.hidden && (e.key === 'Escape' || e.key === 'Tab')) {
      dismiss(true);
      if (e.key==='Escape') e.preventDefault();
      return;
    }
    const owner = e.target.closest('#action-menu, #menubar details[open]');
    if (!owner || e.target.closest('input,select,textarea')) return;
    const options = [...owner.querySelectorAll('button:enabled')].filter(b => b.getClientRects().length);
    if (!options.length) return;
    const index = options.indexOf(document.activeElement);
    let to;
    if (e.key==='ArrowDown') to = (index+1)%options.length;
    else if (e.key==='ArrowUp') to = index<=0 ? options.length-1 : index-1;
    else if (e.key==='Home') to=0;
    else if (e.key==='End') to=options.length-1;
    else return;
    e.preventDefault();
    options[to].focus();
  });

  const fileCommands = {
    'open-object': ['Open','Enter','folder'],
    download: ['Download…','Ctrl+D','download'],
    'upload-files': ['Upload files…','Ctrl+U','upload'],
    'upload-folders': ['Upload folders…','Ctrl+Shift+U','folder'],
    delete: ['Delete…','Del','delete'],
    'new-folder': ['New folder…','Ctrl+N','new-folder'],
    refresh: ['Refresh','F5','refresh'],
    'select-loaded': ['Select all','Ctrl+A','list'],
    'invert-selection': ['Invert selection','Ctrl+I','check'],
    'file-properties': ['Properties','Ctrl+P','file']
  };
  function fileItems(ids) {
    const context = listingContext;
    const keys = new Set(selectedKeys);
    return ids.map(id => {
      if (!id) return null;
      const [label,hint,glyph] = fileCommands[id];
      return [label,hint,()=>{
        if (context !== listingContext || keys.size !== selectedKeys.size ||
            [...keys].some(key=>!selectedKeys.has(key))) return;
        $(id).click();
      },$(id).disabled,glyph];
    });
  }
  function objectMenu(event,row) {
    showPopup(event,row,fileItems([
      'open-object','download','upload-files','upload-folders',null,
      'delete','new-folder','refresh',null,'select-loaded','invert-selection','file-properties'
    ]));
  }
  const grid=$('file-list');
  const parentRow=$('parent-folder').rows[0];
  parentRow.onclick=()=>{clearSelection();parentRow.focus();};
  parentRow.ondblclick=()=>$('up').click();
  parentRow.onkeydown=e=>{
    if(e.key==='Enter'||e.key==='Backspace')$('up').click();
    else if(e.key==='ArrowDown'&&objects.length)chooseObject(0);
    else return;
    e.preventDefault();
  };
  parentRow.oncontextmenu=e=>{
    parentRow.click();
    const context=listingContext;
    showPopup(e,parentRow,[
      ['Open','Enter',()=>{if(context===listingContext)$('up').click();},false,'up'],
      null,...fileItems(['upload-files','upload-folders','new-folder','refresh','select-loaded'])
    ]);
  };
  const blank = target => target===grid || target.id==='empty-objects' || target.matches('table,tbody');
  // Start a selection rectangle only in unused list space. A drag on a
  // checkbox, header or scrollbar must leave its normal behavior intact.
  let rectangle=null;
  grid.addEventListener('pointerdown', e=>{
    if(e.button!==0 || e.pointerType!=='mouse' || !blank(e.target) || !objects.length || !currentListing())return;
    if(e.offsetX>=grid.clientWidth || e.offsetY>=grid.clientHeight)return;
    const context=listingContext, startX=e.clientX, startY=e.clientY;
    const prior=e.ctrlKey||e.metaKey ? new Set(selectedKeys) : new Set();
    if(e.isTrusted)grid.setPointerCapture(e.pointerId);
    const box=document.createElement('div');
    box.className='selection-box';
    function move(event){
      if(event.pointerId!==e.pointerId || context!==listingContext)return;
      const dx=event.clientX-startX,dy=event.clientY-startY;
      if(!box.isConnected){
        if(Math.abs(dx)+Math.abs(dy)<4)return;
        document.body.append(box);
        rectangle=box;
        grid.focus({preventScroll:true});
      }
      const bounds=grid.getBoundingClientRect();
      const left=Math.max(bounds.left,Math.min(startX,event.clientX));
      const top=Math.max(bounds.top,Math.min(startY,event.clientY));
      const right=Math.min(bounds.right,Math.max(startX,event.clientX));
      const bottom=Math.min(bounds.bottom,Math.max(startY,event.clientY));
      Object.assign(box.style,{left:left+'px',top:top+'px',width:(right-left)+'px',height:(bottom-top)+'px'});
      const hits=[];
      for(const [i,row] of Array.from($('objects').children).entries()){
        const r=row.getBoundingClientRect();
        if(r.top<bottom&&r.bottom>top&&r.left<right&&r.right>left)hits.push(objects[i].Key);
      }
      if(dy<0)hits.reverse();
      selectionRevision++;
      selectedKeys=new Set([...prior,...hits]);
      if(hits.length){rangeAnchor=hits[0];activeKey=hits.at(-1);}
      updateSelection();
    }
    function end(event){
      if(event.pointerId!==e.pointerId)return;
      grid.removeEventListener('pointermove',move);
      for(const type of ['pointerup','pointercancel','lostpointercapture'])grid.removeEventListener(type,end);
      box.remove();
      // The click generated immediately after pointerup would clear the range.
      setTimeout(()=>{if(rectangle===box)rectangle=null;},0);
    }
    grid.addEventListener('pointermove',move);
    for(const type of ['pointerup','pointercancel','lostpointercapture'])grid.addEventListener(type,end);
  });
  grid.addEventListener('click', e => {
    if (!rectangle && blank(e.target)) { clearSelection(); grid.focus({preventScroll:true}); }
  });
  grid.addEventListener('contextmenu', e => {
    if (e.target.closest('input:not([type=checkbox]),#more,.delete-folder-action')) return;
    if (blank(e.target) && (e.clientX || e.clientY)) clearSelection();
    objectMenu(e,grid);
  });
  $('upload').onclick = event => {
    if (!popup.hidden && invoker===$('upload')) { dismiss(true); return; }
    showPopup(event,$('upload'),fileItems(['upload-files','upload-folders']),true);
  };
  $('upload-files').onclick = action(()=>openUpload('files'));
  $('upload-folders').onclick = action(()=>openUpload('folder'));
  $('select-loaded').onclick = ()=>selectLoaded();
  $('invert-selection').onclick = ()=>selectLoaded(true);
  $('file-properties').onclick=()=>showTab($('properties-tab'));
  $('open-object').onclick = action(async()=>{if (selected) await openObject(selected);});

  const buckets=$('buckets');
  $('download-bucket').onclick=action(()=>downloadSelection(true));
  buckets.oncontextmenu = e => {
    const node=e.target.closest('.connection-row')?.querySelector('.connection-select');
    const opening=node && node.title!==bucket ? node.onclick() : null;
    const owner=profile, name=bucket, connection=connectionRequest;
    const invoke = fn => () => {
      if (profile===owner && name===bucket && connection===connectionRequest) return fn();
    };
    showPopup(e,node || buckets.querySelector('.active') || $('refresh-buckets'),[
      ['Open','Enter',invoke(()=>{prefix='';return browse(false,{resetSelection:true});}),!name,'bucket'],
      ['New bucket…','Ctrl+N',invoke(()=>$('new-bucket').click()),!owner,'plus'],
      ['Refresh buckets','F5',invoke(()=>$('refresh-buckets').click()),!owner,'refresh'],
      ['Download all files to…','Ctrl+Shift+D',async()=>{
        if(opening)await opening;
        return invoke(()=>downloadSelection(true))();
      },!name||(!opening&&!currentListing()),'download'],
      null,
      ['Delete bucket…','Del',invoke(()=>$('remove-bucket').click()),!name||deleting,'delete']
    ]);
  };

  // Keyboard commands belong to the active pane. Text boxes, dialog controls
  // and the browser's editing menus retain their native shortcuts.
  document.addEventListener('keydown', e => {
    if (e.defaultPrevented || e.altKey || document.querySelector('dialog[open]') || !popup.hidden ||
        e.target.closest('input:not([type=checkbox]),textarea,select,[contenteditable],#menubar details[open]')) return;
    const inBuckets=!!e.target.closest('#buckets,.bucket-bar');
    const inList=grid.contains(e.target);
    const inTasks=!!e.target.closest('#tasks-view');
    const key=e.key.toLowerCase(), ctrl=e.ctrlKey||e.metaKey;
    // Tabbing through another bucket or the toolbar doesn't select it.
    // Never dispatch a shortcut for a different, previously active row.
    if (inBuckets && (key==='delete' || (ctrl && key==='d' && e.shiftKey)) &&
        e.target.closest('.connection-select.active')?.title!==bucket) {
      e.preventDefault();
      return;
    }
    let id;
    if (key==='escape' && folderScan) {e.preventDefault();cancelFolderScan();return;}
    if (key==='f8') id='toggle-panel';
    else if (key==='f5') id=inBuckets?'refresh-buckets':'refresh';
    else if (inTasks) return;
    else if (ctrl && key==='d' && e.shiftKey) id='download-bucket';
    else if (ctrl && key==='u') id=e.shiftKey?'upload-folders':'upload-files';
    else if (ctrl && key==='n') id=inBuckets?'new-bucket':'new-folder';
    else if (inList && ctrl) id=({a:'select-loaded',i:'invert-selection',d:'download',p:'file-properties'})[key];
    else if (key==='delete' && !e.repeat && (inList || inBuckets)) id=inBuckets?'remove-bucket':'delete';
    else if (e.target===grid && key==='backspace') id='up';
    else if (e.target===grid && objects.length) {
      const i=objects.findIndex(o=>o.Key===activeKey);
      if(key==='enter'&&(i<0||selectedKeys.size!==1||!selectedKeys.has(activeKey)))return;
      if (i<0 && key==='arrowdown') {e.preventDefault();chooseObject(0);return;}
      objectKeydown(e,Math.max(0,i));
    }
    if (id) {
      e.preventDefault();
      if (!e.repeat) $(id).click();
    }
  });

  // Each task menu is bound to IDs, never to row positions after polling.
  const taskKeys=new Set();
  let taskAnchor=null;
  function visibleTasks() {
    return [...$('transfers').querySelectorAll('.transfer-row:not([hidden])')];
  }
  function paintTasks(){
    for(const {row} of transferRows.values()) {
      if(row.hidden) taskKeys.delete(row.dataset.id);
      row.classList.toggle('chosen-task',taskKeys.has(row.dataset.id));
    }
  }
  function chooseTask(row,event) {
    const rows=visibleTasks(),id=row.dataset.id;
    if(!event.ctrlKey&&!event.metaKey)taskKeys.clear();
    const start=rows.findIndex(r=>r.dataset.id===taskAnchor),end=rows.indexOf(row);
    if(event.shiftKey&&start>=0) {
      for(const r of rows.slice(Math.min(start,end),Math.max(start,end)+1))taskKeys.add(r.dataset.id);
    } else {
      if(taskKeys.has(id)) taskKeys.delete(id);else taskKeys.add(id);
      taskAnchor=id;
    }
    paintTasks();
    row.focus({preventScroll:true});
  }
  function allTasks(invert=false) {
    const keep=visibleTasks().map(r=>r.dataset.id).filter(id=>!invert||!taskKeys.has(id));
    taskKeys.clear();keep.forEach(id=>taskKeys.add(id));paintTasks();
  }
  const taskPane=document.querySelector('.task-scroll');
  taskPane.onclick=e=>{
    const row=e.target.closest('.transfer-row');
    if(row&&!e.target.closest('button'))chooseTask(row,e);
    else if(!row){taskKeys.clear();paintTasks();}
  };
  const canStartTask=t=>t.Status==='stopped';
  const canStopTask=t=>['running','queued'].includes(t.Status);
  const canCancelTask=t=>canStopTask(t)||['stopping','stopped'].includes(t.Status);
  async function transferControl(mode,ids){
    const result=await api('transfer-control',{Mode:mode,IDs:ids});
    await transfers();
    const count=result.Affected||0;
    const countLabel=count+' transfer'+(count===1?'':'s');
    const update={start:'Queued '+countLabel,stop:'Stop requested for '+countLabel,cancel:'Cancellation requested for '+countLabel};
    const summary=count?update[mode]:'No eligible transfers';
    message(result.Errors?.length?summary+' · Failed: '+result.Errors.join(' · '):summary);
  }
  function taskCommand(caption,route,eligible,shortcut=''){
    const ids=latest.filter(t=>taskKeys.has(t.ID)&&eligible(t)).map(t=>t.ID);
    return [caption,shortcut,async()=>{
      const targets=ids.filter(id=>latest.some(t=>t.ID===id&&eligible(t)));
      if(!targets.length)return;
      if(route==='start'||route==='stop'){
        await transferControl(route,targets);
        return;
      }
      const errors=[];
      for(const id of targets){
        const task=latest.find(t=>t.ID===id&&eligible(t));
        if(!task)continue;
        try{await api(route,{ID:id})}
        catch(err){errors.push(task.Key+': '+err.message)}
      }
      await transfers();
      if(errors.length)message(caption+' failed for '+errors.join(' · '));
    },!ids.length,route==='cancel'?'x':route==='stop'?'stop':'play'];
  }
  const cancelTasks=()=>taskCommand('Cancel selected','cancel',canCancelTask,'Ctrl+Z');
  taskPane.oncontextmenu=e=>{
    const row=e.target.closest('.transfer-row');
    if(!row){taskKeys.clear();paintTasks();}
    else if(!taskKeys.has(row.dataset.id))chooseTask(row,{});
    showPopup(e,row||$('tasks-tab'),[
      taskCommand('Start selected','start',canStartTask),
      taskCommand('Stop selected','stop',canStopTask),
      taskCommand('Retry selected','retry',t=>['failed','cancelled'].includes(t.Status)),
      cancelTasks(),null,
      ['Select all tasks','Ctrl+A',()=>allTasks(),!visibleTasks().length,'list'],
      ['Invert selection','Ctrl+I',()=>allTasks(true),!visibleTasks().length,'check']
    ]);
  };
  taskPane.onkeydown=e=>{
    if(e.altKey||e.target.closest('input,textarea,select,[contenteditable]'))return;
    if(e.ctrlKey && ['a','i'].includes(e.key.toLowerCase())){e.preventDefault();allTasks(e.key.toLowerCase()==='i');}
    if(e.ctrlKey&&!e.shiftKey&&e.key.toLowerCase()==='z'&&taskKeys.has(e.target.dataset.id)){
      e.preventDefault();
      const [,,cancel,disabled]=cancelTasks();
      if(!disabled&&!e.repeat)action(cancel)();
    }
    if(e.key===' '&&e.target.matches('.transfer-row')){e.preventDefault();chooseTask(e.target,e);}
  };

  const aside=$('storage-pane'), vertical=$('bucket-divider'), horizontal=$('task-divider');
  const layoutKey='harbor.panel-layout.v1';
  let layout={};
  try { layout=JSON.parse(localStorage.getItem(layoutKey))||{}; }catch{}
  function remember(){
    try{localStorage.setItem(layoutKey,JSON.stringify(layout));}catch{}
  }
  function arrange(){
    const hidden=!!profile&&layout.hideBuckets===true;
    aside.hidden=vertical.hidden=hidden;
    aside.parentElement.classList.toggle('without-buckets',hidden);
    $('toggle-buckets').textContent=hidden?'Show buckets panel':'Hide buckets panel';
    $('toggle-buckets').disabled=!profile;
    $('toggle-panel').textContent=(panel.open?'Hide':'Show')+' bottom panel (F8)';
    for (const [handle,field,min,max,measured] of [
      [vertical,'width',155,Math.max(155,Math.floor(innerWidth*0.48)),aside.offsetWidth],
      [horizontal,'height',105,Math.max(105,Math.floor(innerHeight*0.54)),tabPanel(activeTab).offsetHeight]
    ]) {
      const css=field==='width'?'--bucket-width':'--dock-height';
      const value=Math.min(max,Math.max(min,Number(layout[field])||measured));
      if(Number.isFinite(layout[field]))document.documentElement.style.setProperty(css,value+'px');
      else document.documentElement.style.removeProperty(css);
      handle.setAttribute('aria-valuemin',String(min));
      handle.setAttribute('aria-valuemax',String(max));
      handle.setAttribute('aria-valuenow',String(value));
    }
  }
  for(const handle of [vertical,horizontal]){
    const width=handle===vertical,field=width?'width':'height';
    const point=e=>width?e.clientX:-e.clientY;
    let drag=null;
    function resize(value){
      layout[field]=Math.max(+handle.getAttribute('aria-valuemin'),Math.min(+handle.getAttribute('aria-valuemax'),value));
      arrange();
    }
    handle.onclick=e=>{e.preventDefault();e.stopPropagation();};
    handle.onpointerdown=e=>{
      if(e.button!==0)return;
      e.preventDefault();handle.setPointerCapture(e.pointerId);
      drag=+handle.getAttribute('aria-valuenow')-point(e);
    };
    handle.onpointermove=e=>{if(drag!==null)resize(drag+point(e));};
    handle.onlostpointercapture=()=>{drag=null;remember();};
    handle.onkeydown=e=>{
      const delta=width?{ArrowLeft:-12,ArrowRight:12}:{ArrowDown:-12,ArrowUp:12};
      if(!delta[e.key])return;
      e.preventDefault();resize(+handle.getAttribute('aria-valuenow')+delta[e.key]);remember();
    };
  }
  $('toggle-buckets').onclick=()=>{layout.hideBuckets=!layout.hideBuckets;arrange();remember();};
  $('reset-layout').onclick=()=>{layout={};panel.open=true;arrange();remember();};
  if(layout.closed===true)panel.open=false;
  panel.ontoggle=()=>{
    layout.closed=!panel.open;
    if(!panel.open)cancelInspection();
    else if(activeTab===$('events-tab'))renderEvents();
    else inspectSelection();
    arrange();remember();
  };
  window.addEventListener('resize',arrange);
  const filters = document.querySelectorAll('#task-filters button');
  const bulkActions=[
    [$('start-all-tasks'),'start',canStartTask],
    [$('stop-all-tasks'),'stop',canStopTask],
    [$('cancel-all-tasks'),'cancel',canCancelTask]
  ];
  let filter = 'all', latest = [], bulkPending=false;
  function taskGroup(t){
    if(t.Status==='stopping'||t.Status==='cancelling')return 'running';
    if(t.Status==='completed'||t.Status==='cancelled')return t.SaveError||t.CleanupError?'failed':'history';
    return t.Status;
  }
  function matchesFilter(t,view){
    if(view==='history')return t.Status==='completed'||t.Status==='cancelled';
    return view==='all'?taskGroup(t)!=='history':taskGroup(t)===view;
  }
  function updateBulkActions(){
    const stopping=latest.some(t=>t.Status==='stopping');
    for(const [control,mode,eligible] of bulkActions){
      control.disabled=bulkPending||(mode==='start'&&stopping)||!latest.some(eligible);
    }
  }
  for(const [control,mode,eligible] of bulkActions){
    control.onclick=action(async()=>{
      if(control.disabled)return;
      bulkPending=true;
      updateBulkActions();
      try{
        let ids;
        if(mode==='cancel'){
          const current=await api('transfers');
          ids=current.filter(eligible).map(t=>t.ID);
          const count=ids.length;
          if(!count||!await askQuestion(
            'Cancel '+count+' transfer'+(count===1?'':'s')+'?',
            'This cancels unfinished transfers across all connections, including stopped tasks. Files already saved and objects already uploaded stay in place.',
            'Cancel transfers','Keep transfers'
          ))return;
        }
        await transferControl(mode,ids);
      }finally{
        bulkPending=false;
        updateBulkActions();
      }
    });
  }
  function applyFilter() {
    const counts = new Map();
    let pending=0,visible=0;
    for (const t of latest) {
      const group=taskGroup(t);
      counts.set(group, (counts.get(group) || 0) + 1);
      if(group!=='history')pending++;
      const show=matchesFilter(t,filter);
      transferRows.get(t.ID).row.hidden=!show;
      if(show)visible++;
    }
    counts.set('all',pending);
    $('task-count').textContent='('+pending+')';
    $('task-history-label').hidden=filter!=='history';
    for (const item of filters) {
      const key = item.dataset.filter, count = counts.get(key) || 0;
      item.querySelector('span').textContent = '(' + count + ')';
      item.setAttribute('aria-pressed', String(key === filter));
    }
    $('no-matches').hidden=!latest.length||visible>0;
    $('no-matches').textContent=filter==='all'?'No pending tasks. See Transfer history in View.':'No tasks match this view.';
    for(const id of taskKeys) if(!transferRows.has(id))taskKeys.delete(id);
    paintTasks();
  }
  for (const item of filters) item.onclick = () => { filter = item.dataset.filter; applyFilter(); };
  $('task-history').onclick=()=>{
    filter='history';
    showTab($('tasks-tab'));
    applyFilter();
  };
  if(desktopShell){
    const menu=$('tools-menu'),check=$('notify-batches'),status=$('notify-status');
    $('windows-alerts').hidden=false;
    let request=0,saving=false,timer;
    async function notifications(change){
      if(saving)return;
      const revision=++request;
      clearTimeout(timer);
      if(change){
        saving=true;
        check.setAttribute('aria-disabled','true');
        status.textContent='Saving…';
      }
      try{
        const state=await api('desktop-notifications',change||{});
        if(revision!==request)return;
        check.checked=state.Enabled;
        check.disabled=false;
        if(status.textContent!==state.Message)status.textContent=state.Message;
        if(menu.open&&state.Enabled)timer=setTimeout(()=>{if(menu.open)notifications()},1500);
      }catch{
        if(revision!==request)return;
        // The response may have been lost after saving. Re-read before
        // presenting a checked box as the current preference.
        check.disabled=true;
        status.textContent='Could not verify notifications. Reopen Tools to retry. Tasks is still available.';
        if(change){
          const warning='Could not verify the change. Check the Windows notifications setting.';
          message(warning);
          timer=setTimeout(()=>notifications(),500);
        }
      }finally{
        if(change){saving=false;check.removeAttribute('aria-disabled')}
      }
    }
    check.onclick=e=>{if(saving)e.preventDefault()};
    check.onchange=()=>notifications({Enabled:check.checked});
    menu.addEventListener('toggle',()=>{if(menu.open)notifications();else clearTimeout(timer)});
    window.runtime.EventsOn?.('harbor:show-transfers',async()=>{
      // Activation is navigation only. Never disturb a pending review.
      if(document.querySelector('dialog[open]'))return;
      await transfers();
      if(document.querySelector('dialog[open]'))return;
      closeMenus();dismiss();
      filter=latest.some(t=>taskGroup(t)!=='history')||!latest.length?'all':'history';
      showTab($('tasks-tab'));
      applyFilter();
      $('tasks-tab').focus({preventScroll:true});
    });
  }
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
    logTransfers(list);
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
      entry.row.dataset.id=t.ID;
      entry.row.tabIndex=0;
      entry.name.title = entry.context.textContent;
    }
    $('total-speed').textContent = speed ? '≈ ' + formatBytes(speed) + '/s' : '';
    // A stalled request never reaches the error handler. Expire the last
    // observation even if the next poll has yet to return.
    clearTimeout(rateExpiry);
    if (list.some(t => t.Status === 'running')) rateExpiry = setTimeout(clearRates, sampleLifetime);
    if (reveal && !matchesFilter(reveal,filter)) filter = 'all';
    applyFilter();
    updateBulkActions();
    if (reveal) {
      showTab($('tasks-tab'));
      const pane = document.querySelector('.task-scroll');
      const row = transferRows.get(reveal.ID).row;
      const header = pane.querySelector('.task-columns');
      pane.scrollTop += row.getBoundingClientRect().top - header.getBoundingClientRect().bottom;
    }
    // A status change can remove Retry or Cancel. Keep keyboard users in
    // Tasks without moving focus onto a different file's action.
    if (previousFocus && (!previousFocus.isConnected || previousFocus.closest('.transfer-row')?.hidden) &&
        (document.activeElement===document.body || document.activeElement===previousFocus)) {
      ($('task-filters').querySelector('[aria-pressed=true]')||$('task-filters').querySelector('[data-filter=all]'))
        .focus({preventScroll: true});
    }
  }
  arrange();
  accountsChanged();
  update();
  applyFilter();
  updateBulkActions();
  return {icon, accountsChanged, update, updateTasks, clearRates, revealLocation, objectMenu, inspectSelection, logEvent};
})();
// Load history before the first second of interaction so a fast transfer
// cannot be mistaken for a completed task from an earlier session.
transfers();
