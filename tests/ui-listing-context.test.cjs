const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),vm=require('node:vm'),path=require('node:path');
const source=fs.readFileSync(path.join(__dirname,'../frontend/app.js'),'utf8');
class Element{
 constructor(tag='div'){this.tag=tag;this.children=[];this.dataset={};this.attributes={};this.value='';this.classes=new Set();this.classList={add:v=>this.classes.add(v),remove:v=>this.classes.delete(v)}}
 set textContent(v){this.text=v;this.children=[]}get textContent(){return this.children.length?this.children.map(e=>e.textContent).join(''):this.text||''}
 append(e){e.parentElement=this;this.children.push(e)}replaceChildren(...items){this.text='';this.children=[];items.forEach(e=>this.append(e))}
 remove(){if(this.parentElement)this.parentElement.children=this.parentElement.children.filter(e=>e!==this)}
 showModal(){this.open=true}close(){this.open=false}setAttribute(k,v){this.attributes[k]=v}closest(){return false}
 // Invoke handlers even for disabled or detached controls to exercise their own guards.
 click(){return this.onclick?.()}
}
function deferred(){let resolve,reject;const promise=new Promise((yes,no)=>{resolve=yes;reject=no});return{promise,resolve,reject}}
const file=(key,size=1)=>({Key:key,Size:size,Folder:false,ETag:'same-content-etag'});
const page=(objects,next='',identity='listing-identity')=>({Objects:objects.map(o=>({...o})),Next:next,ConnectionIdentity:identity});
async function setup(){
 const elements=new Map(),get=id=>{if(!elements.has(id))elements.set(id,new Element());return elements.get(id)},requests=[];
 const responders={profiles:()=>[{ID:'one',Name:'One',Identity:'one-identity'},{ID:'two',Name:'Two',Identity:'two-identity'}],buckets:()=>['bucket-a','bucket-b'],browse:req=>page([file(req.Prefix+'shared.txt'),{Key:req.Prefix+'folder/',Folder:true}],'initial-token'),'save-locations':()=>({Path:'/Downloads',Home:'/home',Parent:'/',Folders:[]}),download:req=>({ID:'download',Path:req.Path+'/'+req.Name}),'delete-file':req=>req.Key,transfers:()=>[]};
 const context={document:{getElementById:get,createElement:tag=>new Element(tag)},location:{hash:'#test',pathname:'/'},sessionStorage:{getItem(){},setItem(){}},history:{replaceState(){}},setInterval(){},setTimeout,clearTimeout,URL,URLSearchParams,confirm:()=>true,prompt:()=>null,
 fetch:async(url,options)=>{const route=url.slice('/api/'.length),data=JSON.parse(options.body);requests.push({route,data});assert.ok(responders[route],'Unexpected endpoint '+route);const value=await responders[route](data);return{ok:true,json:async()=>value}}};
 vm.createContext(context);vm.runInContext(source,context);await new Promise(r=>setImmediate(r));
 const h={context,get,requests,setResponder:(route,fn)=>responders[route]=fn,calls:route=>requests.filter(r=>r.route===route).map(r=>r.data),selectBucket:name=>get('buckets').children.find(row=>row.children[0].textContent==='▱ '+name).children[0].click(),selectConnection:id=>get('profiles').children.find(row=>row.children[0].dataset.profile===id).children[0].click(),row:key=>get('objects').children.find(row=>row.children[1].textContent===key||row.children[1].children[0]?.textContent===key),go:value=>{get('path').value=value;return get('go').click()},selected:()=>Array.from(context.selectedFiles(),o=>o.Key)};
 await h.selectConnection('one');await h.selectBucket('bucket-a');return h;
}
function assertUnavailable(h){assert.equal(h.get('objects').children.length,0);assert.equal(h.get('download').disabled,true);assert.equal(h.get('delete').disabled,true);assert.equal(h.get('select-all').disabled,true);assert.equal(h.get('more').hidden,true);assert.deepEqual(h.selected(),[])}
async function tryOldActions(h,row){await row.click();h.get('select-all').click();await h.get('download').click();await h.get('delete').click();assert.equal(h.calls('save-locations').length,0);assert.equal(h.calls('download').length,0);assert.equal(h.calls('delete-file').length,0);assertUnavailable(h)}
async function queueSelectedDownload(h){await h.get('download').click();assert.equal(h.get('save-dialog').open,true);await h.get('save-form').onsubmit({preventDefault(){}})}

test('download and delete drafts retain the identity of their actual listing after a profile and listing change',async()=>{
 const h=await setup();await h.row('shared.txt').click();await h.get('download').click();await h.get('delete').click();
 h.setResponder('profiles',()=>[{ID:'one',Name:'One changed',Identity:'new-profile-identity'}]);await h.context.profiles();h.setResponder('browse',()=>page([file('shared.txt')],'','new-listing-identity'));await h.get('refresh').click();assert.deepEqual(h.selected(),[],'selection is cleared when the listed connection identity changes');
 await h.get('save-form').onsubmit({preventDefault(){}});h.get('delete-confirmation').value='delete';await h.get('delete-form').onsubmit({preventDefault(){}});
 assert.equal(h.calls('download')[0].ConnectionIdentity,'listing-identity');assert.equal(h.calls('delete-file')[0].ConnectionIdentity,'listing-identity');
});

