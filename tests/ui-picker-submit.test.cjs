// Run: node --test tests/ui-picker-submit.test.cjs
// Optional native coverage: HARBOR_TEST_CHROMIUM=/path/to/chromium (otherwise autodetected).
// Every API is mocked; Chromium uses a disposable profile and never opens Harbor.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const os = require('node:os');
const {spawnSync} = require('node:child_process');
const {pathToFileURL} = require('node:url');

const markup = fs.readFileSync(path.join(__dirname, '../frontend/index.html'), 'utf8');
const source = fs.readFileSync(path.join(__dirname, '../frontend/app.js'), 'utf8');

// This small DOM model covers only the activation semantics needed here: an
// untyped button defaults to submit, and submission follows the synchronous click
// handler without waiting for its promise. The optional Chromium test below also
// exercises native form ownership, constraint validation, and browser events.
class Element {
 constructor(tag = 'div') {
  this.tag = tag; this.children = []; this.dataset = {}; this.attributes = {};
  this.listeners = {}; this.value = ''; this.disabled = false; this.classes = new Set();
  this.classList = {add: value => this.classes.add(value), remove: value => this.classes.delete(value)};
 }
 get type() { return this.attributes.type || (this.tag === 'button' ? 'submit' : 'text'); }
 set type(value) { this.attributes.type = value; }
 set textContent(value) { this.text = String(value); this.replaceChildren(); }
 get textContent() { return this.children.length ? this.children.map(e => e.textContent).join('') : this.text || ''; }
 append(...elements) { for (const e of elements) { e.parentElement = this; this.children.push(e); } }
 replaceChildren(...elements) { for (const e of this.children) e.parentElement = null; this.children = []; this.append(...elements); }
 remove() { if (this.parentElement) this.parentElement.children = this.parentElement.children.filter(e => e !== this); this.parentElement = null; }
 setAttribute(name, value) {
  this.attributes[name] = value;
  if (['disabled', 'hidden', 'required'].includes(name)) this[name] = true;
  if (['id', 'value'].includes(name)) this[name] = value;
 }
 addEventListener(name, listener) { (this.listeners[name] ||= []).push(listener); }
 closest(tag) { for (let e = this; e; e = e.parentElement) if (e.tag === tag) return e; return null; }
 showModal() { this.open = true; }
 close() { this.open = false; }
 dispatch(name, properties = {}) {
  const event = {target: this, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, ...properties};
  this['on' + name]?.(event);
  for (const listener of this.listeners[name] || []) listener(event);
  return event;
 }
 click() {
  if (this.disabled) return;
  const event = this.dispatch('click');
  if (!event.defaultPrevented && this.tag === 'button' && this.type === 'submit') {
   this.closest('form')?.dispatch('submit', {submitter: this});
  }
 }
}