test('object pagination binds the previous connection identity and cannot append results from a replacement connection',async()=>{
 const h=await setup(),oldRow=h.row('shared.txt');await oldRow.click();h.setResponder('browse',()=>page([file('new.txt')],'','replacement-identity'));await h.get('more').click();
 assert.equal(h.calls('browse').at(-1).ConnectionIdentity,'listing-identity');assert.equal(h.row('shared.txt'),oldRow);assert.equal(h.row('new.txt'),undefined);assert.deepEqual(h.selected(),['shared.txt']);assert.match(h.get('message').textContent,/Connection changed/);
 h.setResponder('browse',()=>page([file('next.txt')]));await h.get('more').click();assert.ok(h.row('next.txt'));await queueSelectedDownload(h);assert.equal(h.calls('download')[0].ConnectionIdentity,'listing-identity');
});

test('a mixed folder download follows all pages and keeps relative paths, identity and selection',async()=>{
 const h=await setup();await h.go('parent/');
 h.setResponder('download-list',req=>req.Token?
  page([file('parent/folder/nested/item.txt')]):
  page([{Key:'parent/folder/empty/',Folder:true}],'next'));
 h.row('folder/').click();h.row('shared.txt').onclick({ctrlKey:true});
 await queueSelectedDownload(h);
 const common={ProfileID:'one',Bucket:'bucket-a',ConnectionIdentity:'listing-identity'};
 assert.deepEqual(h.calls('download-list'),['','next'].map(Token=>({...common,Prefix:'parent/folder/',Token})));
 assert.deepEqual(h.calls('download'),['folder/empty/','folder/nested/item.txt','shared.txt'].map(Relative=>({
  ...common,Key:'parent/'+Relative,Relative,Path:'/Downloads',Overwrite:false
 })));
 assert.equal(h.get('save-dialog').open,false);
 assert.deepEqual(Array.from(h.context.selectedObjects(),o=>o.Key),['parent/folder/','parent/shared.txt']);
});

test('a pending recursive listing cannot open Save after selection changes, cancellation or navigation',async()=>{
 for(const change of ['selection','cancel','navigation']){
  const h=await setup(),waiting=deferred();
  h.row('folder/').click();h.setResponder('download-list',()=>waiting.promise);
  const pending=h.get('download').click();
  if(change==='selection')h.row('shared.txt').click();
  if(change==='cancel')h.context.cancelFolderScan();
  if(change==='navigation')await h.selectBucket('bucket-b');
  waiting.resolve(page([file('folder/item')],'more'));await pending;
  assert.equal(h.calls('download-list').length,1);
  assert.equal(h.calls('save-locations').length,0);
  assert.equal(h.calls('download').length,0);
 }
});

test('folder downloads reject changed identities, wrong prefixes, repeated pages and colliding paths before Save',async()=>{
 for(const [response,problem] of [
  [page([file('folder/file')],'','changed'),/Connection changed/],
  [page([file('other/file')]),/outside/],
  [page([],'repeat'),/Repeated/],
  [page([file('folder/x'),file('folder/X')]),/Conflicting/],
  [page([file('folder/file'),file('folder/file/child')]),/Conflicting/]
 ]){
  const h=await setup();h.row('folder/').click();h.setResponder('download-list',()=>response);
  await h.get('download').click();
  assert.equal(h.calls('save-locations').length,0);
  assert.match(h.get('message').textContent,problem);
 }
});

test('download all files is explicitly scoped to the bucket root and requires Save',async()=>{
 const h=await setup();await h.go('parent/');
 h.setResponder('download-list',()=>page([file('outside.txt'),file('parent/inside.txt')]));
 await h.context.downloadSelection(true);
 assert.deepEqual(h.calls('download-list'),[{ProfileID:'one',Bucket:'bucket-a',ConnectionIdentity:'listing-identity',Prefix:'',Token:'',WholeBucket:true}]);
 assert.match(h.get('save-summary').textContent,/All files in bucket-a/);
 assert.equal(h.calls('download').length,0);
 h.get('save-cancel').click();
 assert.equal(h.calls('download').length,0);
});

test('whole-bucket Save queues each page once, preserving markers and paths outside the current view',async()=>{
 const h=await setup();await h.go('parent/');
 const pages=new Map([
  ['',page([file('outside.txt')],'second')],
  ['second',page([{Key:'parent/empty/',Folder:true}],'last')],
  ['last',page([file('parent/deep/inside.txt')])]
 ]);
 h.setResponder('download-list',req=>pages.get(req.Token));
 await h.context.downloadSelection(true);
 const scope={ProfileID:'one',Bucket:'bucket-a',ConnectionIdentity:'listing-identity'};
 assert.deepEqual(h.calls('download-list'),[...pages.keys()].map(Token=>({...scope,Prefix:'',Token,WholeBucket:true})));
 assert.equal(h.calls('download').length,0);
 assert.match(h.get('save-summary').textContent,/2 files.*1 folder marker/);
 await h.get('save-form').onsubmit({preventDefault(){}});
 assert.deepEqual(h.calls('download'),['outside.txt','parent/empty/','parent/deep/inside.txt'].map(Key=>({
  ...scope,Key,Relative:Key,Path:'/Downloads',Overwrite:false
 })));
 assert.equal(h.get('save-dialog').open,false);
});

test('partial path input filters the parent without trimming matching folder names or changing uploads',async()=>{
 const h=await setup();
 h.setResponder('browse',()=>page([{Key:'team/projects/',Folder:true},file('team/proposal.docx')]));
 await h.go('team/pro');
 assert.equal(h.get('path').value,'team/');assert.equal(h.get('object-search').value,'pro');
 h.row('projects/').click();
 h.setResponder('download-list',()=>page([file('team/projects/report.txt')]));
 await queueSelectedDownload(h);
 assert.equal(h.calls('download')[0].Relative,'projects/report.txt');
 await h.get('upload').click();
 assert.equal(h.get('upload-destination').textContent,'s3://bucket-a/team/');
});

test('an upload cannot push a newer selection off the visible page during refresh',async()=>{
 const h=await setup(),pending=deferred();
 h.setResponder('transfers',()=>[{ID:'arrival',Direction:'upload',ProfileID:'one',Bucket:'bucket-a',Key:'added.txt',Status:'completed'}]);
 h.setResponder('browse',()=>pending.promise);
 const updating=h.context.transfers();await new Promise(r=>setImmediate(r));
 h.row('shared.txt').click();pending.resolve(page([file('added.txt')],'new-token'));await updating;
 assert.deepEqual(h.selected(),['shared.txt']);assert.equal(h.get('more').disabled,false);
 assert.match(h.get('message').textContent,/Refresh to see uploaded/);
});

test('a listing missing an actual connection identity cannot enable mutation actions',async()=>{
 const h=await setup();h.setResponder('browse',()=>page([file('unbound.txt')],'',''));await h.go('new/');assertUnavailable(h);assert.match(h.get('message').textContent,/Connection changed/);
});

test('failed deletion never restores old keys onto a replacement connection listing',async()=>{
 for(const changeBeforeRefresh of [false,true]){
  const h=await setup(),deletion=deferred();await h.row('shared.txt').click();await h.get('delete').click();h.get('delete-confirmation').value='delete';h.setResponder('delete-file',()=>deletion.promise);
  const pending=h.get('delete-form').onsubmit({preventDefault(){}});h.setResponder('browse',()=>page([file('shared.txt'),file('keep.txt')],'','replacement-identity'));
  if(changeBeforeRefresh){await h.get('refresh').click();await h.row('keep.txt').click()}
  const browseCalls=h.calls('browse').length;deletion.reject(Error('Connection changed after review'));await pending;
  assert.equal(h.calls('delete-file')[0].ConnectionIdentity,'listing-identity');assert.equal(h.calls('browse').length,browseCalls+(changeBeforeRefresh?0:1),'old deletions must not refresh a replacement identity listing');
  assert.deepEqual(h.selected(),changeBeforeRefresh?['keep.txt']:[],'failed keys from the reviewed connection must not select the same names on another connection');
  await h.get('delete-cancel').click();await h.get('download').click();
  assert.equal(h.calls('save-locations').length,changeBeforeRefresh?1:0,'replacement objects require their own explicit selection');
 }
});

test('pending deletion can finish while a same-location typed path probe has cleared the listing',async()=>{
 const h=await setup(),deletion=deferred(),probe=deferred();await h.row('shared.txt').click();await h.get('delete').click();h.get('delete-confirmation').value='delete';h.setResponder('delete-file',()=>deletion.promise);
 const pending=h.get('delete-form').onsubmit({preventDefault(){}});h.setResponder('browse',()=>probe.promise);const navigation=h.go('probe.txt');assertUnavailable(h);const browseCalls=h.calls('browse').length;
 deletion.reject(Error('Deletion denied'));await pending;assertUnavailable(h);assert.equal(h.calls('browse').length,browseCalls);assert.match(h.get('delete-summary').textContent,/Failed: shared.txt: Deletion denied/);assert.doesNotMatch(h.get('delete-error').textContent,/Cannot read|Some items may already/);
 probe.resolve(page([file('probe.txt')]));await navigation;assert.deepEqual(h.selected(),['probe.txt']);
});

test('slow and failed bucket navigation makes old rows and actions unavailable; recovery uses the destination bucket',async()=>{
 const h=await setup(),oldRow=h.row('shared.txt'),waiting=deferred();await oldRow.click();
 h.setResponder('browse',req=>req.Bucket==='bucket-b'?waiting.promise:page([file('shared.txt')],'a-token'));
 const navigation=h.selectBucket('bucket-b');assertUnavailable(h);assert.equal(h.get('path').value,'');
 await tryOldActions(h,oldRow);const requests=h.calls('browse').length;await h.get('more').click();assert.equal(h.calls('browse').length,requests,'old pagination must not send a token to the new bucket');
 waiting.reject(Error('Bucket access denied'));await navigation;assertUnavailable(h);assert.match(h.get('message').textContent,/Bucket access denied/);
 await tryOldActions(h,oldRow);
 h.setResponder('browse',req=>page([file('shared.txt',req.Bucket==='bucket-b'?2:1)]));await h.get('refresh').click();await h.row('shared.txt').click();
 await queueSelectedDownload(h);assert.equal(h.calls('download').length,1);assert.equal(h.calls('download')[0].Bucket,'bucket-b');assert.equal(h.calls('download')[0].ProfileID,'one');assert.equal(h.calls('download')[0].Key,'shared.txt');
 await h.get('delete').click();h.get('delete-confirmation').value='delete';await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.calls('delete-file').length,1);assert.deepEqual(h.calls('delete-file')[0],{ProfileID:'one',Bucket:'bucket-b',Key:'shared.txt',ETag:'same-content-etag',ConnectionIdentity:'listing-identity'});
});

test('slow and failed folder navigation cannot select or act on the previous folder; refresh recovers',async()=>{
 const h=await setup(),oldRow=h.row('shared.txt'),folder=h.row('folder/'),waiting=deferred();await oldRow.click();
 h.setResponder('browse',req=>req.Prefix==='folder/'?waiting.promise:page([file('shared.txt')]));
 const navigation=folder.ondblclick();assertUnavailable(h);assert.equal(h.get('path').value,'folder/');assert.equal(h.get('location').textContent,'bucket-a›folder');
 await tryOldActions(h,oldRow);await folder.click();await folder.ondblclick();assert.equal(h.calls('browse').at(-1).Prefix,'folder/');
 waiting.reject(Error('Folder access denied'));await navigation;assertUnavailable(h);assert.match(h.get('message').textContent,/Folder access denied/);
 await tryOldActions(h,oldRow);h.setResponder('browse',req=>page([file(req.Prefix+'shared.txt',3)]));await h.get('refresh').click();await h.row('shared.txt').click();
 await queueSelectedDownload(h);await h.get('delete').click();h.get('delete-confirmation').value='delete';await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.calls('download')[0].Key,'folder/shared.txt');assert.equal(h.calls('delete-file')[0].Key,'folder/shared.txt');assert.equal(h.calls('delete-file')[0].Bucket,'bucket-a');
});