function modelDocument() {
 const elements = new Map(), root = new Element('document'), stack = [root];
 const voidTags = new Set(['area', 'base', 'br', 'col', 'embed', 'hr', 'img', 'input', 'link', 'meta', 'param', 'source', 'track', 'wbr']);
 // The real HTML supplies the form ancestry and explicit button attributes.
 for (const token of markup.matchAll(/<(\/?)([a-z][\w-]*)\b([^>]*)>/gi)) {
  const [, closing, tag, attributes] = token;
  if (closing) { stack.pop(); continue; }
  const element = new Element(tag);
  for (const match of attributes.matchAll(/([^\s=]+)(?:="([^"]*)")?/g)) element.setAttribute(match[1], match[2] || '');
  if (element.id) elements.set(element.id, element);
  stack.at(-1).append(element);
  if (!voidTags.has(tag)) stack.push(element);
 }
 return {getElementById: id => elements.get(id), createElement: tag => new Element(tag)};
}

function fixtureAPI() {
 const fixture = {downloads: [], uploads: [], confirmations: [], saveSubmits: 0, uploadSubmits: 0};
 let held;
 fixture.holdLocation = (route, path) => {
  let release;
  const promise = new Promise(resolve => release = resolve);
  held = {route, path, promise};
  return () => { held = null; release(); };
 };
 fixture.confirm = text => { fixture.confirmations.push(text); return true; };
 fixture.fetch = async (url, options) => {
  if(url.startsWith('/api/desktop-'))(fixture.desktopCalls??=[]).push(url);
  if(options.headers['X-Harbor-Batch'])(fixture.entries??=[]).push([url.split('?')[0],options.headers['X-Harbor-Batch']]);
  if (url.startsWith('/api/upload?')) {
   const query = new URL(url, 'http://localhost').searchParams;
   const request = {ProfileID:query.get('profile'),Bucket:query.get('bucket'),Key:query.get('key'),ConnectionIdentity:query.get('identity'),file:options.body};
   if(fixture.onUpload) await fixture.onUpload(request);
   fixture.uploads.push(request); return {ok:true,json:async()=> 'fixture-upload'};
  }
  const route = url.slice(url.lastIndexOf('/') + 1), request = JSON.parse(options.body);
  if (held?.route === route && held.path === request.Path) await held.promise;
  let value;
  if (route === 'profiles') value = fixture.profiles || [{ID: 'fixture-profile', Name: 'Fixture', Identity: 'fixture-profile-identity'}];
  else if (route === 'buckets') value = fixture.onBuckets ? await fixture.onBuckets() : fixture.buckets || ['fixture-bucket'];
  else if (route === 'browse') value = {Objects: fixture.objects || [{Key: request.Prefix+'report.txt', Size: 4, ETag: 'fixture-etag', Folder: false}], Next: '', ConnectionIdentity: 'fixture-listing-identity'};
  else if (route === 'open') {
   (fixture.opens ??= []).push(request);
   if (fixture.onOpen) await fixture.onOpen(request);
   value = {ID:'temporary-copy'};
  }
  else if (route === 'object-info') {
   (fixture.info ??= []).push(request);
   value = fixture.onInfo ? await fixture.onInfo(request) : {Rows:[[request.Kind,'example value']]};
  }
  else if(route==='transfer-tuning'){
   value={Mode:'fixed',Scheduler:{ActiveBulk:0,WaitingBulk:0,BulkLimit:2},Resources:{LogicalCPUs:4}};
  }
  else if(route==='desktop-reveal'){
   (fixture.reveals??=[]).push(request);
   value=await fixture.onReveal(request);
  }
  else if(route==='desktop-notifications'){
   (fixture.notificationRequests??=[]).push(request);
   value=await fixture.onNotifications(request);
  }
  else if (route === 'desktop-batch') {
   (fixture.batches??=[]).push(request);
   value=fixture.onBatch?await fixture.onBatch(request):request.ID?'':'review-'+fixture.batches.length;
  } else if (route === 'desktop-save-pick') {
   (fixture.savePicks??=[]).push(request);
   value=fixture.onSavePick?await fixture.onSavePick(request):{Unavailable:true};
  } else if(route==='desktop-save-item'){
   fixture.downloads.push(request);
   value=fixture.onSaveItem?await fixture.onSaveItem(request):{ID:'native-result'};
  } else if(route==='desktop-save-release'){
   (fixture.closedSaves??=[]).push(request.ID);value=null;
  } else if (route === 'save-locations') {
   if(fixture.saveLocationError)throw Error(fixture.saveLocationError);
   const folder = request.Path || '/fixture/save';
   value = {Path: folder, Home: '/fixture/save', Parent: '/fixture/save', Folders: folder === '/fixture/save' ? ['subfolder'] : []};
  } else if (route === 'desktop-upload-drop') {
   (fixture.drops??=[]).push(request);
   value=await fixture.onDrop(request);
  } else if (route === 'desktop-upload-pick') {
   (fixture.nativePicks??=[]).push(request);
   value=fixture.onNativePicker?await fixture.onNativePicker(request):{unavailable:true};
  } else if (route === 'upload-locations') {
   const folder = request.Path || '/fixture/upload';
   value = {LocationID:'location'+folder, Path:folder, Home:'/fixture', Parent:'/fixture', Folders:['reports'], Files:[{Name:'upload.txt',Size:4},{Name:'second.txt',Size:6}]};
  } else if (route === 'upload-release') {
   if(request.DropID)(fixture.releasedDrops??=[]).push(request.DropID);
   (fixture.released ??= []).push(...request.Tickets);value=null;
  } else if (route === 'upload-selection') {
   value=fixture.onPicker?await fixture.onPicker(request):request.Folder?
    [{name:'data.txt',path:'reports/nested/data.txt',size:7,ticket:'nested'}]:
    request.Names.map(name=>({name,path:name,size:4,ticket:'selected-'+name}));
  } else if (route === 'download') {
   fixture.downloads.push(request);
   value = {ID:'fixture-download',Path:request.Path+'/'+request.Name,NeedsOverwrite:!!fixture.existing&&!request.Overwrite};
  }
  else if(route==='create-folder'){(fixture.created??=[]).push(request);value=request.Prefix+request.Key+'/';}
  else if (route === 'upload-folder') { if(fixture.onMarker)await fixture.onMarker(request);(fixture.markers ??= []).push(request); value = null; }
  else if (route === 'upload-local') { if(fixture.onUpload)await fixture.onUpload(request);fixture.uploads.push(request); value = 'fixture-upload'; }

  else if (route === 'retry' || route === 'cancel') {
   (fixture.actions ??= []).push(route+' '+request.ID);
   if(fixture.failAction===request.ID)throw Error('Staged file unavailable');
   value=null;
  }
  else if (route === 'transfer-control') {
   (fixture.controls??=[]).push(request);
   const states={start:{stopped:'running'},stop:{running:'stopped',queued:'stopped'},cancel:{running:'cancelled',queued:'cancelled',stopped:'cancelled'}};
   let Affected=0;
   for(const task of fixture.tasks||[]){
    if((!request.IDs||request.IDs.includes(task.ID))&&states[request.Mode][task.Status]){
     task.Status=states[request.Mode][task.Status];
     Affected++;
    }
   }
   value={Affected};
  }
  else if (route === 'transfers') { if(fixture.onTransfers) await fixture.onTransfers(); value = fixture.tasks || []; }
  else throw Error('Unexpected fixture route: ' + route);
  return {ok: true, json: async () => value};
 };
 return fixture;
}

async function settle() { await new Promise(resolve => setTimeout(resolve, 0)); }

async function selectFixture(document) {
 const get = id => document.getElementById(id);
 await settle(); get('profiles').children[0].children[0].click();
 await settle(); get('buckets').children[0].children[0].click();
 await settle(); get('objects').children[0].click(); await settle();
}

function recordSubmissions(document, fixture) {
 document.getElementById('save-form').addEventListener('submit', () => fixture.saveSubmits++);
 document.getElementById('upload-form').addEventListener('submit', () => fixture.uploadSubmits++);
}

async function exerciseSave(document, fixture, check) {
 const get = id => document.getElementById(id);
 get('download').click(); await settle();
 check(get('save-dialog').open, 'Download opens Save');
 check(fixture.downloads.length === 0, 'Opening Save does not queue a download');
 const release = fixture.holdLocation('save-locations', '/fixture/save/subfolder');
 get('save-folders').children[0].click(); await settle();
 check(fixture.saveSubmits === 0, 'Choosing a Save subfolder must not submit while its listing is pending');
 check(fixture.downloads.length === 0, 'Choosing a Save subfolder must not queue into the previous folder');
 check(get('save-confirm').disabled, 'Save here is disabled while folder navigation is pending');
 release(); await settle();
 check(get('save-path').value === '/fixture/save/subfolder', 'Save navigation reaches the chosen folder');
 check(get('save-dialog').open, 'Save remains open after navigation');
 check(fixture.downloads.length === 0, 'Completed Save navigation does not queue');
 check(get('save-confirm').type === 'submit', 'Save here remains an explicit submit control');
 get('save-confirm').click(); await settle();
 check(fixture.saveSubmits === 1, 'Save here submits exactly once');
 check(fixture.downloads.length === 1, 'Save here queues exactly one download');
 check(fixture.downloads[0].Path === '/fixture/save/subfolder', 'Save here uses the chosen folder');
 check(fixture.downloads[0].Name === 'report.txt', 'Save here retains the filename');
 check(fixture.downloads[0].ConnectionIdentity === 'fixture-listing-identity', 'Save uses the actual reviewed listing identity');
 check(!get('save-dialog').open, 'Successful Save closes the dialog');
}

async function dropFiles(document,files){
 await document.getElementById('upload-dropzone').ondrop({preventDefault(){},dataTransfer:{files}});
}
async function exerciseUpload(document, fixture, check) {
 const get=id=>document.getElementById(id);
 get('upload').click();await settle();
 if(document.querySelector){
  check(!get('action-menu').hidden && !get('upload-dialog').open,'The Upload button opens the flyout before choosing files');
  get('action-menu').querySelector('button').click();await settle();
 }else await get('upload-add-files').onclick();
 check(get('upload-dialog').open&&get('local-dialog').open,'The same local chooser opens above review');
 check(get('upload-confirm').disabled&&get('local-add').disabled,'Empty selection cannot submit');
 get('local-items').children[0].children[0].click();await settle();
 check(get('local-path').value==='/fixture/upload/reports'&&!fixture.uploadSubmits,'Folder navigation does not submit');
 get('local-downloads').click();await settle();
 get('local-items').children[1].children[0].click();
 get('local-items').children[2].children[0].click();
 check(get('local-count').textContent==='2 selected','Multiple files can be selected');
 get('local-add').click();await settle();
 check(!get('local-dialog').open&&get('upload-rows').children.length===2,'Add does not transfer');
 if(document.activeElement){
  check(document.activeElement===get('upload-review'),'Adding files focuses the review, never the submit button');
  const dialog=get('upload-dialog').getBoundingClientRect();
  for(const id of ['upload-connection','upload-destination','upload-warning','upload-confirm']){
   const rect=get(id).getBoundingClientRect();
   check(rect.height>0&&rect.top>=dialog.top&&rect.bottom<=dialog.bottom,'Upload review shows '+id);
  }
 }
 get('upload-add-folder').click();await settle();
 check(get('local-dialog').open&&!get('local-current').disabled,'Current folder can be chosen');
 get('local-items').children[0].children[0].click();
 get('local-add').click();await settle();
 check(get('upload-rows').children.length===3,'Files and folders accumulate in one review list');
 check(fixture.uploads.length===0&&fixture.uploadSubmits===0,'Selecting files never submits');
 check(get('upload-destination').textContent==='s3://fixture-bucket/','Exact destination is visible');
 check(get('upload-confirm').type==='submit','Upload is an explicit submit control');
 get('upload-confirm').click();await settle();
 check(fixture.uploadSubmits===1,'Explicit Upload submits exactly once');
 check(fixture.confirmations.length===0,'The review screen is the single confirmation');
 check(fixture.uploads.length===3,'Each selected file is queued');
 check(fixture.uploads[0].Ticket==='selected-upload.txt'&&!fixture.uploads[0].Path,'Only a grant reaches upload-local');
 check(fixture.uploads[2].Key==='reports/nested/data.txt','Folder paths are preserved');
 check(fixture.markers.map(r=>r.Key).join(',')==='reports/,reports/nested/','Folder markers include each parent');
 check(fixture.markers.every(r=>r.ConnectionIdentity==='fixture-listing-identity'),'All markers are bound to the reviewed identity');
 check(fixture.uploads[0].Bucket==='fixture-bucket','Destination remains bound to the reviewed bucket');
 check(!get('upload-dialog').open,'Successful uploads close the workspace');
}
async function modelFixture(native=false) {
 const document = modelDocument(), fixture = fixtureAPI();
 const context = {document, fetch: fixture.fetch, confirm: fixture.confirm, location: {hash: '#fixture', pathname: '/'}, sessionStorage: {getItem() {}, setItem() {}}, history: {replaceState() {}}, setInterval() {}, setTimeout, clearTimeout, URL, URLSearchParams};
 if(native)context.window={runtime:{}};
 vm.createContext(context); vm.runInContext(source, context);
 recordSubmissions(document, fixture); await selectFixture(document);
 return {document, fixture, context};
}

test('Show in Explorer sends only a completed desktop download ID and survives polling',async()=>{
 for(const desktop of [false,true]){
  const {document,fixture,context}=await modelFixture(desktop);
  const saved={ID:'file',Key:'source.txt',Bucket:'other',Direction:'download',Status:'completed',SavedPath:'/renamed.txt',CanReveal:true};
  fixture.tasks=[saved,...[{OpenCopy:true},{CanReveal:false},{SaveError:'failed'},{Direction:'upload'},{Status:'cancelled'},{Status:'running'}].map((m,i)=>({...saved,...m,ID:'no-'+i}))];
  await context.transfers();
  const entries=vm.runInContext('[...transferRows.values()]',context);
  const buttons=entries.flatMap(entry=>entry.notice.children);
  assert.equal(buttons.length,desktop?1:0);
  if(!desktop)continue;
  const show=buttons[0];
  assert.match(show.attributes['aria-label'],/Show in Explorer.*renamed/);
  let finish;
  fixture.onReveal=()=>new Promise(resolve=>finish=resolve);
  show.click();show.click();
  await context.transfers();
  assert.equal(entries[0].notice.children[0],show);
  assert.deepEqual(fixture.reveals,[{ID:'file'}]);
  finish(true);await settle();
  assert.match(document.getElementById('message').textContent,/Requested selection/);
  saved.CanReveal=false;await context.transfers();
  assert.equal(entries[0].notice.children.length,0);
  show.click();await settle();
  assert.equal(fixture.reveals.length,1);
  assert.equal(fixture.opens,undefined);
 }
});

test('desktop duplicate labels survive reordered profiles and identify the account before deletion',async()=>{
 const {document,fixture,context}=await modelFixture(true);
 const get=id=>document.getElementById(id);
 const id='abcdef'+'1'.repeat(26),other='abcdef'+'0'.repeat(26);
 const account={ID:id,Name:'Main  storage ',Endpoint:'https://fixture.example',Region:'us-west-1'};
 fixture.profiles=[account,{...account,ID:other,Name:'Main storage'},{...account,ID:'older',Name:'#abcdef · Main storage'}];
 const labels=async()=>{
  await vm.runInContext('profiles()',context);
  return Object.fromEntries(get('profiles').children.map(row=>{
   const [button,menu]=row.children;
   assert.equal(menu.children[0].attributes['aria-label'],'Actions for '+button.title);
   return [button.dataset.profile,button.title];
  }));
 };
 const initial=await labels();
 assert.equal(new Set(Object.values(initial)).size,3,'handle both ID prefix and literal name collisions');
 fixture.profiles.reverse();
 assert.deepEqual(await labels(),initial,'reload in a different order');
 const row=get('profiles').children.find(row=>row.children[0].dataset.profile===id);
 row.children[0].click();await settle();
 const name=get('workspace-name').textContent;
 assert.equal(name+' · '+get('workspace-description').textContent,initial[id]);
 assert.equal(account.Name,'Main  storage ','stored profile is untouched');
 row.children[1].children[1].children[1].click();await settle();
 assert.equal(get('question-title').textContent,'Delete connection “'+name+'”?');
 assert.ok(get('question-text').textContent.includes(account.Endpoint+' · '+account.Region));
 get('question-no').click();await settle();
 assert.equal(get('question-dialog').open,false);
});

test('only the Windows desktop shell uses native dialogs and shared fallback stays available',()=>{
 assert.doesNotMatch(markup,/<input\b[^>]*type\s*=\s*["']?file\b/i);
 const js=fs.readdirSync(path.join(__dirname,'../frontend')).filter(n=>n.endsWith('.js')).map(n=>fs.readFileSync(path.join(__dirname,'../frontend',n),'utf8')).join('\n');
 assert.doesNotMatch(js,/\b(?:alert|prompt|confirm|showDirectoryPicker|showOpenFilePicker|showSaveFilePicker)\s*\(/);
 const shell=fs.readdirSync(path.join(__dirname,'..')).filter(n=>n.endsWith('.go')&&!n.endsWith('_test.go')&&!n.endsWith('_windows.go')).map(n=>fs.readFileSync(path.join(__dirname,'..',n),'utf8')).join('\n');
 assert.doesNotMatch(shell,/\b(?:OpenDirectoryDialog|OpenMultipleFilesDialog|OpenFileDialog|SaveFileDialog|MessageDialog|MessageBox)\s*\(/);
 for(const id of ['local','upload','save','folder','question'])assert.ok(markup.includes('<dialog id="'+id+'-dialog" aria-labelledby='));
});

test('a failed opt-out warns even after Tools closes and can save Off without enabling again',async()=>{
 const {fixture,document,context}=await modelFixture(true),get=id=>document.getElementById(id);
 const check=get('notify-batches'),retry=get('notify-retry'),menu=get('tools-menu');
 for(const item of [check,retry])item.removeAttribute=key=>delete item.attributes[key];
 vm.runInContext('initNotificationSettings()',context);
 let release;
 fixture.onNotifications=()=>new Promise(resolve=>release=resolve);
 menu.open=true;menu.dispatch('toggle');
 release({Enabled:true,Message:'On'});await settle();
 check.checked=false;
 const pending=check.onchange();
 menu.open=false;menu.dispatch('toggle');
 release({Enabled:false,Unsaved:true,Message:'Off for now'});await pending;
 assert.match(get('message').textContent,/off for this session.*Retry saving Off/);
 assert.equal(check.checked,false);assert.equal(retry.hidden,false);
 fixture.onNotifications=async()=>({Enabled:false,Unsaved:true,Message:'Off for now'});
 menu.open=true;menu.dispatch('toggle');await settle();
 fixture.onNotifications=async()=>({Enabled:false,Unsaved:false,Message:'Off'});
 await retry.onclick();
 assert.deepEqual(fixture.notificationRequests,[{},{Enabled:false},{},{Enabled:false}]);
 assert.equal(check.checked,false);assert.equal(retry.hidden,true);
 assert.doesNotMatch(get('message').textContent,/Retry saving Off/);
});

test('default-submit model activates before an async click handler finishes', async () => {
 const form = new Element('form'), button = new Element('button'), events = [];
 form.append(button); form.onsubmit = () => events.push('submit');
 button.onclick = async () => { await Promise.resolve(); events.push('click finished'); };
 button.click(); assert.deepEqual(events, ['submit']);
 await settle(); assert.deepEqual(events, ['submit', 'click finished']);
 events.length = 0; button.type = 'button'; button.click();
 assert.deepEqual(events, []); await settle(); assert.deepEqual(events, ['click finished']);
 button.type = 'submit'; events.length = 0; button.onclick = e => e.preventDefault(); button.click();
 assert.deepEqual(events, [], 'preventDefault suppresses submission');
 button.onclick = undefined; button.disabled = true; button.click();
 assert.deepEqual(events, [], 'disabled buttons do not activate');
});

test('shared chooser stages by ticket, preserves nested keys and retries failed preparation',async()=>{
 const {document,fixture}=await modelFixture(true),get=id=>document.getElementById(id);
 fixture.onPicker=async request=>{assert.equal(request.Folder,true);return [{name:'large.bin',size:731*1024**2,path:'Downloads/nested/large.bin',ticket:'review'}]};
 get('upload').click();await get('upload-add-folder').onclick();await get('local-current').onclick();
 assert.equal(get('upload-rows').children.length,1);assert.equal(fixture.uploads.length,0);
 fixture.onUpload=async()=>{throw Error('File is no longer available')};
 await get('upload-form').onsubmit({preventDefault(){}});
 assert.match(get('upload-error').textContent,/File is no longer available/);assert.equal(get('upload-confirm').disabled,false);
 fixture.onUpload=null;await get('upload-form').onsubmit({preventDefault(){}});
 assert.equal(fixture.uploads.length,1);assert.equal(fixture.uploads[0].Key,'Downloads/nested/large.bin');assert.equal(fixture.uploads[0].Ticket,'review');assert.equal(fixture.uploads[0].Path,undefined);assert.equal(fixture.uploads[0].ConnectionIdentity,'fixture-listing-identity');
 assert.equal(get('upload-dialog').open,false);
});

test('both shells preserve an empty nested directory with no placeholder file upload',async()=>{
 for(const desktop of [true,false]){
  const {document,fixture}=await modelFixture(desktop),get=id=>document.getElementById(id);
  fixture.onPicker=async()=>[{name:'Empty',path:'Bundle/Empty',size:0,folder:true}];
  get('upload').click();await get('upload-add-folder').onclick();await get('local-current').onclick();
  assert.equal(get('upload-rows').children.length,1);
  assert.equal(fixture.markers,undefined,'no remote changes before review');
  await get('upload-form').onsubmit({preventDefault(){}});
  assert.deepEqual(fixture.markers.map(m=>m.Key),['Bundle/','Bundle/Empty/']);
  assert.equal(fixture.uploads.length,0);assert.equal(get('upload-dialog').open,false);
 }
});

test('chooser errors and late results cannot populate a cancelled or reopened draft',async()=>{
 const {document,fixture}=await modelFixture(true),get=id=>document.getElementById(id);
 get('upload').click();fixture.onPicker=async()=>{throw Error('Cannot read folder')};
 await get('upload-add-folder').onclick();await get('local-current').onclick();
 assert.match(get('local-error').textContent,/Cannot read folder/);assert.equal(get('local-current').disabled,false);
 let release;fixture.onPicker=()=>new Promise(resolve=>release=resolve);
 const pending=get('local-current').onclick();await settle();get('local-cancel').click();get('upload-cancel').click();get('upload').click();
 release([{name:'late.txt',size:1,path:'Downloads/late.txt',ticket:'late'}]);await pending;await settle();
 assert.deepEqual(fixture.released,['late']);
 assert.equal(get('upload-dialog').open,true);assert.equal(get('upload-rows').children.length,0);assert.equal(get('upload-add-folder').disabled,false);
});
test('Windows selection adds multiple files and a folder to one unsubmitted review',async()=>{
 const {document,fixture}=await modelFixture(true),get=id=>document.getElementById(id);
 fixture.onNativePicker=async request=>({entries:request.Folder?
  [{path:'Bundle/Empty',name:'Empty',size:0,folder:true},{path:'Bundle/test.bin',name:'test.bin',size:731*1024**2,ticket:'nested'}]:
  [{path:'a',name:'a',size:1,ticket:'a'},{path:'b',name:'b',size:2,ticket:'b'}]});
 get('upload').click();
 await get('upload-add-files').onclick();
 await get('upload-add-folder').onclick();
 assert.deepEqual(fixture.nativePicks.map(p=>p.Folder),[false,true]);
 for(const pick of fixture.nativePicks){
  assert.deepEqual(Object.keys(pick).sort(),['Bucket','ConnectionIdentity','Folder','Prefix','ProfileID']);
  assert.equal(pick.ConnectionIdentity,'fixture-listing-identity');
 }
 assert.equal(get('upload-rows').children.length,4);
 assert.ok(!get('local-dialog').open);assert.equal(fixture.uploads.length,0);assert.equal(fixture.markers,undefined);
 fixture.onNativePicker=async()=>({entries:[]});
 let focus='';
 get('upload-add-folder').focus=()=>{focus='picker'};
 get('upload-error').focus=()=>{focus='error'};
 await get('upload-add-folder').onclick();
 assert.equal(focus,'picker');
 assert.equal(get('upload-rows').children.length,4);assert.ok(!get('local-dialog').open);
 await get('upload-form').onsubmit({preventDefault(){}});
 assert.deepEqual(fixture.uploads.map(u=>u.Ticket),['a','b','nested']);
 assert.deepEqual(fixture.markers.map(m=>m.Key),['Bundle/','Bundle/Empty/']);
});
test('native errors do not open another picker and a late selection is released exactly once',async()=>{
 const {document,fixture}=await modelFixture(true),get=id=>document.getElementById(id);
 get('upload').click();fixture.onNativePicker=async()=>{throw Error('changed during selection')};
 const feedback=[];
 get('upload-error').focus=()=>feedback.push('focused');
 get('upload-error').scrollIntoView=()=>feedback.push('visible');
 await get('upload-add-files').onclick();
 assert.deepEqual(feedback,['focused','visible']);
 assert.match(get('upload-error').textContent,/changed during selection/);assert.ok(!get('local-dialog').open);
 let release;fixture.onNativePicker=()=>new Promise(resolve=>release=resolve);
 const pending=get('upload-add-files').onclick();await settle();
 await get('upload-add-folder').onclick();assert.equal(fixture.nativePicks.length,2);
 get('upload-cancel').click();get('upload').click();
 release({entries:[{path:'late',name:'late',size:1,ticket:'late'}]});await pending;await settle();
 assert.deepEqual(fixture.released,['late']);assert.equal(get('upload-rows').children.length,0);
 assert.equal(get('upload-add-files').disabled,false); assert.equal(fixture.uploads.length,0);
});
test('browser pickers never request private desktop routes',async()=>{
 const {document,fixture}=await modelFixture();
 await exerciseSave(document,fixture,assert.ok);
 await exerciseUpload(document,fixture,assert.ok);
 assert.doesNotMatch(document.getElementById('local-help').textContent,/Windows picker unavailable/);
 assert.equal(fixture.desktopCalls,undefined);
});

test('unavailable Windows pickers explain fallback and still require explicit submission',async()=>{
 const {document,fixture}=await modelFixture(true),get=id=>document.getElementById(id);
 await exerciseSave(document,fixture,assert.ok);
 assert.match(get('save-hint').textContent,/Windows picker unavailable/);
 assert.equal(fixture.savePicks.length,1);
 assert.equal(get('save-name').readOnly,false);
 await exerciseUpload(document,fixture,assert.ok);
 assert.deepEqual(fixture.nativePicks.map(p=>p.Folder),[false,true]);
 assert.match(get('local-help').textContent,/Windows picker unavailable/);
 assert.equal(fixture.entries.length,6); // one download, two markers and three uploads
});
function explorerDrop(files,overrides={}){
 return {isTrusted:true,preventDefault(){},stopPropagation(){},dataTransfer:{types:['Files'],files},...overrides};
}
test('Explorer drop opens one review, keeps its destination and releases duplicate tickets',async()=>{
 const {document,fixture,context}=await modelFixture(true),get=id=>document.getElementById(id);
 const large={name:'Large.bin',size:731*1024**2,arrayBuffer(){throw Error('Read file in renderer')}},folder={name:'Folder'};
 const sent=[];
 context.window.chrome={webview:{postMessageWithAdditionalObjects:(key,items)=>sent.push({key,items})}};
 let n=0;
 fixture.onDrop=r=>r.DropID?{entries:[
  {name:large.name,size:large.size,path:large.name,ticket:'ticket'+n},
  {name:'empty',size:0,path:'Folder/empty',folder:true}
 ]}:{DropID:'native'+(++n)};
 const files=[large,folder];
 const pending=get('file-list').ondrop(explorerDrop(files));
 files.length=0; // Windows protects the data store once the event returns.
 await pending;
 assert.equal(get('upload-dialog').open,true);
 assert.equal(get('upload-rows').children.length,2);
 assert.equal(sent.length,1);assert.equal(sent[0].key,'harbor:drop:native1');
 assert.equal(sent[0].items[0],large);assert.equal(sent[0].items[1],folder);
 assert.equal(fixture.drops.length,2);
 assert.deepEqual(fixture.drops[0],{ProfileID:'fixture-profile',Bucket:'fixture-bucket',Prefix:'',ConnectionIdentity:'fixture-listing-identity'});
 assert.deepEqual(fixture.drops[1],{...fixture.drops[0],DropID:'native1'});
 assert.equal(get('upload-dropzone').ondrop,undefined);
 await get('upload-form').ondrop(explorerDrop([large,folder]));
 assert.equal(get('upload-rows').children.length,2);
 assert.match(get('upload-error').textContent,/already in the list/);
 assert.deepEqual(fixture.released,['ticket2']);
 assert.equal(fixture.uploads.length,0);assert.equal(fixture.markers,undefined);
 get('upload-confirm').click();await settle();
 assert.equal(fixture.uploads.length,1);
 assert.equal(fixture.uploads[0].Ticket,'ticket1');
 assert.equal(fixture.uploads[0].Key,large.name);
 assert.deepEqual(fixture.markers.map(r=>r.Key),['Folder/','Folder/empty/']);
});
test('Explorer drops ignore synthetic events, unrelated dialogs and stale listings',async()=>{
 const {document,fixture,context}=await modelFixture(true),get=id=>document.getElementById(id);
 const pane=get('file-list'),files=[{name:'small'}];
 context.window.chrome={webview:{postMessageWithAdditionalObjects(){throw Error('unexpected callback')}}};
 await pane.ondrop(explorerDrop(files,{isTrusted:false}));
 await pane.ondrop(explorerDrop(files,{dataTransfer:{types:['text/plain']}}));
 document.querySelector=()=>get('question-dialog');
 await pane.ondrop(explorerDrop(files));
 assert.ok(!get('upload-dialog').open);
 document.querySelector=()=>null;
 get('upload').click();await get('upload-add-folder').onclick();
 await get('upload-form').ondrop(explorerDrop(files));
 assert.ok(get('local-dialog').open);get('local-cancel').click();get('upload-cancel').click();
 vm.runInContext("prefix='elsewhere/'",context);
 await pane.ondrop(explorerDrop(files));
 assert.ok(!get('upload-dialog').open);
 assert.equal(fixture.drops,undefined);
 const browser=await modelFixture();
 assert.equal(browser.document.getElementById('file-list').ondrop,undefined);
 assert.equal(typeof browser.document.getElementById('upload-dropzone').ondrop,'function');
});
test('a file-pane drop locks its own draft before a synchronous cancel and reopen',async()=>{
 const {document,fixture,context}=await modelFixture(true),get=id=>document.getElementById(id);
 const sent=[];
 context.window.chrome={webview:{postMessageWithAdditionalObjects:(...args)=>sent.push(args)}};
 fixture.onDrop=r=>r.DropID?{entries:[{name:'old',path:'old',ticket:'wrong'}]}:{DropID:'old-id'};
 const pending=get('file-list').ondrop(explorerDrop([{name:'old'}]));
 assert.equal(get('upload-add-files').disabled,true);
 get('upload-cancel').click();
 vm.runInContext("bucket='other';prefix='new/'",context);
 get('upload').click();
 await pending;
 assert.equal(get('upload-dialog').open,true);
 assert.equal(get('upload-destination').textContent,'s3://other/new/');
 assert.equal(get('upload-rows').children.length,0);
 assert.equal(get('upload-add-files').disabled,false);
 assert.deepEqual(sent,[]);
 assert.deepEqual(fixture.releasedDrops,['old-id']);
 assert.equal(fixture.drops.length,1);
 assert.equal(fixture.drops[0].Bucket,'fixture-bucket');
});
test('stale and overlapping native drops never modify another draft or destination',async()=>{
 for(const cancel of [true,false]){
  const {document,fixture,context}=await modelFixture(true),get=id=>document.getElementById(id);
  context.window.chrome={webview:{postMessageWithAdditionalObjects(){}}};
  let finish;
  fixture.onDrop=r=>r.DropID?new Promise(resolve=>{finish=resolve}):{DropID:'old'};
  const pending=get('file-list').ondrop(explorerDrop([{name:'file'}]));
  await settle();
  await get('upload-form').ondrop(explorerDrop([{name:'other'}]));
  assert.equal(fixture.drops.length,2);
  if(cancel){get('upload-cancel').click();get('upload').click();assert.deepEqual(fixture.releasedDrops,['old'])}
  else vm.runInContext('connectionRequest++',context);
  finish({entries:[{name:'file',path:'file',ticket:'old-ticket',size:4}]});
  await pending;await settle();
  assert.deepEqual(fixture.released,['old-ticket']);
  assert.equal(fixture.uploads.length,0);
  assert.equal(get('upload-rows').children.length,0);
  assert.equal(get('upload-confirm').disabled,true);
  if(cancel)assert.equal(get('upload-error').textContent,'');
  else assert.match(get('upload-error').textContent,/destination changed/);
 }
});
test('desktop large dropped files direct users to the chooser before reading bytes',async()=>{
 const {document,fixture}=await modelFixture(true),get=id=>document.getElementById(id);
 get('upload').click();await get('upload-form').ondrop(explorerDrop([{name:'large.bin',size:731*1024**2}]));
 assert.equal(get('upload-rows').children.length,0);assert.match(get('upload-error').textContent,/use Add files or Add folder/);assert.equal(fixture.uploads.length,0);
});

test('native Save As keeps the exact approved name after Skip and submits no path from the page',async()=>{
 const {document,fixture}=await modelFixture(true),get=id=>document.getElementById(id);
 fixture.onSavePick=()=>({ID:'opaque',Name:'renamed.txt',Path:'C:\\test'});
 fixture.onSaveItem=r=>r.Confirmation?{ID:'job'}:{NeedsOverwrite:true,Path:'C:\\test\\renamed.txt',Confirmation:'reviewed'};
 get('download').click();await settle();
 assert.equal(get('save-name').value,'renamed.txt');assert.equal(get('save-name').readOnly,true);
 assert.equal(get('save-path').readOnly,true);assert.equal(get('save-folders').hidden,true);
 assert.deepEqual(fixture.savePicks[0].Items,[{Key:'report.txt',Relative:''}]);
 assert.equal(fixture.downloads.length,0);
 get('save-confirm').click();await settle();assert.equal(get('question-dialog').open,true);
 get('question-no').click();await settle();assert.equal(get('save-name').value,'renamed.txt');
 assert.equal(get('save-dialog').open,true);
 fixture.onSavePick=()=>({Cancelled:true});
 await get('save-go').onclick();assert.equal(get('save-name').value,'renamed.txt');
 get('save-confirm').click();await settle();get('question-yes').click();await settle();
 assert.deepEqual(fixture.downloads,[{ID:'opaque',Index:0},{ID:'opaque',Index:0},{ID:'opaque',Index:0,Confirmation:'reviewed'}]);
 assert.deepEqual(fixture.closedSaves,['opaque']);
 assert.equal(get('save-dialog').open,false);
});
test('failed repicks release the old destination and show the error without submitting a stale path',async()=>{
 for(const fallback of [false,true]){
  const {document,fixture}=await modelFixture(true),get=id=>document.getElementById(id);
  const feedback=[];
  get('save-error').focus=()=>feedback.push('focus');
  get('save-error').scrollIntoView=()=>feedback.push('visible');
  fixture.onSavePick=()=>({ID:'old',Name:'reviewed.txt',Path:'C:\\fixture'});
  get('download').click();await settle();
  fixture.saveLocationError='Folder is unavailable';
  fixture.onSavePick=()=>{if(fallback)return {Unavailable:true};throw Error('Failed validation')};
  get('save-go').click();await settle();
  assert.deepEqual(feedback,['focus','visible']);assert.ok(get('save-error').textContent);
  assert.equal(get('save-path').value,'');assert.ok(get('save-confirm').disabled);
  assert.deepEqual(fixture.closedSaves,['old']);
  get('save-form').dispatch('submit');await settle();
  assert.equal(fixture.downloads.length,0);
  if(fallback){
   assert.equal(get('save-name').value,'reviewed.txt');
   fixture.saveLocationError='';get('save-home').click();await settle();
   assert.equal(get('save-path').value,'/fixture/save');assert.equal(get('save-confirm').disabled,false);
  }
 }
});
test('native submission errors stay visible even after reviewing a long object key',async()=>{
 const {document,fixture,context}=await modelFixture(true),get=id=>document.getElementById(id);
 const key='q'.repeat(180)+'.txt',feedback=[];
 fixture.onSavePick=()=>({ID:'single',Name:'short.txt',Path:'C:\\fixture'});
 fixture.onSaveItem=()=>{throw Error('The destination changed')};
 get('save-error').focus=()=>feedback.push('focus');
 get('save-error').scrollIntoView=()=>feedback.push('visible');
 await vm.runInContext("saveDownload({Key:'"+key+"',ProfileID:profile,Bucket:bucket,ConnectionIdentity:listingContext.ConnectionIdentity})",context);
 assert.ok(get('save-summary').textContent.includes(key));
 get('save-confirm').click();await settle();
 assert.ok(get('save-dialog').open);assert.deepEqual(feedback,['focus','visible']);
 assert.match(get('save-error').textContent,/The destination changed/);
});
test('native cancellation and delayed picker responses never start a download or reopen a draft',async()=>{
 const {document,fixture}=await modelFixture(true),get=id=>document.getElementById(id);
 fixture.onSavePick=()=>({Cancelled:true});get('download').click();await settle();
 assert.ok(!get('save-dialog').open);
 let finish;
 fixture.onSavePick=()=>new Promise(resolve=>finish=resolve);get('download').click();await settle();
 get('save-cancel').click();fixture.onSavePick=()=>({ID:'new',Path:'C:\\new',Name:'new.txt'});
 get('download').click();await settle();
 finish({ID:'old',Path:'C:\\old',Name:'old.txt'});await settle();
 assert.equal(get('save-name').value,'new.txt');assert.deepEqual(fixture.closedSaves,['old']);
 assert.equal(fixture.downloads.length,0);
});
test('native Stop batch retains unqueued entries and original review indices',async()=>{
 const {document,fixture,context}=await modelFixture(true),get=id=>document.getElementById(id);
 fixture.onSavePick=()=>({ID:'tree',Path:'C:\\dest'});
 fixture.onSaveItem=r=>r.Index===1?{NeedsOverwrite:true,Path:'B',Confirmation:'confirm'}:{ID:'ok'};
 await vm.runInContext("saveDownload(['A','B','C'].map(Key=>({Key,ProfileID:profile,Bucket:bucket,ConnectionIdentity:listingContext.ConnectionIdentity})))",context);
 get('save-confirm').click();await settle();get('question-stop').click();await settle();
 assert.deepEqual(fixture.downloads.map(x=>x.Index),[0,1]);assert.match(get('save-summary').textContent,/2 files/);
 assert.equal(fixture.batches[0].Count,3);
 assert.deepEqual(fixture.batches[1],{ID:'review-1',Folders:0,Failed:0,Skipped:0,Stopped:true});
 fixture.onSaveItem=null;get('save-confirm').click();await settle();
 assert.deepEqual(fixture.downloads.map(x=>x.Index),[0,1,1,2]);assert.equal(get('save-dialog').open,false);
 assert.equal(fixture.batches[2].Count,2);
 assert.deepEqual(fixture.entries.map(x=>x[1]),['review-1','review-1','review-3','review-3']);
});
test('desktop batch stays open during overwrite review and records Skip and preparation failures',async()=>{
 const {document,fixture,context}=await modelFixture(true),get=id=>document.getElementById(id);
 fixture.onSavePick=()=>({ID:'tree',Path:'C:\\dest'});
 fixture.onSaveItem=r=>{
  if(r.Index===1)return {NeedsOverwrite:true,Path:'B',Confirmation:'review'};
  if(r.Index===2)throw Error('changed destination');
  return {ID:'ok'};
 };
 await vm.runInContext("saveDownload(['A','B','C'].map(Key=>({Key,ProfileID:profile,Bucket:bucket,ConnectionIdentity:listingContext.ConnectionIdentity})))",context);
 get('save-confirm').click();await settle();
 assert.equal(fixture.batches.length,1,'no end while the question is open');
 get('question-no').click();await settle();
 assert.deepEqual(fixture.batches[1],{ID:'review-1',Folders:0,Failed:1,Skipped:1,Stopped:false});
 assert.ok(get('save-dialog').open);
 assert.equal(fixture.entries.length,3);
 assert.ok(fixture.entries.every(([url,token])=>url==='/api/desktop-save-item'&&token==='review-1'));
});
test('a failed batch start leaves the upload draft intact, and a failed finish never resubmits it',async()=>{
 const {document,fixture,context}=await modelFixture(true),get=id=>document.getElementById(id);
 get('upload').click();await settle();
 vm.runInContext("addUploadFiles([emptyUploadFolder('Tree/Empty'),{file:{name:'a.txt',size:1},path:'Tree/a.txt',ticket:'grant'}])",context);
 fixture.onBatch=()=>{throw Error('stale connection')};
 await get('upload-form').onsubmit({preventDefault(){}});
 assert.equal(get('upload-rows').children.length,2);
 assert.equal(fixture.entries,undefined);assert.match(get('upload-error').textContent,/stale connection/);
 fixture.onBatch=request=>{if(request.ID)throw Error('disconnected');return 'second'};
 await get('upload-form').onsubmit({preventDefault(){}});
 assert.equal(fixture.uploads.length,1);
 assert.deepEqual(fixture.entries.map(r=>r[1]),['second','second','second']);
 assert.deepEqual(fixture.batches[2],{ID:'second',Folders:1,Failed:0,Skipped:0,Stopped:false});
 assert.equal(get('upload-dialog').open,false);assert.match(get('message').textContent,/Check Tasks/);
 assert.deepEqual(fixture.batches[3],fixture.batches[2]);
 fixture.onBatch=null;
 await vm.runInContext("transfers();",context);
 assert.doesNotMatch(get('message').textContent,/Check Tasks/);
 assert.deepEqual(fixture.batches.at(-1),fixture.batches[2]);
 const total=fixture.batches.length;
 await vm.runInContext("transfers();",context);
 assert.equal(fixture.batches.length,total);assert.equal(fixture.entries.length,3);
});
test('a dropped first batch close retries the same summary without repeating a download',async()=>{
 const {document,fixture,context}=await modelFixture(true),get=id=>document.getElementById(id);
 fixture.onSavePick=()=>({ID:'native',Path:'C:\\dest',Name:'A'});
 fixture.onBatch=r=>{if(!r.ID)return 'token';if(fixture.batches.length===2)throw Error('offline');return ''};
 await vm.runInContext("saveDownload([{Key:'A',ProfileID:profile,Bucket:bucket,ConnectionIdentity:listingContext.ConnectionIdentity}])",context);
 await get('save-form').onsubmit({preventDefault(){}});
 assert.equal(fixture.batches.length,3);assert.deepEqual(fixture.batches[1],fixture.batches[2]);
 assert.equal(fixture.downloads.length,1);assert.equal(get('save-dialog').open,false);
 assert.doesNotMatch(get('message').textContent,/Check Tasks/);
});
test('Stop during a marker request preserves unqueued children and counts a finished empty folder once',async()=>{
 for(const empty of [false,true]){
  const {document,fixture,context}=await modelFixture(true),get=id=>document.getElementById(id);
  get('upload').click();await settle();
  vm.runInContext(empty?"addUploadFiles([emptyUploadFolder('Tree')])":"addUploadFiles([{file:{name:'a.txt',size:1},path:'Tree/a.txt',ticket:'only'}])",context);
  let release;fixture.onMarker=()=>new Promise(resolve=>release=resolve);
  const pending=get('upload-form').onsubmit({preventDefault(){}});await settle();
  get('upload-cancel').click();release();await pending;
  assert.equal(fixture.markers.length,1);assert.equal(fixture.uploads.length,0);
  assert.equal(fixture.batches[1].Folders,Number(empty));assert.equal(fixture.batches[1].Stopped,true);
  assert.equal(get('upload-rows').children.length,Number(!empty));
  assert.equal(get('upload-dialog').open,!empty);
  if(!empty){
   assert.doesNotMatch(get('message').textContent,/completed/i);
   assert.match(get('upload-error').textContent,/Stopped adding/);
   assert.equal(vm.runInContext("selectedKeys.has('report.txt')",context),true);
  }
 }
});
test('Save folder buttons navigate without submitting; Save here queues the chosen folder (DOM activation model)', async () => {
 const {document, fixture} = await modelFixture(); await exerciseSave(document, fixture, assert.ok);
 assert.equal(fixture.batches,undefined);assert.equal(fixture.entries,undefined);
});

test('Upload file and folder buttons wait for explicit Upload (DOM activation model)', async () => {
 const {document, fixture} = await modelFixture(); await exerciseUpload(document, fixture, assert.ok);
 assert.equal(fixture.batches,undefined);assert.equal(fixture.entries,undefined);
});

function findChromium() {
 if (process.env.HARBOR_TEST_CHROMIUM) {
  assert.ok(fs.existsSync(process.env.HARBOR_TEST_CHROMIUM), 'HARBOR_TEST_CHROMIUM must name an existing Chromium executable');
  return process.env.HARBOR_TEST_CHROMIUM;
 }
 const candidates = (process.env.PATH || '').split(path.delimiter).flatMap(directory => ['chromium', 'chromium-browser', 'google-chrome', 'chrome-headless-shell'].map(name => path.join(directory, name)));
 const cache = process.env.PLAYWRIGHT_BROWSERS_PATH || (process.platform === 'darwin' ? path.join(os.homedir(), 'Library/Caches/ms-playwright') : process.platform === 'win32' ? path.join(process.env.LOCALAPPDATA || os.homedir(), 'ms-playwright') : path.join(os.homedir(), '.cache/ms-playwright'));
 if (fs.existsSync(cache)) {
  for (const entry of fs.readdirSync(cache).filter(name => /^chromium/.test(name)).sort().reverse()) {
   for (const binary of ['chrome-headless-shell-mac-arm64/chrome-headless-shell', 'chrome-headless-shell-mac-x64/chrome-headless-shell', 'chrome-headless-shell-linux64/chrome-headless-shell', 'chrome-headless-shell-win64/chrome-headless-shell.exe', 'chrome-linux/chrome', 'chrome-linux64/chrome', 'chrome-win/chrome.exe']) candidates.push(path.join(cache, entry, binary));
  }
 }
 if (process.platform === 'darwin') candidates.push('/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', '/Applications/Chromium.app/Contents/MacOS/Chromium');
 return candidates.find(candidate => fs.existsSync(candidate));
}

async function exerciseWorkspace(document, fixture, check) {
 const get = id => document.getElementById(id);
 check(get('windows-alerts').hidden&&!get('notify-batches').offsetWidth,'The browser has no Windows notification control');
 const command = id => document.querySelector('#menubar [data-command="' + id + '"]');
 check(document.querySelector('.app-header b')?.innerText==='Harbor' && get('account-switch').contains(get('workspace-name')), 'Browser retains its separate connection shortcut');
 get('account-switch').click();
 check(get('accounts-menu').open && document.activeElement===get('accounts-menu').querySelector('summary'), 'Browser shortcut opens and focuses Accounts');
 get('accounts-menu').open=false;
 check(get('transfer-panel').open, 'The Tasks panel is initially open');
 check(get('objects').rows[0].cells[3].textContent === 'TXT', 'File type follows the displayed name');
 check(!get('quick-accounts').offsetHeight && get('buckets').offsetHeight, 'Connected account shows buckets');
 get('properties-tab').click();
 check(!get('details').hidden && get('details').innerText.includes('fixture-etag'), 'Properties reveals the selected object');
 get('toggle-panel').click();
 check(!get('transfer-panel').open, 'The dock collapses');
 get('tasks-tab').click();
 check(get('transfer-panel').open && !get('tasks-view').hidden, 'The Tasks button reopens the dock');
 const closeBar = id => {
  const close = document.querySelector('.input-bar [data-command="'+id+'"]');
  close.focus(); close.click();
  check(document.activeElement === get(id), 'Close restores focus to '+id);
 };
 get('search-toggle').click();
 check(document.activeElement === get('object-search'), 'The search button focuses the prefix input');
 closeBar('search-toggle');
 get('edit-path').click();
 check(document.activeElement === get('path'), 'Path completion is reachable');
 closeBar('edit-path');
 const filesMenu = get('upload-files').closest('details').querySelector('summary');
 filesMenu.click(); get('upload-files').focus();
 get('upload-files').click(); await settle();
 check(get('upload-dialog').open && get('upload-confirm').disabled && !fixture.uploads.length, 'Files menu cannot skip upload review');
 check(get('local-dialog').open,'Files menu starts in HTML chooser');
 get('local-cancel').click();
 check(get('upload-dialog').open&&!get('local-dialog').open&&!fixture.uploads.length,'Cancelling chooser preserves unsubmitted review');
 check(document.activeElement===get('upload-add-files'),'Closing the chooser restores focus to a visible button');
 get('upload-cancel').click();
 check(document.activeElement === filesMenu, 'Cancel returns focus to the visible Files menu');
 command('delete').closest('details').querySelector('summary').click();
 command('delete').focus();
 command('delete').click(); await settle();
 check(get('delete-dialog').open && get('delete-confirm').disabled, 'Files menu cannot skip typed delete confirmation');
 check(get('delete-rows').innerText.includes('report.txt'), 'Delete review retains the target');
 get('delete-cancel').click();
 check(document.activeElement === filesMenu, 'Delete review returns focus to Files');
 get('objects').rows[0].querySelector('input').click();
 check(command('delete').disabled && command('download').disabled, 'Menu follows selection');
 get('objects').rows[0].click();
 const active = {ID:'a', Direction:'upload', Bucket:'other', Key:'one.txt', Status:'running', Total:10, Done:4};
 fixture.tasks = [active, {...active,ID:'b',Status:'queued',Key:'two.txt',Done:0}];
 await transfers();
 check(get('task-count').textContent === '(2)' && document.querySelector('.transfer-percent').textContent === '40%', 'Dock uses real progress');
 await checkShortWindows(document, check);
 document.querySelector('[data-filter=queued]').click();
 check(get('transfers').children[0].hidden && !get('transfers').children[1].hidden, 'Queue filter hides running work');
 get('properties-tab').click();
 active.Status = 'failed'; active.Error = 'Offline'; await transfers();
 check(!get('tasks-view').hidden && !get('transfers').children[0].hidden, 'A new failure is visible even under a filter');
 check(document.querySelector('.transfer-error').innerText === 'Offline', 'A failure retains its diagnostic');
 fixture.tasks = []; await transfers();
 const pending = [];
 fixture.onBuckets = () => new Promise(resolve => pending.push(resolve));
 get('refresh-buckets').click(); get('refresh-buckets').click();
 pending[0](['fixture-bucket']); await settle();
 pending[1]([]); await settle();
 fixture.onBuckets = null;
 check(!get('objects').rows.length && get('download').disabled && command('delete').disabled, 'A removed bucket cannot leave stale file actions');
 check(get('upload').disabled && get('remove-bucket').disabled && !get('details').innerText.includes('fixture-etag'), 'The previous bucket and its properties are cleared');
 fixture.buckets = ['fixture-bucket'];
 get('refresh-buckets').click(); await settle();
 get('buckets').children[0].children[0].click(); await settle();
 get('edit-path').click();
 get('path').value = 'long-folder-name/'.repeat(18);
 get('go').click(); await settle();
 // A wrapped status message can add a scrollbar. Let the breadcrumb
 // ResizeObserver react to the new width before checking the final folder.
 const bar = get('location');
 const currentFolderVisible = () => {
  const bounds = bar.getBoundingClientRect(), end = bar.lastElementChild.getBoundingClientRect();
  return bar.scrollLeft > 0 && end.width > 0 && end.left >= bounds.left && end.right <= bounds.right + 1;
 };
 for (let i = 0; i < 60 && !currentFolderVisible(); i++) await new Promise(resolve => setTimeout(resolve, 16));
 check(currentFolderVisible(), 'Current folder stays in view on deep navigation');
 // A new listing can narrow the path while a user is navigating it.
 // Firefox can focus the scrollable bar itself as well as its links.
 for (const mode of ['ancestor', 'manual', 'bar', 'parent']) {
  const release = fixture.holdLocation('browse');
  get('path').value += 'deeper/';
  get('go').click(); await settle();
  const links = bar.querySelectorAll('.breadcrumb');
  const ancestor = mode === 'parent' ? links[links.length - 2] : links[0];
  if (mode === 'ancestor' || mode === 'parent') {
   ancestor.focus();
   ancestor.scrollIntoView({block:'nearest', inline:'nearest'});
  } else if (mode === 'manual') bar.scrollLeft = 40;
  else {
   bar.tabIndex = 0;
   bar.focus({preventScroll:true});
  }
  const left = bar.scrollLeft;
  check(currentFolderVisible() === (mode === 'bar' || mode === 'parent'), 'Initial breadcrumb position for ' + mode);
  bar.style.maxWidth = '240px';
  release(); await settle();
  check(get('objects').rows.length && get('message').textContent.includes(get('path').value), 'Delayed listing finished');
  if (mode === 'ancestor' || mode === 'parent') {
   const link = ancestor.getBoundingClientRect(), bounds = bar.getBoundingClientRect();
   check(document.activeElement === ancestor && link.left >= bounds.left - 1 && link.right <= bounds.right + 1, 'Loading keeps the focused ancestor visible');
   if (mode === 'parent') check(currentFolderVisible(), 'The current folder fits alongside its focused parent');
  } else if (mode === 'manual') check(Math.abs(bar.scrollLeft - left) <= 1, 'Loading preserves manual breadcrumb scrolling');
  else check(document.activeElement === bar && currentFolderVisible(), 'Focused path bar follows the current folder');
  bar.style.maxWidth = '';
  bar.removeAttribute('tabindex');
 }
 get('path').value = ''; get('go').click(); await settle();
 closeBar('edit-path');
 const keys = [' report.txt','report.txt ','a b.txt','a  b.txt'];
 fixture.objects = keys.map(Key => ({Key, Size: 4, ETag: 'fixture-etag', Folder: false}));
 get('refresh').click(); await settle();
 get('properties-tab').click();
 for (const row of get('objects').rows) {
  row.click();
  const key = row.cells[1].title, field = get('details').querySelector('dd');
  check(field.textContent === key && field.innerText === key, 'Properties preserves whitespace in the exact key');
  row.click();
 }
 get('select-all').click(); get('delete').click();
 const names = Array.from(get('delete-rows').rows, row => row.cells[0].innerText);
 check(keys.every(key => names.includes(key)) && get('delete-confirm').disabled, 'Delete review distinguishes whitespace without bypassing confirmation');
 get('delete-cancel').click();
 fixture.objects = null;
 get('refresh').click(); await settle();
 get('objects').rows[0].click();
}

async function checkShortWindows(document, check) {
 // An iframe gives the populated workspace its own viewport, so both
 // media queries and viewport units respond to each resize.
 const frame = document.createElement('iframe');
 frame.style.cssText = 'position:fixed;inset:0;border:0';
 frame.srcdoc = '<!doctype html><body></body>';
 const loaded = new Promise(resolve => { frame.onload = resolve; });
 document.body.append(frame);
 try {
  await loaded;
  const view = frame.contentDocument, win = frame.contentWindow;
  view.head.append(document.querySelector('style').cloneNode(true));
  for (const node of document.querySelectorAll('body > :is(header, nav, .workspace, #transfer-panel, footer)')) {
   view.body.append(node.cloneNode(true));
  }
  const box = selector => view.querySelector(selector).getBoundingClientRect();
  const fonts = view.createElement('style');
  view.head.append(fonts);
  function resize(width, height, fontSize) {
   frame.width = width; frame.height = height;
   fonts.textContent = fontSize ? 'body * { font-size:' + fontSize + 'px !important; }' : '';
   const dock = box('#transfer-panel'), size = width + ' × ' + height + (fontSize ? ' at ' + fontSize + 'px' : '');
   check(win.innerWidth === width && win.innerHeight === height, 'Viewport resized to ' + size);
   check(box('.object-actions').bottom <= dock.top + 0.5, 'Tasks must not cover file actions at ' + size);
   for (const selector of ['#object-count', '#selection-count']) {
    const count = box(selector);
    check(count.width && count.bottom <= dock.top, selector + ' stays visible at ' + size);
   }
   check(box('#task-filters').bottom <= dock.bottom + 0.5, 'Task filters fit in the dock at ' + size);
   check(box('#task-bulk-actions').bottom <= dock.bottom + 0.5, 'Bulk actions fit in the dock at ' + size);
   if (!fontSize) check(dock.bottom <= height + 0.5, 'Tasks fit in the window at ' + size);
   // Larger text may require page scrolling. The sticky heading and filters
   // must still leave a clickable Cancel button in the task list.
   const cancel = view.querySelector('.transfer-row[data-status=running] .transfer-controls button');
   win.scrollTo(0, view.documentElement.scrollHeight);
   const button = cancel.getBoundingClientRect();
   check(button.right <= box('.task-columns').right + 0.5, 'Cancel fits in the task list at ' + size);
   check(button.top >= box('.task-columns').bottom - 0.5 && button.bottom <= box('#task-filters').top + 0.5, 'Headings and filters leave room for Cancel at ' + size);
   const target = view.elementFromPoint(button.left + button.width/2, button.top + button.height/2);
   check(!cancel.disabled && cancel.contains(target), 'Cancel is reachable at ' + size);
   const bulk = view.getElementById('cancel-all-tasks'), bounds = bulk.getBoundingClientRect();
   check(!bulk.disabled && bulk.contains(view.elementFromPoint(bounds.left + bounds.width/2, bounds.top + bounds.height/2)), 'Cancel All is reachable at ' + size);
   win.scrollTo(0, 0);
  }
  resize(853, 480);
  resize(800, 600);
  view.getElementById('path-bar').hidden = view.getElementById('object-search-form').hidden = false;
  resize(800, 450);
  resize(1152, 640);
  resize(1152, 450);
  const location = view.getElementById('location');
  for (let i = 0; i < 12; i++) location.append(location.lastElementChild.cloneNode(true));
  resize(800, 450);
  check(location.scrollWidth > location.clientWidth, 'Deep path exercises horizontal scrolling');
  resize(800, 450, 16);
  resize(721, 450, 20);
  check(box('#task-bulk-actions').top >= box('#task-filters').bottom, 'Large text wraps bulk actions below the filters');
  // With five filters, short counts can fit even at 26px on Windows.
  for (const count of view.querySelectorAll('#task-filters button span')) count.textContent = '(1234)';
  resize(721, 450, 26);
  check(box('[data-filter=all]').top > box('[data-filter=running]').top, 'Large-text case exercises wrapped filters');
 } finally { frame.remove(); }
}

async function exerciseSelections(document,fixture,check){
 const get=id=>document.getElementById(id);
 const row=i=>get('objects').rows[i];
 const selected=()=>[...get('objects').rows].filter(r=>r.getAttribute('aria-selected')==='true').map(r=>r.cells[1].title).join('|');
 const mouse=(el,type,options={})=>el.dispatchEvent(new MouseEvent(type,{bubbles:true,cancelable:true,clientX:130,clientY:151,...options}));
 const key=(el,key,options={})=>el.dispatchEvent(new KeyboardEvent('keydown',{bubbles:true,cancelable:true,key,...options}));
 const menu=get('action-menu'),command=label=>[...menu.querySelectorAll('button')].find(b=>b.textContent.startsWith(label));
 const escape=()=>key(document.activeElement,'Escape');
 fixture.objects=[{Key:'Archive/',Folder:true},...['A','B','C','D','E'].map((Key,i)=>({Key,Size:5-i,ETag:Key}))];
 get('refresh').click();await settle();
 mouse(row(1),'click');mouse(row(1),'click');
 check(selected()==='A','A second click keeps the file');
 mouse(row(3),'click');check(selected()==='C','Plain click replaces');
 mouse(row(1),'click',{ctrlKey:true});check(selected()==='A|C','Ctrl toggles by identity');
 mouse(row(2),'click',{ctrlKey:true,shiftKey:true});check(selected()==='A|B|C','Additive range');
 mouse(row(4),'click',{shiftKey:true});check(selected()==='A|B|C|D','Shift uses the original anchor');
 mouse(row(2),'contextmenu');
 check(!menu.hidden&&selected()==='A|B|C|D'&&command('Open').disabled&&!command('Download').disabled,'Right-click preserves a group');
 escape();check(menu.hidden&&document.activeElement===row(2),'Escape returns focus to context target');
 mouse(row(5),'contextmenu');check(selected()==='E'&&!command('Open').disabled,'Right-click replaces on an outsider');
 command('Download').click();await settle();
 check(get('save-dialog').open&&get('save-name').value==='E','The context action targets exactly the new selection');get('save-cancel').click();
 key(row(5),'ArrowUp',{ctrlKey:true});check(document.activeElement===row(4)&&selected()==='E','Ctrl moves focus only');
 key(row(4),' ',{ctrlKey:true});check(selected()==='D|E','Ctrl+Space toggles focus');
 key(row(4),'ArrowUp',{shiftKey:true,ctrlKey:true});check(selected()==='C|D','Keyboard Ctrl+Shift replaces the old range');
 key(row(3),'a',{ctrlKey:true});check(selected()==='Archive/|A|B|C|D|E','Ctrl+A includes visible folders');
 key(row(3),'a',{ctrlKey:true});check(selected()==='Archive/|A|B|C|D|E','Repeated Ctrl+A does not toggle');
 mouse(get('file-list'),'contextmenu');
 check(!selected()&&command('Download').disabled&&command('Delete').disabled&&!command('Upload files').disabled,'Blank space clears before showing menu');
 escape();
 mouse(row(1),'click');mouse(get('file-list'),'click');key(get('file-list'),'Enter');await settle();
 check(!selected()&&!fixture.opens?.length,'Enter on blank list space cannot open a previous row');
 get('transfer-panel').open=false; // Leave unused list space, even in a short viewport.
 const grid=get('file-list'),last=row(5).getBoundingClientRect(),above=row(4).getBoundingClientRect();
 check(last.bottom+3<grid.getBoundingClientRect().bottom,'Drag starts inside the list in unused space');
 const drag=(type,y)=>grid.dispatchEvent(new PointerEvent(type,{bubbles:true,pointerType:'mouse',pointerId:5,clientX:last.left+35,clientY:y}));
 drag('pointerdown',last.bottom+3);drag('pointermove',above.top+2);drag('pointerup',above.top+2);
 mouse(grid,'click');check(selected()==='D|E','Blank-space drag selects crossed rows and survives pointerup');
 await settle();mouse(grid,'click');check(!selected(),'Ordinary blank click clears selection after a drag');
 get('transfer-panel').open=true;
 mouse(row(0),'click');
 check(selected()==='Archive/'&&get('path').value===''&&!get('download').disabled,'A single click selects but does not enter a folder');
 mouse(row(0),'contextmenu');check(!command('Open').disabled,'A folder can be opened via its menu');escape();
 const root=fixture.objects;
 fixture.objects=[{Key:'Archive/sample',Size:6,ETag:'sample'}];
 mouse(row(0),'dblclick');await settle();
 check(get('path').value==='Archive/'&&!selected(),'Double click enters the folder without carrying selection');
 const parent=get('parent-folder').rows[0];
 check(!get('parent-folder').hidden&&document.activeElement===parent,'The parent has focus on entry');
 key(parent,'a',{ctrlKey:true});check(selected()==='Archive/sample','Parent excluded from Select all');
 key(parent,'ArrowDown');check(document.activeElement===row(0),'Down from parent moves to first file');
 fixture.objects=root;key(row(0),'Backspace');await settle();
 check(selected()==='Archive/'&&get('path').value==='','Going up reselects the folder');
 mouse(row(1),'click');get('sort-size').click();check(selected()==='A'&&row(0).cells[1].title==='Archive/','Sort keeps identities and folders first');
 row(5).focus();key(row(5),'F5');await settle();check(!selected(),'Manual refresh clears selection');
 check(document.activeElement===row(0),'Keyboard focus remains in the file list');
 const panel=get('transfer-panel');get('tasks-tab').click();
 key(row(0),'F8');check(!panel.open,'F8 hides the bottom pane');
 key(row(0),'F8');check(panel.open,'F8 restores the pane');
 get('toggle-buckets').click();check(get('storage-pane').hidden,'Hide buckets');
 get('toggle-buckets').click();check(!get('storage-pane').hidden,'Restore buckets');
 mouse(get('buckets').querySelector('.connection-select'),'contextmenu');
 check(command('Refresh buckets')&&!command('Download all files').disabled&&!command('Delete bucket').disabled,'Bucket right-click uses bucket commands');escape();
 fixture.buckets=['fixture-bucket','another-bucket'];
 get('refresh-buckets').click();await settle();
 for(const control of [get('buckets').children[1].querySelector('.connection-select'),get('refresh-buckets'),get('new-bucket')]){
  control.focus();key(control,'Delete');key(control,'D',{ctrlKey:true,shiftKey:true});await settle();
  check(!get('delete-dialog').open&&!get('save-dialog').open&&!folderScan,'Shortcuts cannot target the active bucket from another control');
 }
 const task={ID:'retry-fixture',Key:'a',Bucket:'other',Direction:'upload',Status:'failed',Error:'Offline'};
 fixture.tasks=[task];await transfers();
 mouse(document.querySelector('.transfer-row'),'contextmenu');
 check(command('Cancel selected').disabled&&!command('Retry selected').disabled,'Failed task is retryable and not cancellable');
 escape();task.Status='running';await transfers();
 mouse(document.querySelector('.transfer-row'),'contextmenu');
 check(!command('Cancel selected').disabled&&command('Retry selected').disabled,'Running task is cancellable');
 escape();
 const taskRow=id=>document.querySelector('.transfer-row[data-id="'+id+'"]');
 const other={...task,ID:'other',Key:'b'},third={...task,ID:'third',Key:'c'};
 fixture.tasks=[task,other,third];await transfers();
 mouse(taskRow(task.ID),'click');mouse(taskRow(other.ID),'click',{ctrlKey:true});
 mouse(taskRow(other.ID),'contextmenu');
 check(document.querySelectorAll('.chosen-task').length===2,'Task menu preserves a group');
 other.Status='completed';await transfers();
 check(taskRow(other.ID).hidden&&get('task-count').textContent==='(2)','Successful work leaves All and the tab count');
 command('Cancel selected').click();await settle();
 check(fixture.actions.join(',')==='cancel retry-fixture','A task completed during polling is excluded from Cancel');
 get('task-history').click();
 check(!taskRow(other.ID).hidden&&taskRow(third.ID).hidden,'Transfer history retains saved transfers');
 get('events-tab').click();
 check(get('events-view').innerText.includes('Upload completed')&&get('events-view').innerText.includes('other/b'),'Finished work moves to the event log');
 get('tasks-tab').click();document.querySelector('[data-filter=all]').click();
 mouse(taskRow(third.ID),'contextmenu');escape();
 check(document.activeElement===taskRow(third.ID)&&document.querySelectorAll('.chosen-task').length===1,'Right-click selects a task outside the group');
 key(taskRow(third.ID),'z',{ctrlKey:true});await settle();
 check(fixture.actions.at(-1)==='cancel third','Ctrl+Z targets the focused selected task');
 mouse(document.querySelector('.task-scroll'),'contextmenu');
 check(command('Cancel selected').disabled&&command('Retry selected').disabled,'Empty task space clears task selection');
 escape();
 for(const [status,caption,route] of [['failed','Retry selected','retry'],['running','Cancel selected','cancel']]){
  fixture.tasks=[task,other,third].map(t=>({...t,Status:status}));
  await transfers();document.querySelector('[data-filter=all]').click();
  mouse(taskRow(task.ID),'click');key(taskRow(task.ID),'a',{ctrlKey:true});
  fixture.failAction='other';fixture.actions=[];
  mouse(taskRow(task.ID),'contextmenu');command(caption).click();await settle();
  check(fixture.actions.join('|')===['retry-fixture','other','third'].map(id=>route+' '+id).join('|'),'Continue '+caption+' after a failure');
  check(get('message').textContent.includes('b: Staged file unavailable'),'Name the failed member of '+caption);
 }
 fixture.failAction=null;fixture.tasks=[];await transfers();
 get('sort-name').click();fixture.objects=null;get('refresh').click();await settle();row(0).click();
}

async function exerciseTaskUpdates(document, fixture, check) {
 const delay = ms => new Promise(resolve => setTimeout(resolve,ms));
 const speed = () => document.querySelector('.transfer-speed').textContent;
 const total = document.getElementById('total-speed');
 const task = {ID:'speed',Key:'sample.txt',Bucket:'other',Direction:'upload',Status:'running',Total:10000,Done:0};
 const recent={...task,ID:'held',Direction:'download'};
 fixture.tasks=[recent];await transfers();
 let finishPoll;
 fixture.onTransfers=()=>new Promise(resolve=>finishPoll=resolve);
 const pendingPoll=transfers();
 await delay(5);
 fixture.onTransfers=null;
 recent.Status='completed';
 document.getElementById('events-tab').click();
 await workspaceUI.focusTransfers();
 finishPoll();await pendingPoll;
 check(!document.getElementById('task-history-label').hidden&&!document.querySelector('.transfer-row').hidden,'Notification shows completed history across an older pending poll');
 fixture.tasks=[];await transfers();
 const fetchTasks=window.fetch;
 let oldReply;
 window.fetch=(url,options)=>{
  if(url!=='/api/transfers')return fetchTasks(url,options);
  window.fetch=fetchTasks;
  return new Promise(resolve=>oldReply=()=>resolve({ok:true,json:async()=>[{...recent,Status:'running'}]}));
 };
 const beforeClick=transfers();
 fixture.tasks=[recent];
 await workspaceUI.focusTransfers();
 oldReply();await beforeClick;await transfers();
 check(!document.getElementById('task-history-label').hidden&&!document.querySelector('.transfer-row').hidden,'A stale running snapshot cannot override a newer completion');
 fixture.tasks=[{...recent,Status:'running'}];await transfers();
 fixture.onTransfers=()=>{throw Error('Temporary outage')};
 await workspaceUI.focusTransfers();
 check(document.getElementById('message').textContent.includes('Temporary outage'),'Failed click refresh is visible');
 fixture.onTransfers=null;fixture.tasks=[recent];await transfers();
 check(!document.getElementById('task-history-label').hidden&&!document.querySelector('.transfer-row').hidden,'A recovered poll reveals a completion after a failed click refresh');
 fixture.onTransfers=()=>{throw Error('One more outage')};
 await workspaceUI.focusTransfers();
 const queued=document.querySelector('#task-filters [data-filter=queued]');
 queued.focus();queued.click();
 fixture.onTransfers=null;await transfers();
 check(queued.getAttribute('aria-pressed')==='true','An explicit filter after an outage supersedes a notification');
 let finishClick;
 fixture.onTransfers=()=>new Promise(resolve=>finishClick=resolve);
 const late=workspaceUI.focusTransfers();
 check(document.activeElement===document.getElementById('tasks-tab'),'Notification focuses Tasks immediately');
 await delay(5);
 document.getElementById('events-tab').click();
 finishClick();await late;fixture.onTransfers=null;
 check(!document.getElementById('events-view').hidden,'A late notification result respects a newer tab change');
 document.getElementById('tasks-tab').click();
 document.querySelector('#task-filters [data-filter=all]').click();
 fixture.tasks = [task]; await transfers();
 async function progress() {
  await delay(500); task.Done += 1024; await transfers();
  check(speed().endsWith('/s') && total.textContent.includes('/s'), 'Progress produces a speed sample');
 }
 await progress();
 fixture.onTransfers = () => { throw Error('Offline'); };
 await transfers();
 check(speed()==='—' && !total.textContent, 'A failed poll expires all speeds');
 fixture.onTransfers = null; await transfers();
 check(speed()==='—' && !document.getElementById('message').textContent.includes('Offline'), 'Recovery clears the poll warning and starts with a fresh sample');
 await progress();
 let release;
 fixture.onTransfers = () => new Promise(resolve => release=resolve);
 const stalled = transfers();
 await delay(5100);
 check(speed()==='—' && !total.textContent, 'A stalled poll expires all speeds');
 release(); await stalled; fixture.onTransfers = null;
 check(speed()==='—', 'A late poll cannot reuse the expired sample');

 fixture.tasks = Array.from({length:40}, (_,i)=>({...task,ID:'old'+i, Status:'failed', Error:'Old failure'}));
 await transfers();
 const latest = {...task, ID:'new-upload'};
 const pane=document.querySelector('.task-scroll');
 for (const status of ['queued','failed']) {
  pane.scrollTop = 0;
  document.getElementById('properties-tab').click();
  latest.Status=status; latest.Error=status==='failed'?'New failure':'';
  if(status==='queued')fixture.tasks.push(latest);
  await transfers();
  const last=document.getElementById('transfers').lastElementChild.getBoundingClientRect();
  check(last.top >= pane.querySelector('.task-columns').getBoundingClientRect().bottom-1 && last.top < pane.getBoundingClientRect().bottom, 'Revealed task is visible below older failures: '+status);
  pane.scrollTop=50; await transfers();
  check(pane.scrollTop===50,'Routine status updates preserve the user scroll position');
 }
 const failed = document.querySelector('[data-filter=failed]');
 failed.click();
 const retry = document.getElementById('transfers').lastElementChild.querySelector('.transfer-controls button');
 retry.focus();
 latest.Status='queued'; latest.Error=''; await transfers();
 check(document.activeElement===failed, 'When Retry leaves the filtered list, focus returns to the active filter');
 fixture.tasks = []; await transfers();
}

async function exerciseBulkTransferControls(document,fixture,check){
 const get=id=>document.getElementById(id);
 const filter=key=>document.querySelector('[data-filter='+key+']');
 const row=id=>document.querySelector('.transfer-row[data-id="'+id+'"]');
 const make=(ID,Status,Bucket='fixture-bucket')=>({ID,Key:ID+'.txt',Direction:'download',Status,Bucket,Total:10,Done:0});
 fixture.tasks=[make('bulk-running','running'),make('bulk-queued','queued','another-bucket'),
  make('bulk-stopped','stopped'),make('bulk-failed','failed'),make('bulk-finished','completed')];
 await transfers();
 filter('all').click();
 check([...get('task-filters').querySelectorAll('button')].map(b=>b.dataset.filter).join(',')==='running,queued,stopped,failed,all','CS Browser filter order');
 check(filter('all').textContent.includes('(4)')&&row('bulk-finished').hidden,'All counts queue entries and excludes successful history ('+filter('all').textContent+', '+get('message').textContent+')');
 check(filter('stopped').textContent.includes('(1)')&&filter('queued').textContent.includes('(1)'),'Stopped and queued counts reflect their states');
 filter('running').click();
 check(!row('bulk-running').hidden&&row('bulk-queued').hidden,'Running filter hides queued work');
 get('stop-all-tasks').click();await settle();
 check(fixture.controls.at(-1).Mode==='stop'&&!fixture.controls.at(-1).IDs,'Stop All covers tasks outside the filter');
 filter('stopped').click();
 check(!row('bulk-running').hidden&&!row('bulk-queued').hidden&&filter('stopped').textContent.includes('(3)'),'Stopped filter counts paused running and queued tasks');
 get('start-all-tasks').click();await settle();
 check(fixture.controls.at(-1).Mode==='start'&&!fixture.controls.at(-1).IDs&&fixture.tasks[3].Status==='failed','Start All starts stopped tasks and leaves failures for Retry');
 filter('failed').click();
 check(!row('bulk-failed').hidden&&row('bulk-running').hidden,'Failed remains a separate view');
 const before=fixture.controls.length;
 get('cancel-all-tasks').click();await settle();
 check(get('question-dialog').open&&get('question-title').textContent.includes('3 transfers')&&document.activeElement===get('question-no'),'Cancel All reviews hidden tasks and defaults to keeping them');
 get('question-no').click();await settle();
 check(fixture.controls.length===before,'Declining the review leaves the queue untouched');
 get('cancel-all-tasks').click();await settle();
 fixture.tasks.push(make('new-after-review','queued'));
 await transfers();
 get('question-yes').click();await settle();
 const request=fixture.controls.at(-1);
 check(request.Mode==='cancel'&&request.IDs.length===3&&!request.IDs.includes('new-after-review'),'Cancellation covers only the tasks actually reviewed');
 filter('all').click();
 check(row('bulk-running').hidden&&!row('new-after-review').hidden&&filter('all').textContent.includes('(2)'),'Cancelled entries leave All and later work stays queued');
 get('task-history').click();
 check(!row('bulk-running').hidden&&!row('bulk-finished').hidden&&row('new-after-review').hidden,'History retains cancelled and completed records');
 filter('all').click();
 fixture.tasks=[];await transfers();
 check(['start-all','stop-all','cancel-all'].every(id=>get(id+'-tasks').disabled),'Empty queue disables bulk actions');
}

async function exerciseHTMLDialogs(document,fixture,check){
 const get=id=>document.getElementById(id);
 fixture.existing=true;
 const n=fixture.downloads.length;
 get('download').click();await settle();get('save-name').value='local-copy.txt';get('save-confirm').click();await settle();
 check(get('question-dialog').open&&get('question-text').textContent.endsWith('local-copy.txt'),'Replacement names the existing file');
 if(document.activeElement)check(document.activeElement===get('question-no'),'Skip is the safe initial action');
 check(fixture.downloads.length===n+1&&!fixture.downloads.at(-1).Overwrite,'No replacement before confirmation');
 get('question-dialog').oncancel({preventDefault(){}});await settle();
 check(!get('question-dialog').open&&get('save-dialog').open&&fixture.downloads.length===n+1,'Escape skips and leaves the choice in Save');
 check(get('save-name').value==='local-copy.txt','Skip retains the submitted filename');
 if(document.activeElement)check(document.activeElement===get('save-name'),'Skip restores visible focus to the filename');
 get('save-confirm').click();await settle();get('question-yes').click();await settle();
 check(fixture.downloads.length===n+3&&fixture.downloads.at(-1).Overwrite&&fixture.downloads.at(-1).Name==='local-copy.txt'&&!get('save-dialog').open,'Only Replace sends an overwrite request for the reviewed filename');
 fixture.existing=false;
 get('new-folder').click();await settle();
 check(get('folder-dialog').open&&get('folder-create').disabled,'Folder creation starts in the empty HTML form');
 get('folder-cancel').click();
 check(!fixture.created,'Cancellation creates nothing');
 get('new-folder').click();await settle();
 get('folder-name').value='../escape';get('folder-name').oninput();
 check(get('folder-create').disabled,'Traversal is rejected');
 get('folder-name').value='Empty';get('folder-name').oninput();get('folder-create').click();await settle();
 check(!get('folder-dialog').open&&fixture.created.length===1&&fixture.created[0].ConnectionIdentity==='fixture-listing-identity','New folder retains the reviewed identity');
 check(!fixture.confirmations.length,'No native confirmation used');
}
test('overwrite and folder creation use HTML in either shell',async()=>{
 for(const desktop of [false,true]){
  const {document,fixture}=await modelFixture(desktop);
  await exerciseHTMLDialogs(document,fixture,assert.ok);
 }
});

test('typed navigation invalidates stale local responses and cancellation releases file references',async()=>{
 const {document,fixture,context}=await modelFixture(),get=id=>document.getElementById(id);
 get('upload').click();await get('upload-add-files').onclick();
 const resume=fixture.holdLocation('upload-locations','/slow');
 const pending=context.loadLocal('/slow');
 get('local-path').value='/typed';get('local-path').oninput();
 resume();await pending;
 assert.equal(get('local-path').value,'/typed');assert.equal(get('local-add').disabled,true);
 assert.equal(get('local-items').children.length,0);
 await get('local-form').onsubmit({preventDefault(){}});
 get('local-all').click();await get('local-add').onclick();
 assert.equal(get('upload-rows').children.length,2);
 get('upload-cancel').click();await settle();
 assert.deepEqual(fixture.released,['selected-upload.txt','selected-second.txt']);
 assert.equal(fixture.uploads.length,0);
});

async function exerciseObjectTabs(document,fixture,check){
 const get=id=>document.getElementById(id);
 const row=()=>get('objects').rows[0];
 const delay=ms=>new Promise(resolve=>setTimeout(resolve,ms));
 const key=(node,key)=>node.dispatchEvent(new KeyboardEvent('keydown',{key,bubbles:true,cancelable:true}));
 const click=id=>get(id).click();
 row().click();
 const saves=fixture.downloads.length;
 let releaseOpen;
 fixture.onOpen=()=>new Promise(resolve=>releaseOpen=resolve);
 click('open-object');click('open-object');await settle();
 check(fixture.opens.length===1,'Rapid repeated Open coalesces while downloading');
 releaseOpen();fixture.onOpen=null;await settle();
 row().dispatchEvent(new MouseEvent('dblclick',{bubbles:true}));await settle();
 key(row(),'Enter');await settle();
 row().dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true}));
 get('action-menu').querySelector('button').click();await settle();
 check(fixture.opens.length===4&&fixture.opens.every(r=>r.Key==='report.txt'&&r.Bucket==='fixture-bucket'&&r.ETag==='fixture-etag'&&r.ConnectionIdentity==='fixture-listing-identity'&&!r.Path),'All Open paths request the selected remote object');
 check(!get('save-dialog').open&&fixture.downloads.length===saves&&row().getAttribute('aria-selected')==='true','Open keeps selection and bypasses Save');
 fixture.onOpen=()=>{throw Error('No associated application')};
 click('open-object');await settle();
 check(get('message').textContent.includes('No associated application'),'Open failure is visible');
 fixture.onOpen=null;
 click('download');await settle();
 check(get('save-dialog').open,'Download still opens Save');
 click('save-cancel');
 const tabs=[...get('dock-tabs').querySelectorAll('[role=tab]')];
 check(tabs.map(t=>t.textContent.replace(/\s*\(\d+\)$/,'')).join('|')==='Tasks|Permissions|Headers|Tags|Properties|Preview|Versions|Event log','Bottom tab order and labels');
 click('events-tab');
 check(get('events-view').innerText.includes('Opened')&&get('events-view').innerText.includes('Open failed')&&get('events-view').innerText.includes('report.txt'),'Event log includes successful and failed Opens');
 key(get('events-tab'),'ArrowRight');
 check(!get('tasks-view').hidden&&document.activeElement===tabs[0],'Keyboard tab navigation wraps and moves focus');
 for(const name of ['permissions','headers','tags','versions']){
  click(name+'-tab');await delay(150);
  check(get(name+'-view').innerText.includes('example value')&&fixture.info.at(-1).Kind===name,'Loads '+name+' on demand');
  check(tabs.filter(tab=>!get(tab.getAttribute('aria-controls')).hidden).length===1,'Only one panel is active');
 }
 click('properties-tab');
 check(get('details').innerText.includes('report.txt'),'Properties tracks the current object');
 let releasePreview;
 fixture.onInfo=()=>new Promise(resolve=>releasePreview=resolve);
 click('preview-tab');await delay(150);
 click('select-all');
 releasePreview({Text:'obsolete'});await settle();
 check(get('preview-view').innerText.includes('Select one file')&&!get('preview-view').innerText.includes('obsolete'),'Deselect invalidates a late preview');
 fixture.onInfo=async()=>({Text:'<b>literal text</b>',Image:'data:image/svg+xml;base64,ignored'});
 row().click();await delay(150);
 check(get('preview-view').querySelector('pre')?.textContent==='<b>literal text</b>'&&!get('preview-view').querySelector('b,img'),'Preview treats object text as text and ignores active images');
 check(fixture.info.every(r=>r.Key==='report.txt'&&r.ConnectionIdentity==='fixture-listing-identity'),'Each panel uses the displayed listing identity');
}

async function exerciseBrowserOnly(document, fixture, check) {
 const get=id=>document.getElementById(id);
 get('add').click();
 check(get('connection').open&&get('ca-browse').hidden&&!get('connection-CAFile').readOnly,'Browser keeps manual CA entry');
 get('close').click();
 get('new-bucket').click();
 check(get('bucket-dialog').open,'Bucket form opens');
 get('bucket-cancel').click();
 for(const command of ['performance','about']){
  get(command).click();await settle();
  const dialog=get(command+'-dialog');
  check(dialog.open,command+' dialog opens');
  dialog.querySelector('button').click();await settle();
  check(!dialog.open,command+' dialog closes');
 }
 const previous=fixture.uploads.length;
 get('upload').click();
 get('action-menu').querySelector('button').click();await settle();
 get('local-cancel').click();await settle();
 const data=new DataTransfer();
 data.items.add(new File(['browser bytes'],'browser drop.txt'));
 get('upload-dropzone').dispatchEvent(new DragEvent('drop',{dataTransfer:data,cancelable:true,bubbles:true}));
 await settle();
 check(get('upload-rows').textContent.includes('browser drop.txt')&&fixture.uploads.length===previous,'Browser drop waits for review');
 get('upload-confirm').click();await settle();
 const sent=fixture.uploads.at(-1);
 check(fixture.uploads.length===previous+1&&sent.Key==='browser drop.txt'&&await sent.file.text()==='browser bytes','Browser submits the dropped file once');
 check(!fixture.desktopCalls,'Browser issued a desktop command');
}

test('browser dialogs, drop, transfer review, Open and Tasks in Chromium', {timeout: 70000}, t => {
 const browser = findChromium();
 if (!browser) { t.skip('Chromium unavailable; set HARBOR_TEST_CHROMIUM to run native browser coverage. DOM activation regressions still run.'); return; }
 const temporary = fs.mkdtempSync(path.join(os.tmpdir(), 'harbor-picker-test-'));
 try {
  const before = `const fixture = (${fixtureAPI})(); window.fetch = fixture.fetch; window.confirm = fixture.confirm; window.setInterval = () => 0;`;
  const after = `${settle}\n${selectFixture}\n${recordSubmissions}\n${exerciseSave}\n${dropFiles}\n${exerciseUpload}\n${checkShortWindows}\n(async () => {
   const output = document.createElement('pre'); output.id = 'picker-test-result';
   try {
    recordSubmissions(document, fixture);
    await selectFixture(document);
    const check = (condition, message) => { if (!condition) throw Error(message); };
    await exerciseWorkspace(document, fixture, check);
    await exerciseSelections(document, fixture, check);
    await exerciseTaskUpdates(document, fixture, check);
    await exerciseBulkTransferControls(document, fixture, check);
    await exerciseSave(document, fixture, check);
    await exerciseHTMLDialogs(document, fixture, check);
    await exerciseUpload(document, fixture, check);
    await exerciseObjectTabs(document, fixture, check);
    await exerciseBrowserOnly(document, fixture, check);
    output.textContent = JSON.stringify({ok: true});
   }
   catch (error) { output.textContent = JSON.stringify({ok: false, error: error.message, stack: error.stack}); }
   document.body.append(output);
  })();`;
  const inline = code => '<script>' + code.replace(/<\/script/gi, '<\\/script') + '</script>';
  const frontend = name => fs.readFileSync(path.join(__dirname, '../frontend', name), 'utf8');
  const html = markup.replace('<link rel="stylesheet" href="/style.css">', () => '<style>' + frontend('style.css') + '</style>')
   .replace('<script src="/theme.js"></script>', () => inline(frontend('theme.js')))
   .replace('<script src="/app.js"></script>', () => inline(before) + inline(source))
   .replace('<script src="/workspace.js"></script>', () => inline(frontend('workspace.js')) + inline(String(exerciseSelections)) + inline(String(exerciseWorkspace)) + inline(String(exerciseTaskUpdates)) + inline(String(exerciseBulkTransferControls)) + inline(String(exerciseHTMLDialogs)) + inline(String(exerciseObjectTabs)) + inline(String(exerciseBrowserOnly)) + inline(after));
  assert.ok(html.includes('picker-test-result'), 'Actual HTML must include the injected browser scenario');
  const filename = path.join(temporary, 'fixture.html'); fs.writeFileSync(filename, html);
  // Exercise deep navigation in a short window with space-consuming scrollbars.
  const result = spawnSync(browser, [
   '--headless', '--window-size=780,580', '--disable-features=OverlayScrollbar',
   ...(process.platform==='linux'?['--no-sandbox']:[]), '--disable-gpu', '--disable-background-networking', '--disable-extensions', '--disable-component-update',
   '--disable-sync', '--no-first-run', '--no-default-browser-check', '--host-resolver-rules=MAP * ~NOTFOUND',
   '--user-data-dir=' + path.join(temporary, 'profile'), '--dump-dom', '--virtual-time-budget=12000',
   pathToFileURL(filename).href + '#fixture'
  ], {encoding: 'utf8', timeout: 60000, maxBuffer: 2 * 1024 * 1024});
  assert.ifError(result.error); assert.equal(result.status, 0, result.stderr);
  const output = result.stdout.match(/<pre id="picker-test-result">([\s\S]*?)<\/pre>/);
  assert.ok(output, 'Browser must produce a test result: ' + result.stderr);
  const report = JSON.parse(output[1].replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&'));
  assert.equal(report.ok, true, report.error + '\n' + report.stack);
 } finally { fs.rmSync(temporary, {recursive: true, force: true}); }
});

test('upload selection rejects duplicates and oversize files; removal and Cancel never upload',async()=>{
 const {document,fixture}=await modelFixture(),get=id=>document.getElementById(id);
 get('upload').click();await settle();
 await dropFiles(document,[{name:'one.txt',size:2},{name:'one.txt',size:3},{name:'too-large.bin',size:5*1024**3+1}]);
 assert.equal(get('upload-rows').children.length,1);assert.match(get('upload-error').textContent,/already in the list.*5 GiB/s);
 get('upload-rows').children[0].children[4].children[0].click();assert.equal(get('upload-confirm').disabled,true);
 await dropFiles(document,[{name:'two.txt',size:0}]);get('upload-clear').click();assert.equal(get('upload-rows').children.length,0);
 await dropFiles(document,[{name:'two.txt',size:0}]);get('upload-cancel').click();assert.equal(fixture.uploads.length,0);
 get('upload').click();await settle();assert.equal(get('upload-confirm').disabled,true,'cancelled draft is discarded');
});

test('batch failure preserves failed files and retries without duplicating successful uploads',async()=>{
 const {document,fixture}=await modelFixture(),get=id=>document.getElementById(id);
 get('upload').click();await settle();await dropFiles(document,[{name:'ok.txt',size:1},{name:'failed.txt',size:2}]);
 fixture.onUpload=async request=>{if(request.Key==='failed.txt')throw Error('Connection interrupted')};
 await get('upload-form').onsubmit({preventDefault(){}});
 assert.equal(fixture.uploads.length,1);assert.equal(get('upload-dialog').open,true);assert.equal(get('upload-rows').children.length,1);assert.match(get('upload-error').textContent,/failed.txt: Connection interrupted/);
 fixture.onUpload=null;await get('upload-form').onsubmit({preventDefault(){}});
 assert.deepEqual(fixture.uploads.map(x=>x.Key),['ok.txt','failed.txt']);assert.equal(get('upload-dialog').open,false);
});

test('Stop after this file preserves already queued work and leaves remaining files for review',async()=>{
 const {document,fixture}=await modelFixture(),get=id=>document.getElementById(id);
 get('upload').click();await settle();await dropFiles(document,[{name:'first.txt',size:1},{name:'later.txt',size:2}]);
 let release;fixture.onUpload=()=>new Promise(resolve=>release=resolve);
 const pending=get('upload-form').onsubmit({preventDefault(){}});await settle();
 get('upload-cancel').click();release();await pending;
 assert.equal(fixture.uploads.length,1);assert.equal(get('upload-dialog').open,true);assert.equal(get('upload-rows').children.length,1);assert.match(get('upload-error').textContent,/Already queued transfers continue/);
});

test('dropped folder reads every directory page and preserves nested paths',async()=>{
 const {document,fixture}=await modelFixture(),get=id=>document.getElementById(id);
 get('upload').click();await settle();
 const file=name=>({isFile:true,name,file:resolve=>resolve({name,size:2})});
 const directory=(name,batches)=>({isDirectory:true,name,createReader:()=>({readEntries:resolve=>resolve(batches.shift()||[])})});
 const entry=directory('reports',[[file('a.txt')],[directory('nested',[[file('b.txt')]])]]);
 await get('upload-dropzone').ondrop({preventDefault(){},dataTransfer:{items:[{kind:'file',webkitGetAsEntry:()=>entry}]}});
 assert.equal(get('upload-rows').children.length,2);await get('upload-form').onsubmit({preventDefault(){}});
 assert.deepEqual(fixture.uploads.map(x=>x.Key),['reports/a.txt','reports/nested/b.txt']);
});

test('late dropped-directory results cannot populate a cancelled or reopened draft',async()=>{
 const {document}=await modelFixture(),get=id=>document.getElementById(id);get('upload').click();await settle();
 let release;const entry={isFile:true,name:'late.txt',file:resolve=>release=()=>resolve({name:'late.txt',size:1})};
 const pending=get('upload-dropzone').ondrop({preventDefault(){},dataTransfer:{items:[{kind:'file',webkitGetAsEntry:()=>entry}]}});
 get('upload-cancel').click();get('upload').click();await settle();release();await pending;
 assert.equal(get('upload-rows').children.length,0);assert.equal(get('upload-confirm').disabled,true);
});


test('upload keeps the reviewed destination and encodes special characters exactly',async()=>{
 const {document,fixture,context}=await modelFixture(),get=id=>document.getElementById(id);
 vm.runInContext("prefix='reviewed/';",context);get('upload').click();await settle();
 await dropFiles(document,[{name:'a & + # ü.txt',size:1}]);
 vm.runInContext("bucket='elsewhere';prefix='changed/';",context);
 await get('upload-form').onsubmit({preventDefault(){}});
 assert.equal(fixture.uploads[0].Bucket,'fixture-bucket');assert.equal(fixture.uploads[0].Key,'reviewed/a & + # ü.txt');
 assert.equal(fixture.uploads[0].ConnectionIdentity,'fixture-profile-identity','without a current listing, upload captures the selected profile identity');
});

test('upload retains the actual listing identity through profile edits and navigation',async()=>{
 const {document,fixture,context}=await modelFixture(),get=id=>document.getElementById(id);get('upload').click();await settle();await dropFiles(document,[{name:'reviewed.txt',size:1}]);
 vm.runInContext("connectionProfiles[0].Identity='replacement-identity';bucket='elsewhere';prefix='changed/';",context);await get('upload-form').onsubmit({preventDefault(){}});
 assert.equal(fixture.uploads[0].ConnectionIdentity,'fixture-listing-identity');assert.equal(fixture.uploads[0].Bucket,'fixture-bucket');assert.equal(fixture.uploads[0].Key,'reviewed.txt');
});


test('an upload refresh clears only the old selection, including when a later click races the list request',async()=>{
 for(const change of ['none','before completion','during refresh']){
  const {document,fixture,context}=await modelFixture(),get=id=>document.getElementById(id);
  const row=()=>get('objects').children[0];
  row().click();
  get('upload').click();
  await dropFiles(document,[{name:'queued.txt',size:1,webkitRelativePath:'tree/queued.txt'}]);
  await get('upload-form').onsubmit({preventDefault(){}});
  assert.equal(get('download').disabled,false,'a queued folder should not perform an extra marker refresh');
  fixture.tasks=[{ID:'fixture-upload',Direction:'upload',ProfileID:'fixture-profile',Bucket:'fixture-bucket',Key:'tree/queued.txt',Status:'completed',Done:1,Total:1}];
  if(change==='before completion')row().click();
  const release=fixture.holdLocation('browse',undefined);
  const pending=context.transfers();await settle();
  if(change==='during refresh')row().click();
  release();await pending;
  assert.equal(get('download').disabled,change==='none',change);
 }
});

test('a delayed status refresh cannot close or overwrite a newer upload draft',async()=>{
 const {document,fixture}=await modelFixture(),get=id=>document.getElementById(id);get('upload').click();await settle();
 await dropFiles(document,[{name:'first.txt',size:1}]);
 let release;fixture.onTransfers=()=>new Promise(resolve=>release=resolve);
 const previous=get('upload-form').onsubmit({preventDefault(){}});await settle();
 assert.equal(get('upload-dialog').open,false,'completed draft finalizes before polling');
 get('upload').click();await settle();await dropFiles(document,[{name:'new-draft.txt',size:2}]);
 release();await previous;
 assert.equal(get('upload-dialog').open,true);assert.equal(get('upload-rows').children.length,1);assert.match(get('upload-rows').textContent,/new-draft.txt/);assert.equal(get('upload-confirm').disabled,false);
});