test('Go clears the previous listing while a typed path probe is slow or fails',async()=>{
 const h=await setup(),oldRow=h.row('shared.txt'),waiting=deferred();await oldRow.click();h.setResponder('browse',()=>waiting.promise);
 const navigation=h.go('typed-folder');assertUnavailable(h);await tryOldActions(h,oldRow);
 waiting.reject(Error('Typed path denied'));await navigation;assertUnavailable(h);assert.match(h.get('message').textContent,/Typed path denied/);
 await tryOldActions(h,oldRow);h.setResponder('browse',req=>page([file(req.Prefix==='typed-folder'?'typed-folder/shared.txt':req.Prefix+'shared.txt')]));await h.go('typed-folder/');assert.equal(h.get('path').value,'typed-folder/');await h.row('shared.txt').click();assert.deepEqual(h.selected(),['typed-folder/shared.txt']);
});

test('late success or failure from a previous bucket leaves the newer location and status intact',async()=>{
 for(const outcome of ['success','failure']){
  const h=await setup(),waiting=deferred();h.setResponder('browse',req=>req.Bucket==='bucket-b'?waiting.promise:page([file('current-a.txt')],'current-a-token'));
  const navigation=h.selectBucket('bucket-b');await h.selectBucket('bucket-a');await h.row('current-a.txt').click();const currentRow=h.row('current-a.txt'),status=h.get('message').textContent;
  if(outcome==='success')waiting.resolve(page([file('stale-b.txt')],'stale-b-token'));else waiting.reject(Error('Old bucket failure'));
  await navigation;assert.equal(h.get('objects').children[0],currentRow);assert.equal(h.get('message').textContent,status);assert.equal(h.get('location').textContent,'bucket-a');assert.deepEqual(h.selected(),['current-a.txt']);
  h.setResponder('browse',req=>page([file('next-a.txt')]));await h.get('more').click();assert.equal(h.calls('browse').at(-1).Token,'current-a-token');assert.equal(h.calls('browse').at(-1).Bucket,'bucket-a');
 }
});

test('late folder results and typed-path probes cannot navigate after a newer request',async()=>{
 for(const typed of ['slow/','slow-file.txt']){
  for(const outcome of ['success','failure']){
   const h=await setup(),waiting=deferred();h.setResponder('browse',req=>req.Prefix===typed?waiting.promise:page([file(req.Prefix+'current.txt')]));
   const navigation=h.go(typed);await h.go('current/');await h.row('current.txt').click();const currentRow=h.row('current.txt'),status=h.get('message').textContent;
   if(outcome==='success')waiting.resolve(page([file(typed)],'stale-token'));else waiting.reject(Error('Old path failure'));
   await navigation;assert.equal(h.get('objects').children[0],currentRow);assert.equal(h.get('message').textContent,status);assert.equal(h.get('path').value,'current/');assert.equal(h.get('location').textContent,'bucket-a›current');assert.deepEqual(h.selected(),['current/current.txt']);assert.equal(h.get('more').hidden,true);
  }
 }
});

test('failed connection transitions disable old actions and selecting the connection again recovers',async()=>{
 const h=await setup(),oldRow=h.row('shared.txt'),waiting=deferred();await oldRow.click();h.setResponder('buckets',req=>req.ProfileID==='two'?waiting.promise:['bucket-a','bucket-b']);
 const navigation=h.selectConnection('two');assertUnavailable(h);assert.equal(h.get('location').textContent,'Choose a bucket');await tryOldActions(h,oldRow);
 waiting.reject(Error('Connection denied'));await navigation;assertUnavailable(h);assert.match(h.get('message').textContent,/Connection denied/);
 h.setResponder('buckets',()=>['bucket-a']);await h.selectConnection('two');await h.selectBucket('bucket-a');await h.row('shared.txt').click();await queueSelectedDownload(h);assert.equal(h.calls('download')[0].ProfileID,'two');
});

test('connection request identity discards earlier responses even when the same profile is selected again',async()=>{
 for(const outcome of ['success','failure']){
  const h=await setup(),waiting=deferred();let first=true;h.setResponder('buckets',req=>{if(req.ProfileID==='one'&&first){first=false;return waiting.promise}return req.ProfileID==='one'?['current-one']:['two-only']});
  const navigation=h.selectConnection('one');await h.selectConnection('two');await h.selectConnection('one');const currentBuckets=h.get('buckets').children[0],status=h.get('message').textContent;
  if(outcome==='success')waiting.resolve(['stale-one']);else waiting.reject(Error('Old connection failure'));
  await navigation;assert.equal(h.get('buckets').children[0],currentBuckets);assert.equal(currentBuckets.children[0].textContent,'▱ current-one');assert.equal(h.get('message').textContent,status);
 }
});

test('quiet refresh and pagination retain scoped rows and preserve selection changes made while loading',async()=>{
 const h=await setup();h.setResponder('browse',()=>page([file('a.txt'),file('b.txt')],'first-token'));await h.get('refresh').click();await h.row('a.txt').click();
 const refresh=deferred(),originalRow=h.row('a.txt');h.setResponder('browse',()=>refresh.promise);const pendingRefresh=h.context.browse(false,{quiet:true,preserveSelection:true});
 assert.equal(h.row('a.txt'),originalRow);assert.equal(h.get('download').disabled,false);assert.equal(h.get('more').disabled,true);await h.row('b.txt').onclick({ctrlKey:true});refresh.resolve(page([file('a.txt'),file('b.txt'),file('c.txt')],'second-token'));await pendingRefresh;assert.deepEqual(h.selected(),['a.txt','b.txt']);
 const more=deferred(),loadedRow=h.row('a.txt');h.setResponder('browse',()=>more.promise);const pendingMore=h.get('more').click();assert.equal(h.row('a.txt'),loadedRow);assert.equal(h.calls('browse').at(-1).Token,'second-token');assert.equal(h.get('download').disabled,false);await h.row('a.txt').onclick({ctrlKey:true});more.resolve(page([file('d.txt')]));await pendingMore;
 assert.equal(h.get('objects').children.length,4);assert.deepEqual(h.selected(),['b.txt']);assert.equal(h.get('more').hidden,true);
});

test('a same-location refresh failure retains the existing listing and safely scoped actions',async()=>{
 const h=await setup();await h.row('shared.txt').click();const loadedRow=h.row('shared.txt');h.setResponder('browse',()=>Promise.reject(Error('Refresh denied')));await h.get('refresh').click();
 assert.equal(h.row('shared.txt'),loadedRow);assert.deepEqual(h.selected(),['shared.txt']);assert.equal(h.get('download').disabled,false);assert.equal(h.get('delete').disabled,false);assert.equal(h.get('more').disabled,false);assert.match(h.get('message').textContent,/Refresh denied/);
 await queueSelectedDownload(h);assert.equal(h.calls('download')[0].Bucket,'bucket-a');assert.equal(h.calls('download')[0].Key,'shared.txt');
 h.setResponder('browse',()=>page([file('shared.txt',2)]));await h.get('refresh').click();assert.deepEqual(h.selected(),[]);await h.row('shared.txt').click();assert.match(h.get('details').textContent,/2 bytes/);
});

test('an open download and an in-flight batch deletion keep their original bucket after navigation',async()=>{
 const h=await setup();h.setResponder('browse',()=>page([file('a.txt'),file('b.txt')]));await h.get('refresh').click();h.get('select-all').click();await h.get('download').click();
 const firstDelete=deferred();let first=true;h.setResponder('delete-file',req=>{if(first){first=false;return firstDelete.promise}return req.Key});await h.get('delete').click();h.get('delete-confirmation').value='delete';const deleting=h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.calls('delete-file').length,1);
 await h.selectBucket('bucket-b');firstDelete.resolve('a.txt');await deleting;assert.deepEqual(h.calls('delete-file').map(req=>req.Bucket),['bucket-a','bucket-a']);assert.deepEqual(h.calls('delete-file').map(req=>req.Key),['a.txt','b.txt']);assert.equal(h.get('location').textContent,'bucket-b');assert.deepEqual(h.selected(),[]);
 await h.get('save-form').onsubmit({preventDefault(){}});assert.deepEqual(h.calls('download').map(req=>req.Bucket),['bucket-a','bucket-a']);assert.deepEqual(h.calls('download').map(req=>req.Key),['a.txt','b.txt']);
});

test('folder rows select before activation and checkbox keyboard events do not activate the row twice',async()=>{
 const h=await setup(),folder=h.row('folder/');
 assert.equal(folder.tabIndex,0);
 assert.equal(folder.children[0].children[0].attributes['aria-label'],'Select folder/');
 const fileRow=h.row('shared.txt'),checkbox=fileRow.children[0].children[0];assert.equal(fileRow.tabIndex,-1,'file row must not duplicate its checkbox in the tab order');assert.equal(checkbox.attributes['aria-label'],'Select shared.txt');
 let prevented=false;fileRow.onkeydown({target:checkbox,key:' ',preventDefault(){prevented=true}});assert.equal(prevented,false,'native checkbox Space activation must not be intercepted by row shortcuts');assert.deepEqual(h.selected(),[]);
 await checkbox.onclick({stopPropagation(){}});assert.deepEqual(h.selected(),['shared.txt'],'one native checkbox activation selects exactly once');
 const before=h.calls('browse').length;
 await folder.click();
 assert.equal(h.calls('browse').length,before);
 assert.equal(h.get('download').disabled,false);
 assert.equal(h.get('selection-count').textContent,'1 folder selected');
 await folder.ondblclick();
 assert.equal(h.calls('browse').length,before+1);assert.equal(h.calls('browse').at(-1).Prefix,'folder/');
});

test('selection metadata exposes complete literal keys and exact sizes while preserving its disclosure across refresh',async()=>{
 const h=await setup(),key='folder/<script>alert(1)</script>-'+('long-name-'.repeat(20))+'.bin',etag='<img src=x onerror=alert(1)>';
 h.setResponder('browse',()=>page([{...file(key,1048576),ETag:etag,StorageClass:'STANDARD'}]));await h.get('refresh').click();await h.row(key).click();
 const inspector=h.get('details').children[0],summary=inspector.children[0],metadata=inspector.children[1];
 assert.equal(inspector.tag,'details');assert.equal(summary.tag,'summary');assert.match(summary.textContent,/1 MiB/);assert.equal(summary.title,key);assert.doesNotMatch(summary.textContent,/ETag/,'raw hashes should be secondary inspection information');
 const values=()=>Object.fromEntries(metadata.children.reduce((pairs,element,index,children)=>index%2?pairs:[...pairs,[element.textContent,children[index+1].textContent]],[]));
 assert.deepEqual(values(),{'Object key':key,Bucket:'bucket-a',Size:(1048576).toLocaleString()+' bytes',ETag:etag,'Storage class':'STANDARD'});for(const child of metadata.children)assert.equal(child.children.length,0,'metadata must render literal text instead of HTML');
 inspector.open=true;await h.context.browse(false,{quiet:true});assert.equal(h.get('details').children[0],inspector);assert.equal(inspector.children[0],summary,'refresh must preserve the focused disclosure control');assert.equal(inspector.open,true,'refresh must retain the requested expanded state');assert.equal(values().ETag,etag);
 await h.row(key).onclick({ctrlKey:true});assert.match(h.get('details').textContent,/Select an object/);await h.row(key).click();assert.equal(h.get('details').children[0],inspector);assert.equal(inspector.open,true,'reselecting should preserve the inspector preference');
});

test('committed file deletions remain reported and only failures stay selected when refresh fails',async()=>{
 const h=await setup();h.setResponder('browse',()=>page([file('a.txt'),file('b.txt')]));await h.get('refresh').click();h.get('select-all').click();
 h.setResponder('delete-file',req=>{if(req.Key==='b.txt')throw Error('Access denied');return req.Key});h.setResponder('browse',()=>{throw Error('Offline during refresh')});
 await h.get('delete').click();assert.equal(h.calls('delete-file').length,0);h.get('delete-confirmation').value='delete';await h.get('delete-form').onsubmit({preventDefault(){}});
 assert.match(h.get('message').textContent,/Deleted 1 file.*Failed: b.txt: Access denied.*Listing refresh failed: Offline during refresh/);assert.deepEqual(h.selected(),['b.txt']);assert.equal(h.get('delete-dialog').open,true);assert.equal(h.get('delete-cancel').textContent,'Close');
});
test('folder deletion binds exact prefix preview and typed confirmation without activating or selecting the folder',async()=>{
 const h=await setup(),key='folder//% literal/';h.setResponder('browse',()=>page([{Key:key,Folder:true},file('keep.txt')]));await h.get('refresh').click();
 h.setResponder('preview-delete',req=>({PlanID:'opaque-one',Confirmation:req.Prefix,Objects:2,Versions:3,DeleteMarkers:1,MultipartUploads:1,TotalBytes:1024,Keys:[key+'<script>.txt']}));
 h.setResponder('execute-delete',()=>({Deleted:6,Aborted:1,Failures:[],Completed:true,BucketDeleted:false,Remaining:''}));
 const remove=h.row(key).children[1].children[1];let stopped=false;await remove.onclick({stopPropagation(){stopped=true}});assert.equal(stopped,true);assert.deepEqual(h.selected(),[]);assert.equal(h.get('download').disabled,true);assert.deepEqual(h.calls('preview-delete')[0],{ProfileID:'one',Bucket:'bucket-a',Prefix:key,Kind:'folder',ConnectionIdentity:'listing-identity'});
 assert.match(h.get('delete-rows').textContent,/<script>.txt/);assert.equal(h.get('delete-rows').children[0].children[0].children.length,0);assert.match(h.get('delete-summary').textContent,/3 versions.*1 delete marker.*1 unfinished upload/);
 h.get('delete-confirmation').value=key.slice(0,-1);await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.calls('execute-delete').length,0);
 await h.selectBucket('bucket-b');h.get('delete-confirmation').value='permanently delete';await h.get('delete-form').onsubmit({preventDefault(){}});assert.deepEqual(h.calls('execute-delete')[0],{PlanID:'opaque-one',Confirmation:key});assert.equal(h.get('location').textContent,'bucket-b');
});
test('folder action and review retry stay on the connection that supplied the folder',async()=>{
 const h=await setup();
 h.setResponder('preview-delete',()=>{throw Error('Connection changed')});
 await h.row('folder/').click();
 h.setResponder('profiles',()=>[{ID:'one',Name:'Replacement',Identity:'changed'}]);await h.context.profiles();
 await h.get('delete').click();
 assert.equal(h.get('delete-confirm').disabled,true);
 await h.selectBucket('bucket-b');
 await h.get('delete-review').click();
 assert.deepEqual(h.calls('preview-delete'),Array(2).fill({Kind:'folder',Bucket:'bucket-a',ProfileID:'one',Prefix:'folder/',ConnectionIdentity:'listing-identity'}));
 assert.equal(h.calls('execute-delete').length,0);
});

test('background upload completion preserves loaded pages and later selections after retry',async()=>{
 const h=await setup();
 const task={ID:'upload',Direction:'upload',Status:'failed',ProfileID:'one',Bucket:'bucket-a',Key:'added.txt'};
 h.setResponder('transfers',()=>[task]);await h.context.transfers();
 h.setResponder('browse',r=>r.Token?page([file('page-two.txt')]):page([file('shared.txt')],'initial-token'));
 await h.get('more').click();await h.row('page-two.txt').click();
 task.Status='completed';await h.context.transfers();
 assert.deepEqual(h.selected(),['page-two.txt']);
 assert.match(h.get('message').textContent,/Refresh to see uploaded/);
 await h.get('refresh').click();
 task.ID='second';task.Status='failed';await h.context.transfers();
 await h.row('shared.txt').click();
 task.Status='completed';await h.context.transfers();
 assert.deepEqual(h.selected(),['shared.txt']);
});

test('cancelled and superseded deletion previews cannot enable a later dialog',async()=>{
 const h=await setup(),waiting=deferred();h.setResponder('preview-delete',req=>req.Prefix==='old/'?waiting.promise:{PlanID:'new-plan',Confirmation:req.Prefix,Objects:1,Versions:0,DeleteMarkers:0,MultipartUploads:0,TotalBytes:1,Keys:['new/key']});
 const old=h.context.previewDelete('folder','one','bucket-a','old/','listing-identity');assert.equal(h.get('delete-confirm').disabled,true);h.get('delete-cancel').click();await h.context.previewDelete('folder','one','bucket-a','new/','listing-identity');
 waiting.resolve({PlanID:'old-plan',Confirmation:'old/',Objects:99,Versions:0,DeleteMarkers:0,MultipartUploads:0,TotalBytes:99,Keys:['old/key']});await old;
 assert.match(h.get('delete-context').textContent,/new\//);assert.doesNotMatch(h.get('delete-targets').textContent,/old\/key/);h.get('delete-confirmation').value='old/';h.get('delete-confirmation').oninput();assert.equal(h.get('delete-confirm').disabled,true);
});
test('partial recursive deletion requires a fresh reviewed plan and confirmation before another execution',async()=>{
 const h=await setup();let plans=0;h.setResponder('preview-delete',req=>({PlanID:'plan-'+(++plans),Confirmation:req.Prefix,Objects:1,Versions:0,DeleteMarkers:0,MultipartUploads:0,TotalBytes:1,Keys:['folder/key']}));h.setResponder('execute-delete',()=>({Deleted:1,Aborted:0,Failures:[{Key:'folder/locked',Error:'Retention locked'}],Completed:false,BucketDeleted:false,Remaining:'New objects remain'}));
 await h.context.previewDelete('folder','one','bucket-a','folder/','listing-identity');h.get('delete-confirmation').value='permanently delete';await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.calls('execute-delete').length,1);assert.equal(h.get('delete-review').hidden,false);assert.match(h.get('delete-error').textContent,/Retention locked.*\nNew objects remain/);
 await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.calls('execute-delete').length,1);await h.get('delete-review').click();assert.equal(plans,2);assert.equal(h.get('delete-confirmation').value,'');assert.equal(h.get('delete-confirm').disabled,true);
 h.get('delete-confirmation').value='permanently delete';await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.calls('execute-delete')[1].PlanID,'plan-2');
});


test('single-object delete requires typed confirmation and keeps a non-repeatable result open',async()=>{
 const h=await setup();await h.row('shared.txt').click();await h.get('delete').click();
 await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.calls('delete-file').length,0);
 h.get('delete-confirmation').value='DELETE';await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.calls('delete-file').length,0);
 h.get('delete-confirmation').value='delete';await h.get('delete-form').onsubmit({preventDefault(){}});
 assert.equal(h.calls('delete-file').length,1);assert.equal(h.get('delete-dialog').open,true);assert.equal(h.get('delete-confirm-section').hidden,true);assert.equal(h.get('delete-confirm').hidden,true);assert.equal(h.get('delete-cancel').textContent,'Close');assert.equal(h.get('delete-title').textContent,'Delete objects: status');
 await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.calls('delete-file').length,1);h.get('delete-cancel').click();assert.equal(h.get('delete-dialog').open,false);
});

test('review remaining files excludes successful deletes and requires a fresh confirmation',async()=>{
 const h=await setup();h.setResponder('browse',()=>page([file('a.txt'),file('b.txt')]));await h.get('refresh').click();h.get('select-all').click();
 let fail=true;h.setResponder('delete-file',req=>{if(req.Key==='b.txt'&&fail)throw Error('Access denied');return req.Key});
 await h.get('delete').click();h.get('delete-confirmation').value='delete';await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.get('delete-review').hidden,false);
 await h.get('delete-review').click();assert.equal(h.get('delete-confirmation').value,'');assert.equal(h.get('delete-rows').children.length,1);assert.match(h.get('delete-rows').textContent,/b.txt/);
 await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.calls('delete-file').length,2);
 fail=false;h.get('delete-confirmation').value='delete';await h.get('delete-form').onsubmit({preventDefault(){}});assert.deepEqual(h.calls('delete-file').map(r=>r.Key),['a.txt','b.txt','b.txt']);
});


test('uncertain recursive deletion result cannot resend a consumed plan',async()=>{
 const h=await setup();h.setResponder('preview-delete',req=>({PlanID:'uncertain-plan',Confirmation:req.Prefix,Objects:1,Versions:0,DeleteMarkers:0,MultipartUploads:0,TotalBytes:1,Keys:['folder/key']}));h.setResponder('execute-delete',()=>{throw Error('Connection lost')});
 await h.context.previewDelete('folder','one','bucket-a','folder/','listing-identity');h.get('delete-confirmation').value='permanently delete';await h.get('delete-form').onsubmit({preventDefault(){}});
 assert.equal(h.get('delete-title').textContent,'Delete objects: status');assert.equal(h.get('delete-review').hidden,false);assert.match(h.get('delete-error').textContent,/Some items may already have been deleted.*Connection lost/);
 await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(h.calls('execute-delete').length,1);
});

test('the newest bucket refresh wins in either order and clears a removed selection',async()=>{
 for(const olderFirst of [true,false]){
  const h=await setup(),first=deferred(),last=deferred(),requests=[first,last];
  const row=h.row('shared.txt');await row.click();
  h.setResponder('buckets',()=>requests.shift().promise);
  const status=h.get('message').textContent;
  const stale=h.context.refreshBuckets(),current=h.context.refreshBuckets();
  const finishOld=async()=>{first.resolve(['bucket-a','bucket-b']);await stale};
  if(olderFirst){
   await finishOld();
   assert.equal(h.get('message').textContent,status);
  }
  last.resolve(['bucket-b']);await current;
  if(!olderFirst)await finishOld();
  assert.equal(h.get('location').textContent,'Choose a bucket');
  assert.equal(h.get('buckets').children.length,1);
  assert.equal(h.get('upload').disabled,true);
  await tryOldActions(h,row);
 }
});

test('a stale initial load or refresh error cannot overwrite a more recent bucket selection',async()=>{
 for(const initial of [true,false])for(const fail of [true,false]){
  const h=await setup(),old=deferred();
  h.setResponder('buckets',()=>old.promise);
  const pending=initial?h.selectConnection('one'):h.context.refreshBuckets();
  h.setResponder('buckets',()=>['bucket-b']);
  await h.context.refreshBuckets();await h.selectBucket('bucket-b');await h.row('shared.txt').click();
  const status=h.get('message').textContent,active=h.get('buckets').children[0];
  if(fail)old.reject(Error('Stale request failed'));else old.resolve(['bucket-a']);
  await pending;
  assert.equal(h.get('buckets').children[0],active);
  assert.equal(h.get('location').textContent,'bucket-b');
  assert.equal(h.get('message').textContent,status);
  assert.deepEqual(h.selected(),['shared.txt']);
 }
});

test('a bucket mutation supersedes earlier refreshes and a later refresh supersedes auto-open',async()=>{
 const h=await setup(),old=deferred(),created=deferred();
 h.setResponder('buckets',()=>old.promise);
 const pending=h.context.refreshBuckets();
 h.setResponder('create-bucket',req=>req.Bucket);
 h.setResponder('buckets',()=>created.promise);
 await h.get('new-bucket').click();h.get('bucket-name').value='new-bucket';
 const creating=h.get('bucket-form').onsubmit({preventDefault(){}});
 await new Promise(resolve=>setImmediate(resolve));
 old.resolve([]);await pending;
 assert.equal(h.get('location').textContent,'bucket-a');
 h.setResponder('buckets',()=>['bucket-b','new-bucket']);
 await h.context.refreshBuckets();await h.selectBucket('bucket-b');
 created.resolve(['new-bucket']);await creating;
 assert.equal(h.get('location').textContent,'bucket-b');
 assert.equal(h.get('buckets').children.length,2);

 const beforeDelete=deferred();
 h.setResponder('buckets',()=>beforeDelete.promise);
 const refreshing=h.context.refreshBuckets();
 h.setResponder('buckets',()=>['new-bucket']);
 await h.context.refreshDeletedScope({kind:'bucket',target:{ProfileID:'one',Bucket:'bucket-b'}},{BucketDeleted:true});
 beforeDelete.resolve(['bucket-b','new-bucket']);await refreshing;
 assertUnavailable(h);
 assert.equal(h.get('buckets').children.length,1);
 assert.equal(h.get('buckets').children[0].children[0].title,'new-bucket');
});

test('create bucket validates names, cancels without mutation and opens the created bucket',async()=>{
 const h=await setup();h.setResponder('create-bucket',req=>req.Bucket);h.setResponder('buckets',()=>['bucket-a','new-bucket']);
 await h.get('new-bucket').click();assert.equal(h.get('bucket-dialog').open,true);assert.match(h.get('bucket-context').textContent,/One/);
 for(const name of ['Bad_Name','ab','a..b','127.0.0.1','reserved--x-s3']){h.get('bucket-name').value=name;h.get('bucket-name').oninput();assert.equal(h.get('bucket-confirm').disabled,true);await h.get('bucket-form').onsubmit({preventDefault(){}})}
 assert.equal(h.calls('create-bucket').length,0);h.get('bucket-cancel').click();assert.equal(h.get('bucket-dialog').open,false);
 await h.get('new-bucket').click();h.get('bucket-name').value='new-bucket';await h.get('bucket-form').onsubmit({preventDefault(){}});
 assert.deepEqual(h.calls('create-bucket'),[{ProfileID:'one',Bucket:'new-bucket'}]);assert.equal(h.get('bucket-dialog').open,false);assert.equal(h.get('location').textContent,'new-bucket');assert.equal(h.get('buckets').children.find(row=>row.children[0].textContent==='▱ new-bucket').children[0].attributes['aria-pressed'],'true');assert.match(h.get('message').textContent,/Created bucket: new-bucket/);
});

test('create bucket isolates navigation, guards duplicate submission and preserves provider errors',async()=>{
 const h=await setup(),waiting=deferred();h.setResponder('create-bucket',()=>waiting.promise);
 await h.get('new-bucket').click();h.get('bucket-name').value='new-bucket';const pending=h.get('bucket-form').onsubmit({preventDefault(){}});
 await h.get('bucket-form').onsubmit({preventDefault(){}});h.get('bucket-cancel').click();assert.equal(h.get('bucket-dialog').open,true);assert.equal(h.calls('create-bucket').length,1);
 await h.selectConnection('two');waiting.resolve('new-bucket');await pending;assert.equal(h.get('location').textContent,'Choose a bucket');assert.equal(h.calls('create-bucket')[0].ProfileID,'one');
 h.setResponder('create-bucket',()=>{throw Error('Access denied')});await h.get('new-bucket').click();h.get('bucket-name').value='other-bucket';await h.get('bucket-form').onsubmit({preventDefault(){}});assert.equal(h.get('bucket-dialog').open,true);assert.equal(h.get('bucket-name').value,'other-bucket');assert.match(h.get('bucket-error').textContent,/Access denied/);
});

test('bucket creation success remains successful when list refresh fails',async()=>{
 const h=await setup();h.setResponder('create-bucket',req=>req.Bucket);h.setResponder('buckets',()=>{throw Error('List denied')});
 await h.get('new-bucket').click();h.get('bucket-name').value='new-bucket';await h.get('bucket-form').onsubmit({preventDefault(){}});
 assert.equal(h.get('bucket-dialog').open,false);assert.match(h.get('message').textContent,/Created bucket: new-bucket.*listing refresh failed/);assert.equal(h.calls('create-bucket').length,1);
});
