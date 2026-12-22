var workspaceUI, bucketRequest = 0;
const desktopShell=typeof window!=='undefined'&&!!window.runtime;
let activeKey = null, rangeAnchor = null;
let selectionRevision=0,folderScan=null;
const uploadSelections=new Map();
const $=id=>document.getElementById(id);let session=location.hash.slice(1)||sessionStorage.getItem('harbor-session');if(session){sessionStorage.setItem('harbor-session',session);history.replaceState(null,'',location.pathname)}let profile='',bucket='',prefix='',next='',objects=[],selected=null,selectedKeys=new Set(),deleting=false,browseRequest=0,connectionRequest=0,listingContext=null,listingState='empty',objectFilter='',filterLocation='',sortKey='name',sortAscending=true;
function batchHeaders(id){return id?{'X-Harbor-Batch':id}:{}}
async function api(route,data={},signal,batchID){
 const r=await fetch('/api/'+route,{signal,method:'POST',headers:{'Content-Type':'application/json','Authorization':'Bearer '+session,...batchHeaders(batchID)},body:JSON.stringify(data)});
 if(!r.ok&&r.headers?.get('Content-Type')?.startsWith('text/plain'))throw Error((await r.text()).trim()||'Request failed');
 const v=await r.json();
 if(!r.ok)throw Error(v.error||'Request failed');
 return v;
}
async function beginDesktopBatch(Direction,{ProfileID,Bucket,ConnectionIdentity},Count){
 const id=await api('desktop-batch',{Direction,ProfileID,Bucket,ConnectionIdentity,Count});
 if(!id)throw Error('Unable to start transfer review. No transfers were queued.');
 return id;
}
// Only the close message is repeatable. A lost reply must never replay a file,
// folder marker or overwrite decision. Retry on the next healthy Tasks poll
// as well if the private transport is still down after two attempts.
const pendingBatchEnds=new Map();
const batchTrackingWarning='Unable to finish batch tracking. Check Tasks before retrying.';
async function finishDesktopBatch(ID,Folders,Failed,Skipped,Stopped){
 const end={ID,Folders,Failed,Skipped,Stopped};
 for(let i=0;i<2;i++){
  try{await api('desktop-batch',end);return ''}catch{}
 }
 pendingBatchEnds.set(ID,end);
 return batchTrackingWarning;
}
function message(s){$('message').textContent=s;$('message').className=/credential cleanup (?:is )?pending/i.test(s)?'status-warning':/failed|error|unable|could not|denied/i.test(s)?'status-error':/completed|saved|deleted|created/i.test(s)?'status-success':''}function action(fn){return async()=>{try{await fn()}catch(e){message(e.message)}}}function button(text,fn){const b=document.createElement('button');b.type='button';b.textContent=text;b.onclick=action(async()=>{await fn()});return b}function formatBytes(value){
 const bytes=Math.max(0,Number(value)||0),units=['B','KiB','MiB','GiB','TiB'];
 if(bytes<1024)return bytes.toLocaleString()+' B';
 const unit=Math.min(Math.floor(Math.log(bytes)/Math.log(1024)),units.length-1);
 return (bytes/Math.pow(1024,unit)).toLocaleString(undefined,{maximumFractionDigits:1})+' '+units[unit];
}
function clearBucket(){
 browseRequest++;
 bucket='';prefix='';objectFilter='';filterLocation='';
 $('path').value='';$('object-search').value='';
 closePathSuggestions();renderBreadcrumbs();clearListing();
}
// The list is appended to on save but ordered by ID on restart. Distinguish
// duplicate display names using public profile IDs, never credential references.
const connectionLabels=new Map();
function indexConnectionNames(list){
 connectionLabels.clear();
 if(!desktopShell)return;
 const groups=new Map();
 for(const p of list){
  const name=p.Name.normalize().trim().replace(/\s+/g,' ');
  if(!groups.has(name))groups.set(name,[]);
  groups.get(name).push(p.ID);
 }
 // A real name can itself look like an automatically generated label.
 const used=new Set(groups.keys());
 for(const [name,ids] of groups){
  if(ids.length===1)continue;
  ids.sort();
  for(const [i,id] of ids.entries()){
   // For older, non-random IDs use a deterministic number instead of
   // exposing arbitrary legacy metadata. Extend tags on prefix collisions.
   const tag=/^[0-9a-f]{32}$/.test(id)?id.slice(0,6):String(i+1);
   let label='#'+tag+' · '+name;
   for(let suffix=2;used.has(label);suffix++)label='#'+tag+'-'+suffix+' · '+name;
   used.add(label);
   connectionLabels.set(id,label);
  }
 }
}
function connectionName(owner){return connectionLabels.get(owner?.ID)||owner?.Name}
function connectionDescription(owner){
 return (owner.Endpoint||'Amazon S3')+' · '+(owner.Region||'Default region');
}
function labelConnection(control,owner){
 control.title=connectionName(owner);
 if(!desktopShell){control.textContent=control.title;return}
 const label=document.createElement('span'),detail=document.createElement('small');
 label.textContent=control.title;
 detail.textContent=connectionDescription(owner);
 label.append(detail);control.replaceChildren(label);
 control.title+=' · '+detail.textContent;
}
function updateWorkspace(){
 const owner=connectionProfiles?.find(p=>p.ID===profile),name=$('workspace-name'),description=$('workspace-description');
 if(name)name.textContent=owner?connectionName(owner):desktopShell?'':'Storage workspace';
 if(description)description.textContent=owner?connectionDescription(owner):'Choose a connection to browse your buckets';
 if(desktopShell&&description)description.title=description.textContent;
 for(const id of ['upload','new-folder','refresh','go','path','object-search','find-objects','clear-search','up'])$(id).disabled=!bucket||(id==='up'&&!prefix);
 $('test').disabled=!profile;$('new-bucket').disabled=!profile;
 workspaceUI?.update();
}
// Every bucket list request competes for the same sidebar. Only the newest
// request on this connection may change the listing or report a load error.
async function refreshBuckets({isCurrent=()=>true,announce=true,openCreated=''}={}){
 const owner=profile,connection=connectionRequest,navigation=browseRequest;
 if(!owner)return;
 const request=++bucketRequest;
 const current=()=>request===bucketRequest&&owner===profile&&connection===connectionRequest&&isCurrent();
 let names;
 try{names=await api('buckets',{ProfileID:owner})}
 catch(error){if(current())throw error;return}
 if(!current())return;

 const open=openCreated&&navigation===browseRequest&&names.includes(openCreated);
 if(open){bucket=openCreated;prefix=''}
 else if(bucket&&!names.includes(bucket))clearBucket();
 renderBuckets(names,owner);
 if(announce)message(names.length+' buckets available');
 if(open){
  try{await browse(false,{quiet:true})}
  catch(error){if(current())throw error}
 }
}
async function selectConnection(p,isCurrent=()=>true){
 if(!isCurrent())return;
 connectionRequest++;profile=p.ID;clearBucket();$('buckets').replaceChildren();message('Loading buckets…');
 for(const row of $('profiles').children){const b=row.children[0];b.classList[b.dataset.profile===p.ID?'add':'remove']('active');b.setAttribute('aria-pressed',String(b.dataset.profile===p.ID))}
 await refreshBuckets({isCurrent});
}
var profilesRequest=0;
async function profiles(isCurrent=()=>true){
 const request=++profilesRequest,list=await api('profiles');if(request!==profilesRequest||!isCurrent())return false;connectionProfiles=list;indexConnectionNames(list);updateWorkspace();
 workspaceUI?.accountsChanged();
 if(!profile){clearListing();message(list.length?'Choose a connection to browse your storage.':'Add your first connection to start browsing S3 storage.');}
 $('profiles').replaceChildren(...list.map(p=>{
 const row=document.createElement('div');row.className='connection-row';
 const select=document.createElement('button');labelConnection(select,p);select.setAttribute('aria-pressed',String(profile===p.ID));select.dataset.profile=p.ID;select.className='connection-select';select.onclick=action(()=>selectConnection(p));if(profile===p.ID)select.classList.add('active');
 const menu=document.createElement('details');menu.className='connection-menu';const toggle=document.createElement('summary');toggle.textContent='⋯';toggle.title='Actions for '+select.title;toggle.setAttribute('aria-label',toggle.title);
 const choices=document.createElement('div');choices.className='connection-choices';
 choices.append(button('Edit',()=>{menu.open=false;editConnection(p)}));choices.append(button('Delete',async()=>{menu.open=false;await deleteConnection(p)}));menu.append(toggle);menu.append(choices);row.append(select);row.append(menu);return row;
 }));
}
// The negative action is focused by default. Escape always declines.
function askQuestion(title,text,accept,decline='Cancel',onStop=null){
 const dialog=$('question-dialog');
 if(dialog.open)return Promise.resolve(false);
 $('question-title').textContent=title;$('question-text').textContent=text;
 $('question-yes').textContent=accept;$('question-no').textContent=decline;
 return new Promise(resolve=>{
  const finish=answer=>{
   if(!dialog.open)return;
   dialog.close();
   resolve(answer);
  };
  $('question-yes').onclick=()=>finish(true);
  $('question-no').onclick=()=>finish(false);
  $('question-stop').hidden=!onStop;
  $('question-stop').onclick=onStop?()=>{onStop();finish(false)}:null;
  dialog.oncancel=e=>{e.preventDefault();finish(false)};
  dialog.showModal();
  $('question-no').focus?.();
 });
}
async function deleteConnection(p){
 const name=connectionName(p),details=desktopShell?connectionDescription(p)+'\n\n':'';
 if(!await askQuestion('Delete connection “'+name+'”?',details+'This removes its saved settings and credentials from this computer. Buckets and files will not be deleted.','Delete connection'))return;
 const result=await api('delete-profile',{ProfileID:p.ID});
 if(profile===p.ID){profile='';connectionRequest++;$('buckets').replaceChildren();clearBucket()}
 await profiles();message(result?.Warning||'Deleted connection: '+name);
}
// Keep each visible listing attached to the location that produced it.
function currentListing(context=listingContext){return !!context&&context.Connection===connectionRequest&&profile===context.ProfileID&&bucket===context.Bucket&&prefix===context.Prefix&&objectFilter===context.Filter}
function clearListing(state='empty'){
 cancelFolderScan();selectionRevision++;
 updateWorkspace();listingContext=null;listingState=state;objects=[];next='';selectedKeys.clear();
 $('more').hidden=true;$('more').disabled=false;renderObjects([]);
}
async function browse(append=false,options={}){
 const previousSelection=selectionRevision;
 closePathSuggestions();const scope=JSON.stringify([profile,bucket,prefix]);if(filterLocation!==scope){objectFilter='';$('object-search').value='';filterLocation=scope}
 const previousContext=currentListing()?listingContext:null;
 if(append&&(!previousContext||!next||listingState==='loading'))return false;
 const previousObjects=append?objects.slice():[],token=append?next:'';
 const request=++browseRequest,target=Object.freeze({ProfileID:profile,Bucket:bucket,Prefix:prefix,Filter:objectFilter,Connection:connectionRequest});
 if(!previousContext)clearListing('loading');else listingState='loading';
 const canBrowse=target.ProfileID&&target.Bucket;
 if(!options.quiet)message(canBrowse?'Loading…':'Choose a bucket first');
 $('path').value=target.Prefix;$('path').placeholder='Bucket root';updateWorkspace();renderBreadcrumbs();$('more').disabled=true;
 if(!canBrowse){clearListing();return false}
 let page;try{page=await api('browse',{ProfileID:target.ProfileID,Bucket:target.Bucket,Prefix:target.Prefix+target.Filter,Token:token,...(append?{ConnectionIdentity:previousContext.ConnectionIdentity}:{})});if(!page.ConnectionIdentity||append&&page.ConnectionIdentity!==previousContext.ConnectionIdentity)throw Error('Connection changed; refresh and review the listing again')}
 catch(e){if(request!==browseRequest||!currentListing(target))return false;if(previousContext===listingContext&&currentListing(previousContext)){listingState='ready';$('more').disabled=false}else clearListing('error');throw e}
 if(request!==browseRequest||!currentListing(target))return false;
 const sameConnection=previousContext===listingContext&&previousContext?.ConnectionIdentity===page.ConnectionIdentity;
 const reset=options.resetSelection&&(!options.quiet||previousSelection===selectionRevision);
 const selectedKey=sameConnection&&!reset?[...selectedKeys]:[];
 if(options.afterUpload&&page.Next&&selectedKey.length){
  const visible=new Set(page.Objects.map(o=>o.Key));
  if(selectedKey.some(key=>!visible.has(key))){
   listingState='ready';$('more').disabled=false;
   return false;
  }
 }
 if(!sameConnection||reset)activeKey=rangeAnchor=null;
 objects=append?previousObjects.concat(page.Objects):page.Objects;next=page.Next;listingContext=Object.freeze({...target,ConnectionIdentity:page.ConnectionIdentity,Appended:append});listingState='ready';$('more').disabled=false;$('more').hidden=!next;renderObjects(selectedKey);
 if(!options.quiet){
  message(target.Bucket+'/'+target.Prefix+' · '+objects.length+' entries');
  // A wrapped status can add a page scrollbar. On navigation, reveal
  // the current folder again at the new width before the next paint.
  if(!previousContext&&target.Prefix)workspaceUI?.revealLocation();
 }
 return true;
}
let caRequest=null;
function updateConnectionControls(){
 const busy=connectionPending!==null||caRequest!==null;
 $('ca-browse').disabled=$('connection-save').disabled=busy;
}
function resetConnectionDraft(){
 connectionGeneration++;connectionPending=null;caRequest=null;
 $('ca-error').textContent='';updateConnectionControls();
}
function closeConnection(){resetConnectionDraft();$('connection').close()}
$('connection-CAFile').oninput=()=>{
 if(caRequest)caRequest.edited=true;
 $('ca-error').textContent='';
};
$('ca-browse').onclick=async()=>{
 if(!desktopShell||caRequest||connectionPending!==null||!$('connection').open)return;
 const field=$('connection-CAFile'),before=field.value;
 const request=caRequest={edited:false};
 const current=()=>caRequest===request&&$('connection').open;
 const unchanged=()=>current()&&!request.edited&&field.value===before;
 $('ca-error').textContent='';updateConnectionControls();
 let focus;
 try{
  const result=await api('desktop-ca-pick');
  if(!unchanged())return;
  if(result.Path)field.value=result.Path;
  focus=result.Path?'connection-CAFile':'ca-browse';
 }catch(error){
  if(unchanged()){
   $('ca-error').textContent=error.message;
   focus='ca-error';
  }
 }finally{
  if(caRequest===request){
   caRequest=null;updateConnectionControls();
   if(focus)$(focus).focus?.();
  }
 }
};
$('add').onclick=()=>editConnection();$('close').onclick=closeConnection;$('connection').oncancel=resetConnectionDraft;$('form').onsubmit=async e=>{
 e.preventDefault();if(caRequest||connectionPending===connectionGeneration)return;
 const generation=connectionGeneration,isCurrent=()=>generation===connectionGeneration;
 let navigationConnection=connectionRequest,navigationBrowse=browseRequest,navigationBuckets=bucketRequest;
 const isNavigationCurrent=()=>isCurrent()&&navigationConnection===connectionRequest&&navigationBrowse===browseRequest&&navigationBuckets===bucketRequest;
 connectionPending=generation;updateConnectionControls();$('connection-error').textContent='';let committed=false,warning='';
 try{
 const f=new FormData(e.target);
 const result=await api('save',{Profile:{ID:editingConnection,Name:f.get('Name'),Endpoint:f.get('Endpoint'),Region:f.get('Region'),PathStyle:f.has('PathStyle'),CAFile:f.get('CAFile')},Secret:{AccessKey:credentialValue('AccessKey'),SecretKey:credentialValue('SecretKey'),SessionToken:credentialValue('SessionToken')}});
 const saved=result?.Value||result;committed=true;warning=result?.Warning||'';
 if(!isCurrent()){if(warning)message(warning);return}
 e.target.reset();$('connection').close();await profiles(isCurrent);if(!isNavigationCurrent())return;
 const updated=connectionProfiles.find(p=>p.ID===saved.ID);
 let navigationError='';if(updated){try{
  const navigation=selectConnection(updated,isNavigationCurrent);
  // This save owns the selection it just started. Any later connection or
  // listing request belongs to newer navigation and supersedes its refresh.
  navigationConnection=connectionRequest;navigationBrowse=browseRequest;navigationBuckets=bucketRequest;await navigation;
 }catch(e){navigationError='; bucket listing failed: '+e.message}}if(!isNavigationCurrent())return;
 message((result?.Warning||'Connection saved securely')+navigationError);
 }catch(e){if(isCurrent()){if(committed){if(isNavigationCurrent())message((warning||'Connection saved securely')+'; refresh failed: '+e.message)}else $('connection-error').textContent=e.message}}
 finally{if(isCurrent()){connectionPending=null;updateConnectionControls()}if(committed&&warning&&!isNavigationCurrent())message(warning)}
};$('refresh').onclick=action(()=>browse(false,{resetSelection:true}));$('go').onclick=action(openTypedPath);$('up').onclick=action(goUp);$('test').onclick=action(async()=>{if(!profile)throw Error('Choose a connection first');message(await api('test',{ProfileID:profile}))});$('more').onclick=action(()=>browse(true));action(profiles)();

let uploading=false,uploadTarget=null,uploadItems=[],uploadStop=false,uploadCollecting=false,uploadGeneration=0;
function localChild(directory,name){const sep=directory.includes('\\')?'\\':'/';return directory.replace(/[\\/]$/,'')+sep+name}
function renderUpload(){
 const busy=uploading||uploadCollecting;
 $('upload-dropzone').setAttribute('aria-disabled',String(busy));
 $('upload-confirm').disabled=busy||!uploadItems.length;
 $('upload-clear').disabled=busy||!uploadItems.length;
 $('upload-add-files').disabled=busy;$('upload-add-folder').disabled=busy;
 $('upload-cancel').textContent=uploading?(uploadStop?'Stopping after this file…':'Stop after this file'):'Cancel';
 $('upload-empty').hidden=uploadItems.length>0;$('upload-table').hidden=!uploadItems.length;
 const folders=uploadItems.filter(i=>i.folder).length;
 const n=uploadItems.length-folders;
 $('upload-selection').textContent=n+' '+(n===1?'file':'files')+(folders?' · '+folders+' empty folder'+(folders===1?'':'s'):'')+' · '+formatBytes(uploadItems.reduce((sum,item)=>sum+item.file.size,0));
 $('upload-rows').replaceChildren(...uploadItems.map(item=>{
  const row=document.createElement('tr');
  for(const value of [item.path+(item.folder?"/":""),item.folder?"Folder":item.file.name.includes('.')?item.file.name.split('.').pop().toUpperCase():'File',formatBytes(item.file.size),item.status||'Ready']){const cell=document.createElement('td');cell.textContent=value;cell.title=value;row.append(cell)}
  const cell=document.createElement('td'),remove=button('Remove',()=>{if(busy)return;releaseLocal([item]);const index=uploadItems.indexOf(item);uploadItems=uploadItems.filter(peer=>peer!==item);renderUpload();const nextRow=$('upload-rows').children[Math.min(index,uploadItems.length-1)];(nextRow?.children[4].children[0]||$('upload-add-files')).focus?.()});remove.disabled=busy;remove.setAttribute('aria-label','Remove '+item.path);cell.append(remove);row.append(cell);return row;
 }));
}
function addUploadFiles(files){
 if(uploading||uploadCollecting||!uploadTarget||!$('upload-dialog').open)return;
 const errors=[];
 for(const entry of files){
  const file=entry.file||entry,path=entry.path||file.webkitRelativePath||file.name;
  if(!path||path.startsWith('/')||path.split('/').some(part=>!part||part==='.'||part==='..')||path.includes('\0')){errors.push('Invalid file path: '+path);continue}
  if(file.size>5*1024**3){errors.push(path+' exceeds the 5 GiB file limit.');continue}
  if(desktopShell&&!entry.ticket&&file.size>64*1024**2){errors.push(path+': use Add files or Add folder for desktop files larger than 64 MiB.');continue}
  if(uploadItems.some(item=>item.path===path)){errors.push(path+' is already in the list. Remove it before choosing a replacement.');continue}
  if(uploadItems.length>=1000){errors.push('Select up to 1,000 files per upload.');break}
  uploadItems.push({file,path,folder:!!entry.folder,ticket:entry.ticket,status:'Ready'});
 }
 $('upload-error').textContent=errors.join('\n');renderUpload();
}
async function openUpload(picker,dropped=null){
 if(uploading||$('upload-dialog').open)return;
 cancelFolderScan();
 if(!bucket)throw Error('Choose a bucket first');uploadGeneration++;uploadItems=[];uploadStop=false;uploadCollecting=false;
 const identity=currentListing()?listingContext.ConnectionIdentity:connectionProfiles.find(p=>p.ID===profile)?.Identity;
 if(!identity)throw Error('Refresh the connection before uploading');
 uploadTarget=Object.freeze({ProfileID:profile,Bucket:bucket,Prefix:prefix,ConnectionIdentity:identity});
 $('upload-destination').textContent='s3://'+bucket+'/'+prefix;
 $('upload-connection').textContent=connectionName(connectionProfiles.find(p=>p.ID===profile))||profile;
 $('upload-error').textContent='';renderUpload();$('upload-dialog').showModal();
 // Start collection in this turn, before a cancel/reopen can replace the draft.
 if(picker||dropped)await pickUploadFiles(picker==='folder',dropped);
}
$('upload').onclick=action(()=>openUpload());

function emptyUploadFolder(path){
 return {path,folder:true,file:{name:path.split('/').pop(),size:0}};
}
// The list returns display metadata only. Each selection is reviewed against
// the captured destination and returns single-use file references for Go.
let localPicker=null,lastLocalPath='',activeDropID='';
function releaseLocal(items,DropID){
 const tickets=items.map(i=>i.ticket).filter(Boolean);
 if(tickets.length||DropID)api('upload-release',{Tickets:tickets,DropID}).catch(()=>{}); // Expiry also clears abandoned drafts.
}
function closeLocal(){
 const opener=localPicker?.folder?'upload-add-folder':'upload-add-files';
 localPicker=null;
 $('local-dialog').close();
 $('local-items').replaceChildren();
 uploadCollecting=false;
 renderUpload();
 $(opener).focus?.({preventScroll:true});
}
function validLocal(p,request=p.request){
 return p===localPicker&&request===p.request&&p.generation===uploadGeneration&&$('local-dialog').open;
}
function updateLocal(p){
 const count=p.selected.size,dir=p.dir;
 $('local-count').textContent=p.loading?'Opening folder…':p.adding?'Checking selection…':count+' selected';
 $('local-go').disabled=$('local-path').disabled=$('local-home').disabled=$('local-downloads').disabled=p.adding;
 $('local-up').disabled=p.adding||!dir||dir.Parent===dir.Path;
 $('local-all').disabled=p.adding||!p.options.length;
 $('local-all').textContent=count&&count===p.options.length?'Clear selection':'Select all';
 $('local-current').hidden=!p.folder;
 $('local-current').disabled=p.adding||!p.folder||!dir||dir.Parent===dir.Path||!!count;
 $('local-add').disabled=p.adding||!dir||!count;
 $('local-add').textContent=count?'Add selected ('+count+')':'Add selected';
 $('local-items').setAttribute('aria-busy',String(p.loading||p.adding));
 for(const opt of p.options){
  const chosen=p.selected.has(opt.name);
  opt.control.setAttribute('aria-pressed',String(chosen));
  opt.mark.textContent=chosen?'✓':'□';
  opt.control.disabled=p.adding;
 }
}
function chooseLocal(p,index,e){
 if(!validLocal(p)||p.adding||!p.dir)return;
 const name=p.options[index].name;
 if(e.shiftKey&&p.anchor!==null){
  if(!e.ctrlKey&&!e.metaKey)p.selected.clear();
  for(let i=Math.min(index,p.anchor);i<=Math.max(index,p.anchor);i++)p.selected.add(p.options[i].name);
 }else{
  if(p.selected.has(name))p.selected.delete(name);else p.selected.add(name);
  p.anchor=index;
 }
 updateLocal(p);
}
function renderLocal(p){
 const dir=p.dir,request=p.request;
 const list=$('local-items');
 list.replaceChildren();
 function render(name,isFolder,size){
  const row=document.createElement('div');row.className='local-row';
  const open=()=>{if(validLocal(p,request)&&!p.adding)return loadLocal(localChild(dir.Path,name))};
  const control=button('',open);control.className='local-choice';control.title=name;
  const mark=document.createElement('span');mark.className='local-mark';mark.setAttribute('aria-hidden','true');
  const label=document.createElement('span');label.className='local-name';label.textContent=name;
  const detail=document.createElement('span');detail.className='local-size';detail.textContent=isFolder?'Folder':formatBytes(size);
  if(isFolder===p.folder){
   const index=p.options.length;
   p.options.push({name,mark,control});
   control.append(mark);
   control.onclick=(e={})=>{if(validLocal(p,request))chooseLocal(p,index,e)};
  }
  if(workspaceUI)control.append(workspaceUI.icon(isFolder?'folder':'file'));
  control.append(label,detail);row.append(control);
  if(isFolder&&p.folder){
   const enter=button('Open',open);enter.className='local-open';
   enter.setAttribute('aria-label','Open '+name);row.append(enter);
   control.ondblclick=action(open);
  }
  list.append(row);
 }
 for(const name of dir.Folders)render(name,true);
 if(!p.folder)for(const file of dir.Files||[])render(file.Name,false,file.Size);
 if(!list.children.length)list.textContent=p.folder?'No subfolders. You can add the current folder.':'No files or folders here.';
 list.scrollTop=0;
}
function resetLocal(p){
 p.request++;p.dir=null;p.options=[];p.selected.clear();p.anchor=null;p.loading=false;
 $('local-items').replaceChildren();$('local-error').textContent='';updateLocal(p);
}
async function loadLocal(path=''){
 const p=localPicker;
 if(!p||p.adding)return;
 resetLocal(p);const request=p.request;
 p.loading=true;$('local-path').value=path;updateLocal(p);
 try{
  const dir=await api('upload-locations',{...p.target,Path:path});
  if(!validLocal(p,request))return;
  p.dir=dir;p.home=dir.Home;$('local-path').value=dir.Path;
  renderLocal(p);
 }catch(error){if(validLocal(p,request))$('local-error').textContent='Could not open folder. '+error.message}
 finally{if(validLocal(p,request)){p.loading=false;updateLocal(p)}}
}
function reviewLocalSelection(entries){
 if(!entries.length||entries.some(f=>!f.folder&&!f.ticket)){
  releaseLocal(entries);throw Error('Choose the files again to refresh their metadata.');
 }
 if(entries.length+uploadItems.length>1000){
  releaseLocal(entries);throw Error('The review can hold up to 1,000 items. Choose fewer or remove items first.');
 }
 if(localPicker){
  lastLocalPath=localPicker.dir.Path;
  closeLocal();
 }
 uploadCollecting=false;
 addUploadFiles(entries.map(f=>({file:{name:f.name,size:f.size},path:f.path,folder:f.folder,ticket:f.ticket})));
 const kept=new Set(uploadItems.map(i=>i.ticket));
 releaseLocal(entries.filter(f=>f.ticket&&!kept.has(f.ticket)));
 revealUploadReview();
}
async function addLocal(current=false){
 const p=localPicker;
 if(!p||!p.dir||p.adding||$(current?'local-current':'local-add').disabled)return;
 p.adding=true;updateLocal(p);$('local-error').textContent='';
 try{
  const entries=await api('upload-selection',{...p.target,LocationID:p.dir.LocationID,Folder:p.folder,Current:current,Names:[...p.selected]});
  if(!validLocal(p)){releaseLocal(entries);return}
  reviewLocalSelection(entries);
 }catch(error){if(validLocal(p))$('local-error').textContent='Could not add selection. '+error.message}
 finally{if(validLocal(p)){p.adding=false;updateLocal(p)}}
}
async function pickUploadFiles(folder,dropped=null){
 if(uploading||uploadCollecting||!uploadTarget||!$('upload-dialog').open)return;
 uploadCollecting=true;renderUpload();$('upload-error').textContent='';
 if(desktopShell){
  const generation=uploadGeneration,target=uploadTarget,connection=connectionRequest;
  const current=()=>generation===uploadGeneration&&target===uploadTarget&&$('upload-dialog').open;
  const validDestination=()=>connection===connectionRequest&&target.ProfileID===profile&&target.Bucket===bucket&&target.Prefix===prefix&&
   (!currentListing()||listingContext.ConnectionIdentity===target.ConnectionIdentity);
  const finish=error=>{
   uploadCollecting=false;renderUpload();
   if(error){
    $('upload-error').textContent='Could not add selection. '+error.message;
    revealUploadReview();
   }else $(folder?'upload-add-folder':'upload-add-files').focus?.();
  };
  try{
   const result=dropped?await selectDroppedFiles(target,dropped,()=>current()&&validDestination()):
    await api('desktop-upload-pick',{...target,Folder:folder});
   const {entries=[],unavailable}=result;
   if(!current()){releaseLocal(entries);return}
   if(!validDestination()){
    releaseLocal(entries);throw Error('The destination changed. Close this draft and review the destination again.');
   }
   if(!unavailable){
    if(entries.length)reviewLocalSelection(entries);else finish();
    return;
   }
  }catch(error){
   if(current())finish(error);
   return;
  }
 }
 localPicker={folder,generation:uploadGeneration,target:uploadTarget,request:0,selected:new Set(),adding:false};
 $('local-title').textContent=folder?'Choose folders':'Choose files';
 $('local-help').textContent=folder?'Select folders to include their contents, or use Open to browse inside.':'Select one or more files. Open a folder to see its contents.';
 if(desktopShell)$('local-help').textContent='Windows picker unavailable. '+$('local-help').textContent;
 $('local-dialog').showModal();
 await loadLocal(lastLocalPath);
}
$('local-form').onsubmit=e=>{e.preventDefault();return loadLocal($('local-path').value)};
$('local-path').oninput=()=>{if(localPicker&&!localPicker.adding)resetLocal(localPicker)};
$('local-up').onclick=()=>localPicker?.dir&&loadLocal(localPicker.dir.Parent);
$('local-home').onclick=()=>loadLocal(localPicker?.home||'');
$('local-downloads').onclick=()=>loadLocal();
$('local-all').onclick=()=>{
 const p=localPicker;if(!p||p.adding)return;
 if(p.selected.size===p.options.length)p.selected.clear();
 else p.selected=new Set(p.options.map(o=>o.name));
 updateLocal(p);
};
$('local-items').onkeydown=e=>{
 const p=localPicker;if(!p||p.adding)return;
 if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='a'){
  e.preventDefault();p.selected=new Set(p.options.map(o=>o.name));updateLocal(p);return;
 }
 if(e.key==='Backspace'){e.preventDefault();$('local-up').click();return}
 const nodes=[...$('local-items').querySelectorAll('.local-choice')],i=nodes.indexOf(e.target);
 if(i<0||!['ArrowUp','ArrowDown','Home','End'].includes(e.key))return;
 e.preventDefault();
 const j=Math.max(0,Math.min(nodes.length-1,({ArrowUp:i-1,ArrowDown:i+1,Home:0,End:nodes.length-1})[e.key]));
 nodes[j].focus();
 if(e.shiftKey&&nodes[j].hasAttribute('aria-pressed')){
  if(p.anchor===null)p.anchor=Math.max(0,p.options.findIndex(o=>o.control===nodes[i]));
  chooseLocal(p,p.options.findIndex(o=>o.control===nodes[j]),e);
 }
};
$('local-current').onclick=()=>addLocal(true);
$('local-add').onclick=()=>addLocal();
$('local-cancel').onclick=closeLocal;
$('local-dialog').oncancel=e=>{e.preventDefault();closeLocal()};
$('upload-add-files').onclick=()=>pickUploadFiles(false);
$('upload-add-folder').onclick=()=>pickUploadFiles(true);
$('upload-clear').onclick=()=>{if(!uploading&&!uploadCollecting){releaseLocal(uploadItems);uploadItems=[];$('upload-error').textContent='';renderUpload()}};
function closeUpload(){
 if(localPicker)closeLocal();
 uploadGeneration++;uploadCollecting=false;releaseLocal(uploadItems,activeDropID);activeDropID='';
 $('upload-dialog').close();uploadItems=[];uploadTarget=null;
}
$('upload-cancel').onclick=()=>{if(uploading){uploadStop=true;renderUpload()}else closeUpload()};
$('upload-dialog').oncancel=e=>{e.preventDefault();if(!uploading)closeUpload()};
const uploadDrop=$('upload-dropzone');
uploadDrop.onclick=()=>$('upload-add-files').onclick();
uploadDrop.onkeydown=e=>{if(e.target===uploadDrop&&(e.key==='Enter'||e.key===' ')){e.preventDefault();$('upload-add-files').onclick()}};
async function droppedUploadFiles(data){
 const result=[];
 async function visit(entry,parent=''){
  const path=parent+entry.name;
  if(entry.isFile){const file=await new Promise((resolve,reject)=>entry.file(resolve,reject));result.push({file,path});if(result.length>1000)throw Error('Select up to 1,000 files per upload.');return}
  if(entry.isDirectory){
   const reader=entry.createReader(),start=result.length;
   for(;;){
    const batch=await new Promise((resolve,reject)=>reader.readEntries(resolve,reject));
    if(!batch.length)break;
    for(const child of batch)await visit(child,path+'/');
   }
   if(result.length===start)result.push(emptyUploadFolder(path));
   if(result.length>1000)throw Error('Select up to 1,000 files per upload.');
  }
 }
 const entries=Array.from(data.items||[]).filter(item=>item.kind==='file').map(item=>item.webkitGetAsEntry?.()||item.getAsEntry?.());
 if(entries.length&&entries.every(Boolean)){for(const entry of entries)await visit(entry);return result}
 return Array.from(data.files||[]);
}
async function browserUploadDrop(e){
 e.preventDefault();uploadDrop.classList.remove('drag-over');if(uploading||uploadCollecting)return;
 const generation=uploadGeneration;uploadCollecting=true;renderUpload();$('upload-error').textContent='Reading dropped files…';
 try{const files=await droppedUploadFiles(e.dataTransfer);if(generation!==uploadGeneration)return;uploadCollecting=false;addUploadFiles(files);if(!files.length)$('upload-error').textContent='No files found. Use Add files or Add folder to choose files.'}
 catch(error){if(generation===uploadGeneration)$('upload-error').textContent='Could not add dropped files: '+error.message}
 finally{if(generation===uploadGeneration){uploadCollecting=false;renderUpload();revealUploadReview()}}
}
async function selectDroppedFiles(target,files,current){
 const view=window.chrome?.webview;
 const fallback='Windows could not verify this drop. Please use Add files or Add folder.';
 if(!files.length||!view?.postMessageWithAdditionalObjects)throw Error(fallback);
 if(files.length>1000)throw Error('Select up to 1,000 entries per upload.');
 $('upload-error').textContent='Reading dropped files…';
 const {DropID}=await api('desktop-upload-drop',target);
 if(!current()){releaseLocal([],DropID);return {}}
 if(!DropID)throw Error(fallback);
 // Hand only the OS-backed objects to WebView2. Never serialize a path,
 // enumerate a directory or read the contents in the desktop renderer.
 try{view.postMessageWithAdditionalObjects('harbor:drop:'+DropID,files)}
 catch{releaseLocal([],DropID);throw Error(fallback)}
 activeDropID=DropID;
 try{return await api('desktop-upload-drop',{...target,DropID})}
 finally{if(activeDropID===DropID)activeDropID=''}
}
if(desktopShell){
 const pane=$('file-list'),form=$('upload-form');
 const allowed=area=>!uploading&&!uploadCollecting&&!localPicker&&!document.querySelector?.('dialog[open]:not(#upload-dialog)')&&
  (area===pane?!$('upload-dialog').open&&currentListing()&&listingState==='ready':$('upload-dialog').open&&!!uploadTarget);
 // Block WebView navigation or file insertion elsewhere, including dialogs.
 for(const type of ['dragover','drop'])document.addEventListener?.(type,e=>{
  if(e.dataTransfer?.types.includes('Files')){e.preventDefault();e.dataTransfer.dropEffect='none'}
 },true);
 for(const area of [pane,form]){
  const highlight=area===pane?pane:uploadDrop;
  area.ondragover=e=>{
   e.preventDefault();
   if(e.isTrusted&&e.dataTransfer?.types.includes('Files')&&allowed(area)){
    e.dataTransfer.dropEffect='copy';highlight.classList.add('drag-over');
   }
  };
  area.ondragleave=e=>{if(!area.contains(e.relatedTarget))highlight.classList.remove('drag-over')};
  area.ondrop=async e=>{
   e.preventDefault();e.stopPropagation();highlight.classList.remove('drag-over');
   if(!e.isTrusted||!e.dataTransfer?.types.includes('Files')||!allowed(area))return;
   // The drag data store is protected as soon as the event returns.
   const files=Array.from(e.dataTransfer.files);
   if(area===pane)return openUpload(null,files);
   return pickUploadFiles(false,files);
  };
 }
}else{
 uploadDrop.ondragover=e=>{e.preventDefault();if(!uploading&&!uploadCollecting)uploadDrop.classList.add('drag-over')};
 uploadDrop.ondragleave=()=>uploadDrop.classList.remove('drag-over');
 uploadDrop.ondrop=browserUploadDrop;
}
function revealUploadReview(){
 // Returning from the chooser must not put a second Enter on Upload.
 const review=$('upload-error').textContent?$('upload-error'):$('upload-review');
 review.focus?.({preventScroll:true});
 review.scrollIntoView?.({block:'start'});
}
$('upload-form').onsubmit=async e=>{
 e.preventDefault();if(uploading||uploadCollecting)return;
 if(!uploadItems.length||!uploadTarget){$('upload-error').textContent='Choose files and a destination before uploading. Close and reopen Upload if the destination is missing.';return}
 uploading=true;uploadStop=false;let queued=0;const errors=[];
 const target={...uploadTarget},items=uploadItems.slice();$('upload-error').textContent='';renderUpload();
 const markers=new Set(),reviewedSelection=selectionRevision;
 let batchID,trackingError='';
 if(desktopShell){
  try{batchID=await beginDesktopBatch('upload',target,items.length)}
  catch(error){uploading=false;renderUpload();$('upload-error').textContent=error.message;revealUploadReview();return}
 }
 // The draft is locked during submission. Update just the changing cell,
 // so a full 1,000-item batch only renders the table on entry and exit.
 try{for(const [index,item] of items.entries()){
  if(uploadStop)break;
  const status=$('upload-rows').children[index].children[3];
  item.status='Preparing…';status.textContent=status.title=item.status;
  try{
   // Materialize each directory once, including the selected root. Do
   // not queue children if the parent marker failed or the draft stopped.
   const parts=item.path.split('/');
   if(!item.folder)parts.pop();
   let key=target.Prefix;
   for(const segment of parts){
    key+=segment+'/';
    if(markers.has(key))continue;
    if(uploadStop)break;
    await api('upload-folder',{...target,Key:key},undefined,batchID);
    markers.add(key);
   }
   // A Stop while the final marker was in flight cannot undo its creation.
   if(item.folder&&markers.has(target.Prefix+item.path+'/')){item.status='Created';status.textContent=status.title=item.status;continue}
   if(uploadStop){item.status='Ready';break}
   let transferID;
   if(item.ticket)transferID=await api('upload-local',{...target,Key:target.Prefix+item.path,Ticket:item.ticket},undefined,batchID);
   else{
    const query=new URLSearchParams({profile:target.ProfileID,bucket:target.Bucket,key:target.Prefix+item.path,identity:target.ConnectionIdentity});
    const response=await fetch('/api/upload?'+query,{method:'POST',headers:{Authorization:'Bearer '+session,'Content-Type':'application/octet-stream',...batchHeaders(batchID)},body:item.file});
    if(!response.ok)throw Error((await response.text()).trim()||'Upload could not be prepared');
    transferID=await response.json();
   }
   if(transferID&&!['completed','cancelled','failed'].includes(transferStates.get(transferID)))uploadSelections.set(transferID,reviewedSelection);
   item.status='Queued';queued++;
  }catch(error){item.status='Failed';errors.push(item.path+': '+error.message)}
  status.textContent=status.title=item.status;
 }}finally{
  if(batchID)trackingError=await finishDesktopBatch(batchID,items.filter(item=>item.status==='Created').length,errors.length,0,uploadStop);
  uploading=false;
 }
 uploadItems=uploadItems.filter(item=>item.status!=='Queued'&&item.status!=='Created');renderUpload();
 if(!uploadItems.length)closeUpload();
 else $('upload-error').textContent=(uploadStop?'Stopped adding uploads. Already queued transfers continue in Tasks.\n':'')+errors.join('\n');
 // Finalize this draft before awaiting status refresh: the user can now open a
 // different draft, which this completed operation must never close or modify.
 const finishedGeneration=uploadGeneration,allCreated=!uploadItems.length;
 if(queued){message(queued+' '+(queued===1?'upload':'uploads')+' queued');try{await transfers()}catch(error){if(uploadGeneration===finishedGeneration)message('Uploads were queued, but transfer status could not be refreshed: '+error.message)}}
 // Queued files refresh on completion. Only a marker-only operation needs
 // an independent refresh. Otherwise a second request can undo a new choice.
 if(markers.size&&!queued&&uploadGeneration===finishedGeneration&&currentListing()&&target.ProfileID===profile&&target.Bucket===bucket&&target.Prefix===prefix&&target.ConnectionIdentity===listingContext.ConnectionIdentity){
  try{
   const hint=await refreshAfterUpload(allCreated&&reviewedSelection===selectionRevision);
   if(uploadGeneration===finishedGeneration)message((allCreated?'Folder upload completed. ':'Partial folder upload. Review the remaining uploads. ')+hint);
  }catch(e){if(uploadGeneration===finishedGeneration)message('Folder listing refresh failed: '+e.message)}
 }
 if(trackingError&&pendingBatchEnds.has(batchID)&&uploadGeneration===finishedGeneration)message(trackingError);
};
async function refreshAfterUpload(resetSelection){
 // Don't replace multiple loaded pages with the first page, or supersede
 // a Load more request. New keys can also push a newer selection off page one.
 if(listingState==='loading'||listingContext?.Appended||(next&&selectedKeys.size&&!resetSelection)){
  if(resetSelection)clearSelection();
  return 'Refresh to see uploaded items. Your current pages are still loaded.';
 }
 return await browse(false,{quiet:true,resetSelection,afterUpload:true})?'':'Refresh to see uploaded items.';
}
function cancelFolderScan(){
 if(!folderScan)return;
 const status=folderScan.status;
 folderScan=null;
 if($('message').textContent===status)message('Folder listing cancelled.');
}
async function downloadSelection(wholeBucket=false){
 if(!currentListing())throw Error('Refresh the bucket before downloading.');
 const target=listingContext,base=wholeBucket?'':target.Prefix;
 const chosen=wholeBucket?[{Key:'',Folder:true}]:selectedObjects();
 if(!chosen.length)throw Error('Select files or folders first');
 if(savingDownload||$('save-dialog').open)return;
 const generation=++saveGeneration,entries=[],locations=new Map();
 if(!wholeBucket)selectionRevision++;
 const scan={status:''};
 folderScan=scan;
 const valid=()=>folderScan===scan&&saveGeneration===generation&&currentListing(target)&&
  listingContext?.ConnectionIdentity===target.ConnectionIdentity&&
  !$('upload-dialog').open&&!document.querySelector?.('dialog[open]')&&
  (wholeBucket||(chosen.length===selectedKeys.size&&chosen.every(o=>selectedKeys.has(o.Key))));
 const connection={ProfileID:target.ProfileID,Bucket:target.Bucket,ConnectionIdentity:target.ConnectionIdentity};
 const tree=chosen.some(o=>o.Folder);
 function add(entry){
  const relative=entry.Key.slice(base.length);
  if(!entry.Key.startsWith(base)||!relative)throw Error('Folder listing changed. Refresh and try again.');
  // Never silently merge distinct remote keys on a case-insensitive disk.
  const parts=relative.split('/');
  if(entry.Folder)parts.pop();
  let path='';
  for(let i=0;i<parts.length;i++){
   path+=parts[i];
   const dir=i<parts.length-1||!!entry.Folder;
   const slot=path.toLowerCase(),known=locations.get(slot);
   if(known&&(!dir||known!==path+'/'))throw Error('Conflicting local paths for '+relative+'. Download the items separately.');
   locations.set(slot,path+(dir?'/':''));
   path+='/';
  }
  entries.push({...connection,Key:entry.Key,...(tree?{Relative:relative,Folder:!!entry.Folder}:{})});
 }
 try{
  for(const row of chosen){
   if(!row.Folder){add(row);continue}
   const seen=new Set();
   let token='';
   do{
    if(seen.has(token))throw Error('Repeated folder listing page. Refresh and try again.');
    seen.add(token);
    scan.status='Listing '+(row.Key||target.Bucket)+' for download · '+entries.length+' found · Esc to cancel';
    message(scan.status);
    const page=await api('download-list',{...connection,Prefix:row.Key,Token:token,...(wholeBucket?{WholeBucket:true}:{})});
    if(!valid())return;
    if(page.ConnectionIdentity!==target.ConnectionIdentity)throw Error('Connection changed. Refresh and try again.');
    for(const entry of page.Objects){
     if(!entry.Key.startsWith(row.Key))throw Error('Storage returned a key outside the selected folder.');
     add(entry);
    }
    token=page.Next;
   }while(token);
  }
  if(!valid())return;
 }catch(error){
  if(valid())throw error;
  return;
 }finally{
  if(folderScan===scan){
   if(!valid())cancelFolderScan();
   folderScan=null;
  }
 }
 if(!entries.length)throw Error(wholeBucket?'This bucket is empty.':'The folder is no longer present. Refresh and try again.');
 if(tree)message('Choose where to save the selected folders and files.');
 await saveDownload(entries,wholeBucket?target.Bucket:'');
}
$('download').onclick=action(downloadSelection);
let savingDownload=false,saveStop=false,saveTransfer=null,saveDirectory=null,saveGeneration=0,saveFolderRequest=0,saveFolderPending=false;
let windowsSave=false,saveDraft=null;
function setSaveMode(native,hint){
 windowsSave=native;
 $('save-navigation').hidden=$('save-folders').hidden=native;
 $('save-name').readOnly=$('save-path').readOnly=native;
 $('save-go').textContent=native?'Choose…':'Open folder';
 $('save-hint').textContent=hint||(native?'Review the destination before saving.':'Choose a destination folder on this computer.');
}
function releaseSave(draft){
 if(draft?.ID)api('desktop-save-release',{ID:draft.ID}).catch(()=>{});
}
function clearWindowsSave(){
 releaseSave(saveDraft);saveDraft=null;
 $('save-path').value='';describeDownload();
}
function showSaveError(){
 $('save-error').focus?.();
 $('save-error').scrollIntoView?.({block:'nearest'});
}
function updateSaveControls(){
 $('save-name').disabled=savingDownload;
 $('save-confirm').disabled=savingDownload||saveFolderPending||(windowsSave?!saveDraft:!$('save-path').value);
 $('save-cancel').disabled=savingDownload&&(saveStop||!saveTransfer||saveTransfer.length<=1);
 $('save-cancel').textContent=savingDownload&&saveTransfer?.length>1?(saveStop?'Stopping…':'Stop adding downloads'):'Cancel';
 if(!savingDownload)$('save-progress').textContent='';
 $('save-home').disabled=savingDownload;$('save-up').disabled=savingDownload||!saveDirectory;$('save-go').disabled=savingDownload||(windowsSave&&saveFolderPending);$('save-path').disabled=savingDownload;
 for(const folder of $('save-folders').children)folder.disabled=savingDownload||saveFolderPending;
}
function invalidateSaveFolder(){saveFolderRequest++;saveFolderPending=false;saveDirectory=null;$('save-folders').replaceChildren();updateSaveControls()}
function closeSaveDownload(){
 saveGeneration++;releaseSave(saveDraft);saveDraft=null;
 invalidateSaveFolder();saveTransfer=null;$('save-dialog').close();
}
async function loadSaveFolder(path=''){
 if(windowsSave||savingDownload||!$('save-dialog').open)return;
 const generation=saveGeneration,request=++saveFolderRequest,isCurrent=()=>generation===saveGeneration&&request===saveFolderRequest&&$('save-dialog').open;
 saveFolderPending=true;updateSaveControls();$('save-error').textContent='';
 try{
 const locations=await api('save-locations',{Path:path});if(!isCurrent())return;saveDirectory=locations;$('save-path').value=locations.Path;
 $('save-folders').replaceChildren(...locations.Folders.map(name=>button('▸ '+name,async()=>{if(generation!==saveGeneration||!$('save-dialog').open||saveDirectory!==locations||saveFolderPending||savingDownload)return;const separator=locations.Path.includes('\\')?'\\':'/';await loadSaveFolder(locations.Path.replace(/[\\/]$/,'')+separator+name)})));
 if(!locations.Folders.length)$('save-folders').textContent='No subfolders — you can save here.';
 }catch(e){if(isCurrent())$('save-error').textContent=e.message}
 finally{if(isCurrent()){saveFolderPending=false;updateSaveControls()}}
}
function describeDownload(){
 const tree=saveTransfer.some(t=>t.Relative),batch=tree||saveTransfer.length>1||!!saveDraft?.batch;
 $('save-name-label').hidden=batch;
 $('save-name').required=!batch;
 $('save-name').value=batch?'':saveDraft?.Name||saveTransfer[0].Key.split('/').pop();
 const names=saveTransfer.slice(0,8).map(t=>t.Relative||t.Key).join(', ')+(saveTransfer.length>8?' …':'');
 const files=saveTransfer.filter(t=>!t.Folder).length;
 $('save-summary').textContent=!batch?(windowsSave?'Download '+saveTransfer[0].Key:''):tree?
  (saveBucket?'All files in '+saveBucket+' · ':'')+'Keep folder structure · '+files+(files===1?' file':' files')+' · '+(saveTransfer.length-files)+(saveTransfer.length-files===1?' folder marker':' folder markers')+' · '+names:
  'Save '+files+(files===1?' file':' files')+' to the chosen folder · '+names;
}
let saveBucket='';
async function pickWindowsSave(){
 if(!windowsSave||savingDownload||saveFolderPending||!saveTransfer?.length||!$('save-dialog').open)return;
 const generation=saveGeneration,items=saveTransfer,first=items[0];
 const active=()=>generation===saveGeneration&&saveTransfer===items&&$('save-dialog').open;
 const request={ProfileID:first.ProfileID,ConnectionIdentity:first.ConnectionIdentity,Bucket:first.Bucket,
  Items:items.map(t=>({Key:t.Key,Relative:t.Relative||''}))};
 let focus='save-go';
 saveFolderPending=true;updateSaveControls();$('save-error').textContent='';
 try{
  // Keep the same request budget for very large, paginated listings.
  const large=typeof Blob!=='undefined'&&new Blob([JSON.stringify(request)]).size>1024*1024;
  const result=large?{Unavailable:true}:await api('desktop-save-pick',request);
  if(!active()){releaseSave(result);return}
  if(result.Cancelled){
   if(!saveDraft)closeSaveDownload();
   return;
  }
  if(result.Unavailable){
   const rename=saveDraft?.Name;
   setSaveMode(false,large?'Use Harbor’s chooser for this large selection.':'Windows picker unavailable. Choose a folder below.');
   clearWindowsSave();
   if(rename)$('save-name').value=rename;
   saveFolderPending=false;
   await loadSaveFolder();
   if(active()&&!saveFolderPending){
    if($('save-error').textContent)showSaveError();else $('save-path').focus?.();
   }
   return;
  }
  if(!result.ID||!result.Path)throw Error('Choose the destination again.');
  saveDraft={...result,batch:!result.Name,indices:new Map(items.map((t,i)=>[t,i]))};
  $('save-path').value=result.Path;describeDownload();
  focus='save-summary';
 }catch(error){
  if(active()){
   clearWindowsSave();
   $('save-error').textContent=error.message+' Choose the destination again.';
  }
 }finally{
  if(active()&&windowsSave){
   saveFolderPending=false;updateSaveControls();
   if($('save-error').textContent)showSaveError();else $(focus).focus?.();
  }
 }
}
async function saveDownload(t,allFrom=''){
 if(savingDownload)return;
 saveBucket=allFrom;
 setSaveMode(desktopShell);
 saveGeneration++;invalidateSaveFolder();saveTransfer=Array.isArray(t)?t:[t];
 $('save-path').value='';describeDownload();
 $('save-error').textContent='';$('save-dialog').showModal();
 if(windowsSave)await pickWindowsSave();else await loadSaveFolder();
}
$('save-home').onclick=()=>loadSaveFolder(saveDirectory?.Home||'');
$('save-up').onclick=()=>{if(saveDirectory)return loadSaveFolder(saveDirectory.Parent||'')};
$('save-go').onclick=()=>windowsSave?pickWindowsSave():loadSaveFolder($('save-path').value);
$('save-path').oninput=()=>{if(!savingDownload){invalidateSaveFolder();$('save-error').textContent=''}};
function stopAddingDownloads(){saveStop=true;updateSaveControls()}
$('save-cancel').onclick=()=>{if(savingDownload)stopAddingDownloads();else closeSaveDownload()};
$('save-dialog').oncancel=e=>{e.preventDefault();if(savingDownload)stopAddingDownloads();else closeSaveDownload()};
$('save-form').onsubmit=async e=>{
 e.preventDefault();if(savingDownload||saveFolderPending||!saveTransfer?.length||!$('save-dialog').open)return;
 if(windowsSave?!saveDraft:!$('save-path').value)return;
 const batch=saveTransfer.length>1||!!saveDraft?.batch,directory=$('save-path').value;
 const names=saveTransfer.map(t=>t.Relative||(batch?t.Key.split('/').pop():$('save-name').value));
 if(new Set(names).size!==names.length){$('save-error').textContent='Some selected files have the same filename. Download those separately to choose different names.';return}
 saveStop=false;savingDownload=true;updateSaveControls();$('save-error').textContent='';
 const remaining=[],errors=[];let queued=0,folders=0,skipped=0,batchID,trackingError='';
 try{
 if(desktopShell){
  try{batchID=await beginDesktopBatch('download',saveTransfer[0],saveTransfer.length)}
  catch(error){$('save-error').textContent=error.message;errors.push(error.message);return}
 }
 try{for(let i=0;i<saveTransfer.length;i++){
  if(saveStop){for(const item of saveTransfer.slice(i))remaining.push(item);break}
  if(batch)$('save-progress').textContent='Preparing '+(i+1)+' of '+saveTransfer.length;
  const t=saveTransfer[i];
  const request=windowsSave?{ID:saveDraft.ID,Index:saveDraft.indices.get(t)}:
   {ProfileID:t.ProfileID,Bucket:t.Bucket,Key:t.Key,ConnectionIdentity:t.ConnectionIdentity,Path:directory,Overwrite:false,
    ...(t.Relative?{Relative:t.Relative}:{Name:names[i]})};
  const route=windowsSave?'desktop-save-item':'download';
  try{
   const result=await api(route,request,undefined,batchID);
   if(result.NeedsOverwrite){
    if(saveStop||!await askQuestion('Replace the existing file?',result.Path,'Replace','Skip',batch?stopAddingDownloads:null)){if(!saveStop)skipped++;remaining.push(t);continue}
    await api(route,windowsSave?{...request,Confirmation:result.Confirmation}:{...request,Overwrite:true},undefined,batchID);
   }
   if(t.Folder)folders++;else queued++;
  }
  catch(e){remaining.push(t);errors.push(t.Key+': '+e.message)}
 }}finally{
  if(batchID)trackingError=await finishDesktopBatch(batchID,folders,errors.length,skipped,saveStop);
 }
 saveTransfer=remaining;saveBucket='';
 if(!remaining.length)closeSaveDownload();
 else{
  if(batch)describeDownload();
  if(saveStop)errors.unshift('Stopped adding downloads. Already queued transfers continue in Tasks.');
  $('save-error').textContent=errors.length?errors.join(' · '):'Existing files were skipped. Cancel or choose another destination.';
 }
 message(trackingError||queued+' download'+(queued===1?'':'s')+' queued'+(folders?' · '+folders+' folders prepared':'')+(errors.length?' · '+errors.join(' · '):''));await transfers();
 }finally{
  savingDownload=false;updateSaveControls();
  if($('save-dialog').open){
   if(windowsSave&&errors.length)showSaveError();
   else $(windowsSave?'save-go':$('save-name-label').hidden?'save-path':'save-name').focus?.();
  }
 }
};


const transferStates=new Map(),transferRows=new Map(),transferActivity=new Map();let pollingTransfers=false,transferOrder='',pollWarning='';
function initNotificationSettings(){
  const menu=$('tools-menu'),check=$('notify-batches'),status=$('notify-status'),retry=$('notify-retry');
  const unsaved='Windows notifications are off for this session. Could not save the change. Use Tools → Retry saving Off before restarting.';
  const unknown='Could not verify the change. Check the Windows notifications setting.';
  $('windows-alerts').hidden=false;
  let request=0,saving=false,timer;
  async function notifications(change){
    if(saving)return;
    const revision=++request;
    clearTimeout(timer);
    if(change){
      saving=true;
      check.setAttribute('aria-disabled','true');
      retry.setAttribute('aria-disabled','true');
      status.textContent='Saving…';
    }
    try{
      const state=await api('desktop-notifications',change||{});
      if(revision!==request)return;
      check.checked=state.Enabled;
      check.disabled=false;
      if(state.Unsaved){
        if(change||retry.hidden)message(unsaved);
        retry.hidden=false;
      }else{
        if(document.activeElement===retry)check.focus();
        retry.hidden=true;
        if([unsaved,unknown].includes($('message').textContent))message('');
      }
      if(status.textContent!==state.Message)status.textContent=state.Message;
      if(menu.open&&state.Enabled)timer=setTimeout(()=>{if(menu.open)notifications()},1500);
    }catch{
      if(revision!==request)return;
      // The response may have been lost after saving. Re-read before
      // presenting a checked box as the current preference.
      check.disabled=true;
      status.textContent='Could not verify notifications. Reopen Tools to retry. Tasks is still available.';
      if(change){
        message(unknown);
        timer=setTimeout(()=>notifications(),500);
      }
    }finally{
      if(change){
        saving=false;
        check.removeAttribute('aria-disabled');
        retry.removeAttribute('aria-disabled');
      }
    }
  }
  check.onclick=e=>{if(saving)e.preventDefault()};
  check.onchange=()=>notifications({Enabled:check.checked});
  retry.onclick=()=>notifications({Enabled:false});
  menu.addEventListener('toggle',()=>{if(menu.open)notifications();else clearTimeout(timer)});
}

let transferPoll=0;
function canRevealDownload(t){
 return desktopShell&&t?.CanReveal===true&&t.Direction==='download'&&t.Status==='completed'&&!t.OpenCopy&&!!t.SavedPath&&!t.SaveError;
}
async function revealDownload(id){
 const entry=transferRows.get(id);
 if(!entry?.reveal||entry.revealing)return;
 entry.revealing=true;
 try{
  await api('desktop-reveal',{ID:id});
  message('Requested selection in Windows Explorer.');
 }finally{entry.revealing=false}
}
async function transfers(fromNotification=false){
 // Notification navigation needs state sampled after the click. An older
 // in-flight poll must not overwrite those rows or steal back the filter.
 if(pollingTransfers&&!fromNotification)return;
 const revision=++transferPoll;
 pollingTransfers=true;
 try{
  const list=await api('transfers');
  if(revision!==transferPoll)return;
  for(const [id,end] of pendingBatchEnds){
   try{await api('desktop-batch',end);pendingBatchEnds.delete(id)}catch{break}
  }
  if(revision!==transferPoll)return;
  if(!pendingBatchEnds.size&&$('message').textContent===batchTrackingWarning)message('');
  const focused=document.activeElement?.closest?.('.transfer-row')?document.activeElement:null;
  if(pollWarning&&$('message').textContent===pollWarning)message('');
  pollWarning='';
  if(transferRows.size===0)$('transfers').replaceChildren();
  const present=new Set(list.map(t=>t.ID));
  for(const [id,entry] of transferRows){if(!present.has(id)){entry.row.remove();transferRows.delete(id)}}
  let newProblem=null,newWork=null;
  for(const t of list){
   const previousActivity=transferActivity.get(t.ID),active=['running','queued'].includes(t.Status);
   const newAttention=(t.Status==='failed'&&(previousActivity?.Status!=='failed'||previousActivity?.Error!==t.Error))||(t.SaveError&&previousActivity?.SaveError!==t.SaveError)||(t.CleanupError&&previousActivity?.CleanupError!==t.CleanupError);
   if(newAttention)newProblem=t;
   else if(!previousActivity&&active)newWork=t;
   transferActivity.set(t.ID,{Status:t.Status,Error:t.Error,SaveError:t.SaveError,CleanupError:t.CleanupError});
   let entry=transferRows.get(t.ID);
   if(!entry){
    const row=document.createElement('div'),label=document.createElement('div'),controls=document.createElement('div'),notice=document.createElement('div'),timestamp=document.createElement('time');
    row.className='transfer-row';label.className='transfer-label';controls.className='transfer-controls';notice.setAttribute('role','status');timestamp.className='transfer-time';
    const parts={};for(const [key,tag] of [['name','strong'],['status','span'],['context','span'],['progress','progress'],['metrics','span'],['error','span'],['size','span'],['percent','span'],['speed','span']]){parts[key]=document.createElement(tag);parts[key].className='transfer-'+key;label.append(parts[key])}
    row.append(label);row.append(controls);row.append(notice);row.append(timestamp);entry={row,label,controls,notice,timestamp,...parts,statusValue:null};transferRows.set(t.ID,entry);$('transfers').append(row);
   }
   const direction=t.Direction==='upload'?'Upload':'Download',owner=connectionProfiles.find(p=>p.ID===t.ProfileID),total=Math.max(0,Number(t.Total)||0),done=Math.max(0,Math.min(Number(t.Done)||0,total||Number(t.Done)||0));
   entry.row.dataset.status=t.Status;
   entry.name.textContent=t.Key.split('/').pop()||t.Key;entry.name.title=t.Key;
   const awaiting=t.Status==='running'&&total>0&&done>=total;
   const labels={running:'In progress',queued:'Queued',stopping:'Stopping…',stopped:'Stopped',cancelling:'Cancelling…',completed:'Completed',failed:'Failed',cancelled:'Cancelled'};
   entry.status.textContent=awaiting?'Awaiting confirmation':labels[t.Status]||t.Status;
   entry.context.textContent=direction+' · '+(owner?connectionName(owner)+' · ':'')+t.Bucket+'/'+t.Key;
   entry.progress.max=total||1;entry.progress.setAttribute('aria-label',direction+' '+t.Key);
   // Unknown totals stay indeterminate; retries can reset byte counts.
   if(total||t.Status==='completed')entry.progress.value=total?done:1;
   else if(entry.progress.removeAttribute)entry.progress.removeAttribute('value');
   entry.progress.hidden=t.Status==='completed'||(t.Status==='stopped'&&!total);
   entry.metrics.textContent=awaiting?(t.Direction==='upload'?formatBytes(done)+(t.Acknowledged?' acknowledged · awaiting storage confirmation':' read · awaiting storage confirmation'):formatBytes(done)+' received · awaiting completion'):total?formatBytes(done)+' of '+formatBytes(total)+' · '+Math.floor(done/total*100)+'%':formatBytes(done)+' transferred';
   entry.progress.setAttribute('aria-valuetext',awaiting?(t.Direction==='upload'?formatBytes(done)+(t.Acknowledged?' acknowledged by storage; upload still in progress':' source bytes read; upload still in progress'):formatBytes(done)+' received; download still in progress'):entry.metrics.textContent);
   entry.error.textContent=t.Error||'';entry.error.hidden=!t.Error;
   entry.timestamp.textContent=t.CreatedAt&&!t.CreatedAt.startsWith('0001-')?'Queued '+new Date(t.CreatedAt).toLocaleString():'';
   const saved=t.SavedPath?(t.OpenCopy?'Temporary copy at ':'Saved to ')+t.SavedPath+(t.SavedAt&&!t.SavedAt.startsWith('0001-')?' · '+new Date(t.SavedAt).toLocaleString():''):'';
   const resumeAction=t.Status==='stopped'?'Start':['failed','cancelled'].includes(t.Status)?'Retry':'';
   const resumeTip=resumeAction?(t.Resumable?resumeAction+' resumes verified completed parts.':resumeAction+' restarts this transfer from the beginning.'):'';
   const noticeText=[saved,t.SaveError?'Save failed: '+t.SaveError:'',t.CleanupError||'',resumeTip,Number(t.ResumedBytes)>0?'Reused '+formatBytes(t.ResumedBytes)+' of verified progress':''].filter(Boolean).join(' — ');
   const reveal=canRevealDownload(t);
   if(entry.noticeText!==noticeText||entry.reveal!==reveal){
    entry.noticeText=noticeText;entry.reveal=reveal;
    entry.notice.textContent=noticeText;
    if(reveal){
     const show=button('Show in Explorer',()=>revealDownload(t.ID));
     show.setAttribute('aria-label','Show in Explorer · '+t.SavedPath);
     entry.notice.append(show);
    }
   }
   entry.notice.className='transfer-notice'+(t.SaveError||t.CleanupError?' transfer-save-error':'');
   entry.notice.hidden=!noticeText;
   if(entry.statusValue!==t.Status){
    entry.controls.replaceChildren();
    if(['running','queued','stopping'].includes(t.Status)){const cancel=button('Cancel',()=>api('cancel',{ID:t.ID}));cancel.setAttribute('aria-label','Cancel '+direction.toLowerCase()+' of '+t.Key);entry.controls.append(cancel)}
    if(t.Status==='stopped'){
     const start=button('Start',async()=>{
      const result=await api('transfer-control',{Mode:'start',IDs:[t.ID]});
      await transfers();
      if(result.Errors?.length)message('Start failed: '+result.Errors.join(' · '));
     });
     start.setAttribute('aria-label','Start '+direction.toLowerCase()+' of '+t.Key);entry.controls.append(start);
    }
    if(t.Status==='failed'||t.Status==='cancelled'){const retry=button('Retry',()=>api('retry',{ID:t.ID}));retry.setAttribute('aria-label','Retry '+direction.toLowerCase()+' of '+t.Key);entry.controls.append(retry)}
    entry.statusValue=t.Status;
   }
  }
  // The API returns insertion order. Prefer the latest new problem, then
  // the latest new task, without stealing scroll position on ordinary polls.
  const revealTransfers=newProblem||newWork;
  if(!fromNotification&&revealTransfers&&$('transfer-panel'))$('transfer-panel').open=true;
  // Keep recovery and live work above history, moving existing nodes only when order changes.
  const needsAttention=t=>t.Status==='failed'||t.SaveError||t.CleanupError;
  const isActive=t=>['running','queued','stopping','cancelling'].includes(t.Status);
  const rank=t=>needsAttention(t)?0:isActive(t)?1:['stopped','cancelled'].includes(t.Status)?2:3;
  const ordered=list.slice().sort((a,b)=>rank(a)-rank(b)),order=JSON.stringify(ordered.map(t=>t.ID));
  if(order!==transferOrder){
   for(const t of ordered)$('transfers').append(transferRows.get(t.ID).row);
   focused?.focus?.({preventScroll:true});transferOrder=order;
  }
  const summary=$('transfer-summary'),active=list.filter(isActive).length,attention=list.filter(needsAttention).length;
  const stopped=list.filter(t=>t.Status==='stopped').length,cancelled=list.filter(t=>t.Status==='cancelled').length;
  if(summary)summary.textContent=list.length?[active+' active',...(stopped?[stopped+' stopped']:[]),attention+' need attention',...(cancelled?[cancelled+' cancelled']:[]),list.filter(t=>t.Status==='completed').length+' completed'].join(' · '):'No transfers yet';
  if(!list.length)$('transfers').textContent='Upload or download a file to see progress here.';
  workspaceUI?.updateTasks(list,fromNotification?null:revealTransfers,focused);
  const changed=list.filter(t=>['completed','failed','cancelled'].includes(t.Status)&&transferStates.get(t.ID)!==t.Status);
  for(const t of list)transferStates.set(t.ID,t.Status);
  let refreshError='';
  const finished=changed.filter(t=>t.Status==='completed'&&t.Direction==='upload'&&t.ProfileID===profile&&t.Bucket===bucket&&t.Key.startsWith(prefix)&&(!t.ConnectionIdentity||t.ConnectionIdentity===listingContext?.ConnectionIdentity));
  // Refresh the rows on late completion, but never clear a newer selection.
  const resetSelection=finished.some(t=>uploadSelections.get(t.ID)===selectionRevision);
  for(const t of changed)uploadSelections.delete(t.ID);
  if(finished.length){
   try{refreshError=await refreshAfterUpload(resetSelection)}catch(e){refreshError='Listing refresh failed: '+e.message}
  }
  if(revision===transferPoll&&changed.length){
   const summaries=changed.map(t=>{const verb=t.Direction==='upload'?'Upload':'Download';return verb+' '+(t.Status==='completed'?(t.Direction==='download'?'saved':'completed'):t.Status)+': '+t.Key+(t.Status==='failed'?' — '+(t.Error||'Unknown error'):'')});
   if(refreshError)summaries.push(refreshError);
   message(summaries.join(' · '));
  }
 }catch(e){
  if(revision!==transferPoll)return;
  workspaceUI?.clearRates();
  pollWarning='Unable to update transfer status: '+e.message;
  message(pollWarning);
 }finally{if(revision===transferPoll)pollingTransfers=false}
}
setInterval(transfers,1000);


function selectedObjects(){return currentListing()?objects.filter(o=>selectedKeys.has(o.Key)):[]}
function selectedFiles(){return selectedObjects().filter(o=>!o.Folder)}
function selectionSummaryText(entries){
 const files=entries.filter(o=>!o.Folder), folders=entries.length-files.length;
 const counts=[];
 if(files.length)counts.push(files.length+' file'+(files.length===1?'':'s'));
 if(folders)counts.push(folders+' folder'+(folders===1?'':'s'));
 return counts.length?counts.join(' and ')+' selected':'No file selected';
}
// Preserve the exact key for copy/paste and for all operations. Mark the
// boundaries of unusual keys so whitespace cannot disappear in review.
function renderKey(element,key){
 element.textContent=key;
 if(/^\s|\s$|\s{2}|[^\S ]/u.test(key)){
  element.classList.add('spaced-key');
  element.title='Exact key (quoted): '+JSON.stringify(key);
 }
}
let selectionInspector=null,selectionSummary=null,selectionMetadata=null;
function updateSelection(){
 const entries=selectedObjects(),files=entries.filter(o=>!o.Folder);
 selected=entries.length===1?entries[0]:null;
 $('selection-count').textContent=selectionSummaryText(entries);
 $('download').disabled=!entries.length;
 $('delete').disabled=deleting||!entries.length||(entries.length>1&&entries.length!==files.length);
 if(selected){
  if(!selectionInspector){selectionInspector=document.createElement('details');selectionInspector.open=true;selectionInspector.className='selection-inspector';selectionSummary=document.createElement('summary');selectionSummary.className='selection-summary';selectionMetadata=document.createElement('dl');selectionMetadata.className='selection-metadata';selectionInspector.append(selectionSummary);selectionInspector.append(selectionMetadata)}
  selectionSummary.textContent='Selected: '+selected.Key+' · '+(selected.Folder?'Folder':selected.Size<1024?selected.Size+' bytes':formatBytes(selected.Size));selectionSummary.title=selected.Key;
  const metadata=[['Object key',selected.Key],['Bucket',listingContext.Bucket]];
  if(!selected.Folder)metadata.push(['Size',selected.Size.toLocaleString()+' bytes'],['ETag',selected.ETag||'Not provided'],['Storage class',selected.StorageClass||'—']);
  if(selected.Modified)metadata.push(['Last modified',new Date(selected.Modified).toLocaleString()]);
  selectionMetadata.replaceChildren();
  for(const [label,value] of metadata){
   const term=document.createElement('dt'),description=document.createElement('dd');
   term.textContent=label;
   if(label==='Object key')renderKey(description,value);
   else description.textContent=value;
   selectionMetadata.append(term);selectionMetadata.append(description);
  }
  if($('details').children[0]!==selectionInspector)$('details').replaceChildren(selectionInspector);
 }else $('details').textContent=entries.length?selectionSummaryText(entries)+(files.length?' · '+files.reduce((n,o)=>n+o.Size,0).toLocaleString()+' bytes':''):'Select an object to inspect its details.';
 const cursor=objects.findIndex(o=>o.Key===activeKey);
 for(let i=0;i<$('objects').children.length;i++){
  const row=$('objects').children[i],chosen=!!objects[i]&&selectedKeys.has(objects[i].Key);
  if(row.children[0]?.children[0]?.type==='checkbox')row.children[0].children[0].checked=chosen;
  row.classList[chosen?'add':'remove']('selected');
  row.setAttribute('aria-selected',String(chosen));
  row.tabIndex=i===Math.max(0,cursor)?0:-1;
 }
 const count=currentListing()?objects.length:0;
 $('select-all').checked=count>0&&entries.length===count;
 $('select-all').indeterminate=entries.length>0&&entries.length<count;
 $('select-all').disabled=!count;
 workspaceUI?.update();
 workspaceUI?.inspectSelection?.();
}
function clearSelection(){selectionRevision++;selectedKeys.clear();updateSelection()}
function selectLoaded(invert=false){
 if(!currentListing())return;
 selectionRevision++;
 selectedKeys=new Set(objects.filter(o=>!invert||!selectedKeys.has(o.Key)).map(o=>o.Key));
 updateSelection();
}
$('select-all').onclick=()=>{if(objects.length&&selectedObjects().length===objects.length)clearSelection();else selectLoaded()};
clearSelection();
let bucketTarget=null,bucketCreating=false;
function validBucketName(name){return /^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/.test(name)&&!name.includes('..')&&!/^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/.test(name)&&!['xn--','sthree-','amzn-s3-demo-'].some(v=>name.startsWith(v))&&!['-s3alias','--ol-s3','.mrap','--x-s3','--table-s3','-an'].some(v=>name.endsWith(v))}
function updateBucketForm(){
 $('bucket-confirm').disabled=bucketCreating||!bucketTarget||!validBucketName($('bucket-name').value);
 $('bucket-cancel').disabled=bucketCreating;$('bucket-name').disabled=bucketCreating;
 $('bucket-confirm').textContent=bucketCreating?'Creating…':'Create bucket';$('bucket-dialog').setAttribute('aria-busy',String(bucketCreating));
}
$('new-bucket').onclick=()=>{
 if(!profile||bucketCreating)return;const owner=connectionProfiles.find(p=>p.ID===profile);if(!owner)return;
 bucketTarget={ProfileID:profile,Connection:connectionRequest};$('bucket-context').textContent=connectionName(owner)+' · '+owner.Region+' · '+(owner.Endpoint||'Amazon S3');
 $('bucket-name').value='';$('bucket-error').textContent='';updateBucketForm();$('bucket-dialog').showModal();$('bucket-name').focus?.();
};
$('bucket-name').oninput=updateBucketForm;
$('bucket-cancel').onclick=()=>{if(!bucketCreating){bucketTarget=null;$('bucket-dialog').close()}};
$('bucket-dialog').oncancel=e=>{if(bucketCreating)e.preventDefault();else bucketTarget=null};
$('bucket-form').onsubmit=async e=>{
 e.preventDefault();if(bucketCreating||!bucketTarget||!validBucketName($('bucket-name').value))return;
 const target={...bucketTarget},name=$('bucket-name').value;bucketCreating=true;$('bucket-error').textContent='';updateBucketForm();
 try{
  await api('create-bucket',{ProfileID:target.ProfileID,Bucket:name});bucketTarget=null;$('bucket-dialog').close();
  if(profile===target.ProfileID&&connectionRequest===target.Connection){
   message('Created bucket: '+name);
   try{await refreshBuckets({announce:false,openCreated:name})}
   catch(error){message('Created bucket: '+name+' · Created successfully, but listing refresh failed: '+error.message)}
  }
 }catch(error){$('bucket-error').textContent=error.message}
 finally{bucketCreating=false;updateBucketForm()}
};

let folderTarget=null,creatingFolder=false;
function updateFolderForm(){
 const name=$('folder-name').value.trim();
 const invalid=name==='.'||name==='..'||/[\/\\\r\n\t]/.test(name);
 $('folder-error').textContent=invalid?'Enter a folder name without slashes or control characters.':'';
 $('folder-create').disabled=creatingFolder||!name||invalid;
 $('folder-cancel').disabled=$('folder-name').disabled=creatingFolder;
 $('folder-create').textContent=creatingFolder?'Creating…':'Create folder';
}
$('new-folder').onclick=action(async()=>{
 if(!currentListing())throw Error('Refresh the bucket before creating a folder');
 if(creatingFolder||$('folder-dialog').open)return;
 folderTarget=listingContext;
 $('folder-name').value='';$('folder-error').textContent='';
 $('folder-context').textContent='Create in s3://'+bucket+'/'+prefix;
 updateFolderForm();$('folder-dialog').showModal();$('folder-name').focus?.();
});
$('folder-name').oninput=updateFolderForm;
$('folder-cancel').onclick=()=>{if(!creatingFolder){folderTarget=null;$('folder-dialog').close()}};
$('folder-dialog').oncancel=e=>{if(creatingFolder)e.preventDefault();else folderTarget=null};
$('folder-form').onsubmit=async e=>{
 e.preventDefault();updateFolderForm();
 if(!folderTarget||$('folder-create').disabled)return;
 const target=folderTarget;
 creatingFolder=true;updateFolderForm();
 try{
  const created=await api('create-folder',{ProfileID:target.ProfileID,Bucket:target.Bucket,Prefix:target.Prefix,
   ConnectionIdentity:target.ConnectionIdentity,Key:$('folder-name').value.trim()});
  folderTarget=null;$('folder-dialog').close();
  if(currentListing(target)&&listingContext?.ConnectionIdentity===target.ConnectionIdentity)await browse();
  message('Created folder: '+created);
 }catch(error){
  if(folderTarget)$('folder-error').textContent=error.message;
  else message('Folder created. Refresh failed: '+error.message);
 }finally{
  const error=$('folder-error').textContent;
  creatingFolder=false;updateFolderForm();
  if(error)$('folder-error').textContent=error;
 }
};

let deleteState=null,deleteRequest=0,deleteExecuting=false;
function deletionCount(value,noun){return value+' '+noun+(value===1?'':'s')}
function updateDeleteConfirmation(){
 const expected=deleteState?.confirmation||'';
 $('delete-confirm').disabled=!deleteState?.ready||deleteExecuting||(expected&&$('delete-confirmation').value!==expected);
 $('delete-confirmation').disabled=deleteExecuting;$('delete-cancel').disabled=deleteExecuting;$('delete-review').disabled=deleteExecuting;
 $('delete-dialog').setAttribute('aria-busy',String(deleteExecuting));
}
function closeDeleteDialog(){if(deleteExecuting)return;deleteRequest++;deleteState=null;$('delete-dialog').close()}
function renderDeleteRows(items){
 $('delete-status-column').hidden=!items.some(item=>item.status);
 $('delete-rows').replaceChildren();
 for(const item of items){
  const row=document.createElement('tr'),key=document.createElement('td');
  renderKey(key,item.key);row.append(key);
  for(const value of [item.type,item.size]){
   const cell=document.createElement('td');cell.textContent=value;row.append(cell);
  }
  if(item.status){const cell=document.createElement('td');cell.textContent=item.status;row.append(cell)}
  $('delete-rows').append(row);
 }
}
function deletePrompt(state){
 $('delete-confirm-prompt').textContent='To confirm deletion, type “'+state.confirmation+'” in the text input field.';
 $('delete-confirmation').placeholder=state.confirmation;
}
function showDeleteResults(state,summary,errors='',remaining=false){
 state.ready=false;$('delete-title').textContent=state.kind==='bucket'?'Delete bucket: status':'Delete objects: status';
 $('delete-description').textContent=remaining?'Some items could not be deleted. Review the remaining items and confirm again to retry.':'Deletion finished. Review the results below before closing.';
 $('delete-items-title').textContent='Deletion details';$('delete-summary').textContent=summary;$('delete-error').textContent=errors;
 $('delete-warning').hidden=false;$('delete-warning').className='delete-warning '+(remaining?'':'delete-result-success');$('delete-warning-title').textContent=remaining?'Deletion incomplete':'Deletion completed';$('delete-confirm-section').hidden=true;$('delete-confirm').hidden=true;
 $('delete-cancel').textContent='Close';$('delete-review').hidden=!remaining;$('delete-confirmation').value='';
}
function prepareDeleteDialog(state){
 deleteRequest++;deleteState=state;$('delete-title').textContent=state.kind==='bucket'?'Delete bucket':'Delete objects';
 $('delete-context').textContent=state.connection+' / '+state.target.Bucket+(state.kind==='folder'?'/'+state.target.Prefix:'');
 $('delete-description').textContent=state.kind==='files'?'Deleting these objects cannot be undone in Harbor. In versioned buckets, S3 may create delete markers and retain previous versions. Bucket retention rules apply.':state.kind==='folder'?'This action permanently deletes the specified folder and all reviewed objects, versions, delete markers and unfinished uploads under its exact prefix. This action cannot be undone.':'This action permanently empties and deletes the specified bucket, including all reviewed versions, delete markers and unfinished uploads. This action cannot be undone. The bucket name may become available to others.';
 $('delete-targets').textContent='s3://'+state.target.Bucket+'/'+(state.target.Prefix||'');
 renderDeleteRows(state.kind==='files'?state.files.map(o=>({key:o.Key,type:'Object',size:formatBytes(o.Size)})):[]);
 $('delete-items-title').textContent=state.kind==='bucket'?'Specified bucket':'Specified objects';
 $('delete-question').textContent=state.kind==='bucket'?'Delete bucket?':'Delete objects?';
 $('delete-confirm').textContent=state.kind==='bucket'?'Delete bucket':'Delete objects';
 $('delete-summary').textContent=state.kind==='files'?deletionCount(state.files.length,'selected object'):'Preparing a deletion preview…';
 $('delete-error').textContent='';$('delete-review').hidden=true;$('delete-confirmation').value='';$('delete-confirm-label').hidden=false;
 $('delete-warning').hidden=false;$('delete-warning').className='delete-warning';$('delete-warning-title').textContent='Review before deleting';$('delete-confirm-section').hidden=false;$('delete-confirm').hidden=false;$('delete-cancel').textContent='Cancel';
 deletePrompt(state);$('delete-confirmation').required=true;updateDeleteConfirmation();
 if(!$('delete-dialog').open)$('delete-dialog').showModal();$('delete-cancel').focus?.();
}
$('delete-confirmation').oninput=updateDeleteConfirmation;$('delete-cancel').onclick=closeDeleteDialog;
$('delete-dialog').oncancel=e=>{if(deleteExecuting)e.preventDefault();else{deleteRequest++;deleteState=null}};
$('delete').onclick=action(async()=>{
 if(deleting||deleteExecuting)return;
 const chosen=selectedObjects();
 if(chosen.length===1&&chosen[0].Folder)return previewDelete('folder',profile,bucket,chosen[0].Key,listingContext.ConnectionIdentity);
 if(chosen.some(o=>o.Folder))throw Error('Review one folder at a time before deleting.');
 const files=selectedFiles();if(!files.length)throw Error('Select files first');
 const target=listingContext;prepareDeleteDialog({kind:'files',target,files:files.map(o=>Object.freeze({...o})),connection:connectionName(connectionProfiles.find(p=>p.ID===target.ProfileID))||'Selected connection',confirmation:'delete',ready:true});
});
async function previewDelete(kind,owner,name,folder,identity){
 if(deleteExecuting)return;
 if(!identity)throw Error('Refresh the connection before reviewing deletion');
 const target=Object.freeze({ProfileID:owner,Bucket:name,Prefix:folder,Kind:kind,ConnectionIdentity:identity});
 const state={kind,target,connection:connectionName(connectionProfiles.find(p=>p.ID===owner))||'Selected connection',confirmation:kind==='folder'?'permanently delete':name,ready:false};
 prepareDeleteDialog(state);const request=deleteRequest;
 try{
  const plan=await api('preview-delete',target);if(request!==deleteRequest||deleteState!==state)return;
  state.plan=plan;state.ready=true;
  $('delete-summary').textContent=[deletionCount(plan.Objects,'object'),deletionCount(plan.Versions,'version'),deletionCount(plan.DeleteMarkers,'delete marker'),deletionCount(plan.MultipartUploads,'unfinished upload'),formatBytes(plan.TotalBytes)].join(' · ');
  $('delete-targets').textContent='s3://'+target.Bucket+'/'+target.Prefix+' · Preview sample (up to 8 keys; counts cover the entire scope).';
  renderDeleteRows((plan.Keys||[]).map(key=>({key,type:key.endsWith('/')?'Folder':'Object / version',size:'—'})));deletePrompt(state);updateDeleteConfirmation();
 }catch(e){if(request!==deleteRequest||deleteState!==state)return;$('delete-error').textContent=e.message;$('delete-summary').textContent='Nothing has been deleted.';$('delete-review').hidden=false;updateDeleteConfirmation()}
}
$('delete-review').onclick=action(async()=>{const state=deleteState;if(!state)return;if(state.kind==='files'){if(state.files.length)prepareDeleteDialog({...state,ready:true})}else await previewDelete(state.kind,state.target.ProfileID,state.target.Bucket,state.target.Prefix,state.target.ConnectionIdentity)});
async function deleteSelectedFiles(state){
 const failed=[];let deleted=0,refreshWarning='';
 for(const o of state.files){$('delete-summary').textContent='Deleting objects… '+(deleted+failed.length)+' of '+state.files.length+' processed';try{await api('delete-file',{ProfileID:state.target.ProfileID,Bucket:state.target.Bucket,Key:o.Key,ETag:o.ETag,ConnectionIdentity:state.target.ConnectionIdentity});deleted++}catch(e){failed.push({key:o.Key,error:e.message})}}
 if(currentListing(state.target)&&listingContext?.ConnectionIdentity===state.target.ConnectionIdentity){
  selectedKeys=new Set(failed.map(f=>f.key));updateSelection();
  try{await browse()}catch(e){refreshWarning='Listing refresh failed: '+e.message}
  if(currentListing(state.target)&&listingContext?.ConnectionIdentity===state.target.ConnectionIdentity){selectedKeys=new Set(failed.map(f=>f.key));updateSelection()}
 }
 const summary='Deleted '+deleted+' file'+(deleted===1?'':'s')+(failed.length?' · Failed: '+failed.map(f=>f.key+': '+f.error).join(' · '):'')+(refreshWarning?' · '+refreshWarning:'');
 renderDeleteRows(state.files.map(o=>({key:o.Key,type:'Object',size:formatBytes(o.Size),status:failed.some(f=>f.key===o.Key)?'Failed':'Deleted'})));state.files=state.files.filter(o=>failed.some(f=>f.key===o.Key));showDeleteResults(state,summary,failed.map(f=>f.key+': '+f.error).join('\n'),failed.length>0);message(summary);
}
async function refreshDeletedScope(state,result){
 if(profile!==state.target.ProfileID)return '';
 try{
  if(state.kind==='bucket'){
   if(result.BucketDeleted&&bucket===state.target.Bucket)clearBucket();
   await refreshBuckets({announce:false});
  }else if(bucket===state.target.Bucket)await browse(false,{quiet:true});
 }catch(e){return 'Listing refresh failed: '+e.message}
 return '';
}
$('delete-form').onsubmit=async e=>{
 e.preventDefault();const state=deleteState;if(!state?.ready||deleteExecuting||(state.confirmation&&$('delete-confirmation').value!==state.confirmation))return;
 deleteExecuting=true;deleting=true;state.ready=false;updateDeleteConfirmation();updateSelection();$('delete-error').textContent='';$('delete-summary').textContent='Deletion in progress… Keep Harbor open until the operation finishes.';
 try{
  if(state.kind==='files')await deleteSelectedFiles(state);
  else{
   const result=await api('execute-delete',{PlanID:state.plan.PlanID,Confirmation:state.plan.Confirmation});
   const warning=await refreshDeletedScope(state,result),failures=(result.Failures||[]).map(f=>f.Key+': '+f.Error);
   const summary='Deleted '+result.Deleted+(result.Deleted===1?' object or version':' objects or versions')+' · Aborted '+deletionCount(result.Aborted,'unfinished upload')+(result.BucketDeleted?' · Bucket deleted':'')+(warning?' · '+warning:'');
   message(summary+(failures.length?' · Some items could not be deleted':'')+(result.Remaining?' · '+result.Remaining:''));
   if(!result.Completed&&!failures.length)$('message').className='status-warning';
   showDeleteResults(state,summary,[...failures,result.Completed?'':result.Remaining||'Review a fresh preview before deleting any remaining items.'].filter(Boolean).join('\n'),!result.Completed);
  }
 }catch(error){showDeleteResults(state,'Deletion result could not be confirmed.','Some items may already have been deleted. '+error.message+' Review remaining to prepare a fresh confirmation.',true)}
 finally{deleteExecuting=false;deleting=false;updateDeleteConfirmation();updateSelection();if(!state.ready)$('delete-cancel').focus?.()}
};

function renderBreadcrumbs(){
 const container=$('location');container.replaceChildren();
 if(!bucket){container.textContent='Choose a bucket';return}
 const owner={ProfileID:profile,Bucket:bucket,Connection:connectionRequest},crumbs=[{label:bucket,path:''}];let path='';
 for(const segment of prefix.match(/[^/]*\/|[^/]+$/g)||[]){path+=segment;crumbs.push({label:segment.endsWith('/')?segment.slice(0,-1)||'(empty)':segment,path})}
 crumbs.forEach((crumb,index)=>{
  if(index){const separator=document.createElement('span');separator.textContent='›';separator.className='breadcrumb-separator';separator.setAttribute('aria-hidden','true');container.append(separator)}
  const link=button(crumb.label,async()=>{if(profile!==owner.ProfileID||bucket!==owner.Bucket||connectionRequest!==owner.Connection)return;prefix=crumb.path;await browse()});link.className='breadcrumb';link.title=crumb.path?bucket+'/'+crumb.path:'Bucket root: '+bucket;
  if(index===crumbs.length-1){link.setAttribute('aria-current','location');link.classList.add('current')}
  container.append(link);
 });
 workspaceUI?.revealLocation({navigation:true});
}

function focusObject(index){
 const row=$('objects').children[index];
 row?.focus?.({preventScroll:true});
 row?.scrollIntoView?.({block:'nearest'});
}
function chooseObject(index,{ctrlKey=false,metaKey=false,shiftKey=false}={},focus=true){
 if(!currentListing()||!objects[index])return;
 selectionRevision++;
 const key=objects[index].Key,toggle=ctrlKey||metaKey;
 if(shiftKey){
  let start=objects.findIndex(o=>o.Key===rangeAnchor);
  if(start<0){start=Math.max(0,objects.findIndex(o=>o.Key===activeKey));rangeAnchor=objects[start].Key}
  if(!toggle)selectedKeys.clear();
  for(let i=Math.min(start,index);i<=Math.max(start,index);i++)selectedKeys.add(objects[i].Key);
 }else{
  rangeAnchor=key;
  if(!toggle)selectedKeys.clear();
  if(toggle&&selectedKeys.has(key))selectedKeys.delete(key);else selectedKeys.add(key);
 }
 activeKey=key;
 updateSelection();
 if(focus)focusObject(index);
}
async function goUp(){
 if(!prefix)return;
 const child=prefix;
 prefix=prefix.replace(/[^/]*\/$/,'');
 if(!await browse())return;
 const index=objects.findIndex(o=>o.Folder&&o.Key===child);
 if(index!==-1)chooseObject(index);
}
const openingObjects=new Set();
async function openObject(o){
 if(!currentListing()||!objects.includes(o))return;
 if(o.Folder){
  prefix=o.Key;
  if(await browse())$('parent-folder').children[0]?.focus?.();
 }else{
  const target=listingContext;
  const request={ProfileID:target.ProfileID,Bucket:target.Bucket,Key:o.Key,ETag:o.ETag||'',ConnectionIdentity:target.ConnectionIdentity};
  const pending=JSON.stringify(request);
  if(openingObjects.has(pending))return;
  chooseObject(objects.indexOf(o));
  openingObjects.add(pending);
  message('Opening '+o.Key+'…');
  let result,opened=false;
  try{
   await api('open',request);
   result='Opened a temporary copy of '+o.Key+'. Changes stay on this computer.';
   opened=true;
  }catch(error){
   result='Open failed for '+o.Key+': '+error.message;
  }finally{openingObjects.delete(pending)}
  await transfers();
  workspaceUI?.logEvent?.(opened?'Opened':'Open failed',opened?target.Bucket+'/'+o.Key:result);
  if(currentListing(target)&&target.ConnectionIdentity===listingContext?.ConnectionIdentity)message(result);
 }
}
function objectKeydown(event,index){
 if(event.altKey||!currentListing())return;
 const key=event.key,control=event.ctrlKey||event.metaKey;
 const destinations={ArrowDown:index+1,ArrowUp:index-1,Home:0,End:objects.length-1};
 if(prefix&&index===0&&key==='ArrowUp'&&!control&&!event.shiftKey){
  clearSelection();
  $('parent-folder').children[0]?.focus?.();
 }else if(Object.hasOwn(destinations,key)){
  const to=Math.max(0,Math.min(objects.length-1,destinations[key]));
  if(control&&!event.shiftKey){activeKey=objects[to].Key;updateSelection();focusObject(to)}
  else chooseObject(to,{shiftKey:event.shiftKey});
 }else if(key===' '){
  if(control||event.shiftKey||!selectedKeys.has(objects[index].Key))chooseObject(index,event);
 }else if(key==='Enter'&&!control){
  if(!event.repeat&&(selectedKeys.size<=1||!selectedKeys.has(objects[index].Key)))action(()=>openObject(objects[index]))();
 }else if(key==='Backspace')$('up').click();
 else return;
 event.preventDefault();
}
function renderObjects(selectedKey=[...selectedKeys]){
 const context=listingContext;
 const restoreFocus=$('objects').contains?.(document.activeElement);
 $('parent-folder').hidden=!prefix||!currentListing();
 const field={name:'Key',size:'Size',modified:'Modified',storage:'StorageClass'}[sortKey];
 objects.sort((a,b)=>{if(!!a.Folder!==!!b.Folder)return a.Folder?-1:1;const av=a[field]??'',bv=b[field]??'';const compared=sortKey==='size'?Number(av)-Number(bv):String(av).localeCompare(String(bv));return (compared||a.Key.localeCompare(b.Key))*(sortAscending?1:-1)});
 $('object-count').textContent='('+objects.length+(next?'+':'')+')';
 $('sort-scope').textContent=next?'More objects available · sorting loaded entries only':'Sorting all listed entries';
 $('empty-objects').hidden=objects.length>0;$('empty-objects').textContent=listingState==='loading'?'Loading objects…':listingState==='error'?'Unable to load objects. Refresh to try again.':!profile?(connectionProfiles.length?'Choose a connection, then a bucket to see its objects.':'Add your first connection to start browsing S3 storage.'):!bucket?'Choose a bucket to see its objects.':objectFilter?'No names match this prefix. Clear the search to see all objects.':'No objects in this folder. Upload a file or create a folder to get started.';
 for(const key of ['name','size','modified','storage'])$('heading-'+key).setAttribute('aria-sort',key===sortKey?(sortAscending?'ascending':'descending'):'none');
 const rows=objects.map((o,index)=>{
  const row=document.createElement('tr'), cell=document.createElement('td');
  const valid=()=>listingContext===context&&currentListing(context)&&objects[index]===o;
  cell.className='selection-column';
  const control=document.createElement('input');
  control.type='checkbox';control.setAttribute('aria-label','Select '+o.Key);
  control.onclick=e=>{e.stopPropagation();if(valid())chooseObject(index,{ctrlKey:!e.shiftKey||e.ctrlKey,shiftKey:e.shiftKey},false)};
  control.ondblclick=e=>e.stopPropagation();
  cell.append(control);
  row.append(cell);
  const name=o.Key.slice(prefix.length);
  const extension=/\.([a-z0-9]{1,10})$/i.exec(name)?.[1].toUpperCase();
  const type=o.Folder?'Folder':extension||'File';
  for(const value of [name,o.Folder?'—':formatBytes(o.Size),type,o.Modified?new Date(o.Modified).toLocaleString():'—',o.StorageClass||'—']){
   const td=document.createElement('td');
   td.textContent=value; td.title=value; row.append(td);
  }
  const nameCell=row.children[1];
  nameCell.title=o.Key;
  row.children[2].title=o.Folder?'Folder':o.Size.toLocaleString()+' bytes';
  row.className=o.Folder?'object-folder':'object-file';
  row.tabIndex=-1; row.setAttribute('aria-selected','false');
  row.onclick=(event={})=>{if(valid())chooseObject(index,event)};
  row.ondblclick=action(async()=>{if(valid())await openObject(o)});
  row.oncontextmenu=event=>{
   if(!valid()||event.target?.closest?.('.delete-folder-action'))return;
   if(!selectedKeys.has(o.Key))chooseObject(index);
   else{selectionRevision++;activeKey=o.Key;updateSelection();focusObject(index)}
   workspaceUI?.objectMenu(event,row);
  };
  row.onkeydown=event=>{if(valid()&&(!event.target||event.target===row))objectKeydown(event,index)};
  if(o.Folder){
   const label=document.createElement('span');
   label.textContent=name;
   nameCell.replaceChildren(label);
   if(workspaceUI)nameCell.prepend(workspaceUI.icon('folder'));
   const remove=button('Delete folder…',async()=>{
    if(listingContext!==context||!currentListing(context))return;
    await previewDelete('folder',context.ProfileID,context.Bucket,o.Key,context.ConnectionIdentity);
   });
   remove.className='delete-folder-action';remove.setAttribute('aria-label','Delete folder '+o.Key);
   remove.title='Delete folder '+o.Key+'…';
   if(workspaceUI)remove.replaceChildren(workspaceUI.icon('delete'));
   const removeClick=remove.onclick;
   remove.ondblclick=e=>e.stopPropagation();
   remove.onclick=e=>{e?.stopPropagation();return removeClick()};
   nameCell.append(remove);row.title='Double-click or press Enter to open '+o.Key;
  }else if(workspaceUI){
   nameCell.prepend(workspaceUI.icon(['CSV','XLS','XLSX','TSV'].includes(type)?'sheet':'file'));
  }
  return row;
 });
 $('objects').replaceChildren(...rows);
 const visibleKeys=new Set(objects.map(o=>o.Key));
 selectedKeys=new Set((selectedKey||[]).filter(key=>visibleKeys.has(key)));
 if(!visibleKeys.has(activeKey))activeKey=null;
 if(!visibleKeys.has(rangeAnchor))rangeAnchor=null;
 updateSelection();
 if(restoreFocus)($('objects').querySelector('[tabindex="0"]')||$('file-list')).focus({preventScroll:true});

}
for(const key of ['name','size','modified','storage'])$('sort-'+key).onclick=()=>{const selectedKey=[...selectedKeys];sortAscending=sortKey===key?!sortAscending:true;sortKey=key;renderObjects(selectedKey)};
$('object-search-form').onsubmit=async e=>{e.preventDefault();if(!bucket){message('Choose a bucket first');return}objectFilter=$('object-search').value;try{await browse()}catch(e){message(e.message)}};
$('clear-search').onclick=action(async()=>{objectFilter='';$('object-search').value='';if(bucket)await browse()});

// Query storage, rather than only the loaded table, for path completion.
var pathTimer, pathRequest=0, pathMatches=[], pathActive=-1, pathHasMore=false,pathConnectionIdentity='';
function closePathSuggestions(){clearTimeout(pathTimer);pathRequest++;pathMatches=[];pathActive=-1;pathHasMore=false;pathConnectionIdentity='';$('path-suggestions').hidden=true;$('path').setAttribute('aria-expanded','false');$('path').setAttribute('aria-activedescendant','')}
async function suggestPaths(token='',append=false){
 const input=$('path').value,target={ProfileID:profile,Bucket:bucket,Prefix:input},request=++pathRequest;
 if(!bucket){closePathSuggestions();return}
 try{
  const page=await api('browse',{...target,Token:token,...(append?{ConnectionIdentity:pathConnectionIdentity}:{})});
  if(request!==pathRequest||input!==$('path').value||target.ProfileID!==profile||target.Bucket!==bucket)return;
  if(!page.ConnectionIdentity||append&&page.ConnectionIdentity!==pathConnectionIdentity)throw Error('Connection changed; refresh and review the listing again');pathConnectionIdentity=page.ConnectionIdentity;
  pathMatches=(append?pathMatches:[]).concat(page.Objects.filter(o=>o.Key.startsWith(input)));pathActive=-1;pathHasMore=!!page.Next;
  const rows=pathMatches.map((o,i)=>{const row=button(o.Key,()=>{if(request!==pathRequest||input!==$('path').value||target.ProfileID!==profile||target.Bucket!==bucket)return;return choosePath(o,true)});row.id='path-option-'+i;row.setAttribute('role','option');row.setAttribute('aria-selected','false');row.onmousedown=e=>e.preventDefault();return row});
  $('path-suggestions').replaceChildren(...rows);
  if(page.Next){const more=button('Load more matches',()=>{if(request!==pathRequest||input!==$('path').value||target.ProfileID!==profile||target.Bucket!==bucket)return;return suggestPaths(page.Next,true)});more.onmousedown=e=>e.preventDefault();$('path-suggestions').append(more)}
  if(!rows.length&&!page.Next)$('path-suggestions').textContent='No matching folders or files.';
  $('path-suggestions').hidden=false;$('path').setAttribute('aria-expanded','true');$('path').setAttribute('aria-activedescendant','');
 }catch(e){if(request===pathRequest){closePathSuggestions();message('Unable to suggest paths: '+e.message)}}
}
async function choosePath(o,navigate=false){
 closePathSuggestions();$('path').value=o.Key;
 if(!navigate){if(o.Folder)await suggestPaths();return}
 if(o.Folder){prefix=o.Key;await browse();return}
 prefix=o.Key.slice(0,o.Key.lastIndexOf('/')+1);filterLocation=JSON.stringify([profile,bucket,prefix]);objectFilter=o.Key.slice(prefix.length);$('object-search').value=objectFilter;
 if(await browse()){selectedKeys=new Set([o.Key]);updateSelection();$('path').value=o.Key;message('Selected file: '+o.Key)}
}
$('path').oninput=()=>{closePathSuggestions();pathTimer=setTimeout(suggestPaths,180)};
$('path').onfocus=()=>{closePathSuggestions();pathTimer=setTimeout(suggestPaths,180)};
$('path').onblur=()=>{closePathSuggestions()};
$('path').onkeydown=e=>{
 if(e.key==='Escape'){e.preventDefault();closePathSuggestions();return}
 if((e.key==='ArrowDown'||e.key==='ArrowUp')&&pathMatches.length){
  e.preventDefault();pathActive=(pathActive+(e.key==='ArrowDown'?1:-1)+pathMatches.length)%pathMatches.length;
  for(let i=0;i<$('path-suggestions').children.length;i++){$('path-suggestions').children[i].setAttribute('aria-selected',String(i===pathActive))}
  $('path').setAttribute('aria-activedescendant','path-option-'+pathActive);return;
 }
 if(e.key==='Tab'&&!e.shiftKey&&pathMatches.length){
  if(pathActive>=0){e.preventDefault();choosePath(pathMatches[pathActive]);return}
  if(pathHasMore){message('More matching names are available. Type more or load more matches before completing.');return}
  if(pathMatches.length===1){if(pathMatches[0].Key!==$('path').value){e.preventDefault();choosePath(pathMatches[0])}return}
  let shared=pathMatches[0].Key;
  for(const match of pathMatches.slice(1)){while(!match.Key.startsWith(shared))shared=shared.slice(0,-1)}
  if(shared.length>$('path').value.length){e.preventDefault();$('path').value=shared;suggestPaths()}
  return;
 }
 if(e.key==='Enter'){e.preventDefault();if(pathActive>=0)action(()=>choosePath(pathMatches[pathActive],true))();else $('go').click()}
};

async function openTypedPath(){
 const typed=$('path').value,targetProfile=profile,targetBucket=bucket;
 if(!bucket)throw Error('Choose a bucket first');
 if(typed&&!typed.endsWith('/')){
  const request=++browseRequest;closePathSuggestions();clearListing('loading');$('more').disabled=true;message('Loading…');
  let page;try{page=await api('browse',{ProfileID:targetProfile,Bucket:targetBucket,Prefix:typed})}catch(e){if(request!==browseRequest||profile!==targetProfile||bucket!==targetBucket)return;clearListing('error');throw e}
  if(request!==browseRequest||profile!==targetProfile||bucket!==targetBucket)return;
  if($('path').value!==typed){clearListing();return}
  const file=page.Objects.find(o=>!o.Folder&&o.Key===typed);
  if(file){await choosePath(file,true);return}
  // A partial name filters its parent. Never append a local filename to
  // the partial name or truncate the first segment of a matching folder.
  prefix=typed.slice(0,typed.lastIndexOf('/')+1);
  filterLocation=JSON.stringify([profile,bucket,prefix]);
  objectFilter=typed.slice(prefix.length);$('object-search').value=objectFilter;
  await browse();return;
 }
 prefix=typed;objectFilter='';$('object-search').value='';await browse();
}

var connectionProfiles=[],editingConnection='',credentialDirty={},connectionGeneration=0,connectionPending=null;
function credentialValue(name){return editingConnection&&!credentialDirty[name]?'':$('connection-'+name).value}
function credentialFields(){
 for(const name of ['AccessKey','SecretKey','SessionToken']){
 const field=$('connection-'+name);field.disabled=false;field.required=!editingConnection&&name!=='SessionToken';field.placeholder=editingConnection?(name==='SessionToken'?'New session token, if needed':'Saved securely — leave blank to keep'):'';
 }
 $('credential-help').textContent=editingConnection?'Saved keys are masked. Select a field and type to replace it; untouched or blank key fields keep the saved key. Include a session token if the replacement credentials require one.':'Credentials are stored in your operating system’s secure vault.';
}
function editConnection(p=null){
 resetConnectionDraft();$('ca-browse').hidden=!desktopShell;
 editingConnection=p?.ID||'';$('connection-title').textContent=p?'Edit connection':'New connection';$('connection-error').textContent='';
 for(const name of ['Name','Endpoint','Region','CAFile'])$('connection-'+name).value=p?.[name]||(name==='Region'?'us-east-1':'');
 $('connection-PathStyle').checked=!!p?.PathStyle;
 credentialDirty={};
 for(const name of ['AccessKey','SecretKey','SessionToken']){const field=$('connection-'+name);field.value=p&&name!=='SessionToken'?'••••••••••••':'';field.oninput=()=>{credentialDirty[name]=true};field.onfocus=()=>{if(editingConnection&&!credentialDirty[name]&&name!=='SessionToken')field.select()}};
 credentialFields();$('connection').showModal();
}



function renderBuckets(names,owner){
 const identity=connectionProfiles.find(p=>p.ID===owner)?.Identity;
 $('buckets').replaceChildren(...names.map(name=>{
 const row=document.createElement('div');row.className='connection-row';
 const select=document.createElement('button');select.textContent=workspaceUI?name:'▱ '+name;
 if(workspaceUI)select.prepend(workspaceUI.icon('bucket'));
 select.title=name;select.setAttribute('aria-pressed',String(bucket===name));select.className='connection-select';select.onclick=action(async()=>{if(profile!==owner)return;bucket=name;prefix='';for(const peer of $('buckets').children){peer.children[0].classList.remove('active');peer.children[0].setAttribute('aria-pressed','false')}select.classList.add('active');select.setAttribute('aria-pressed','true');await browse()});if(bucket===name)select.classList.add('active');
 const menu=document.createElement('details');menu.className='connection-menu';const toggle=document.createElement('summary');toggle.textContent='⋯';toggle.setAttribute('aria-label','Actions for bucket '+name);
 const choices=document.createElement('div');choices.className='connection-choices';
 choices.append(button('Delete',async()=>{menu.open=false;await deleteBucket(owner,name,identity)}));menu.append(toggle);menu.append(choices);row.append(select);row.append(menu);return row;
 }));
}
async function deleteBucket(owner,name,identity){await previewDelete('bucket',owner,name,'',identity)}

updateWorkspace();

let tuningBusy=false,tuningVersion=0,tuningSavedMode="auto";
async function refreshTransferTuning(mode){
 if(tuningBusy&&!mode)return;
 const version=++tuningVersion;tuningBusy=true;
 const select=$('tuning-mode');if(mode)select.disabled=true;
 try{
  const status=await api(mode?'set-transfer-tuning':'transfer-tuning',mode?{Mode:mode}:{});
  if(version!==tuningVersion)return;
  const s=status.Scheduler,r=status.Resources;
  select.value=s.Mode;tuningSavedMode=s.Mode;
  const title={auto:'Automatic',observe:'Observation',fixed:'Fixed'}[s.Mode]||'Observation';
  $('tuning-status').textContent=title+' · '+s.ActiveBulk+' active · '+s.WaitingBulk+' waiting · '+s.BulkLimit+' data request limit'+(s.Mode==='observe'?' · suggested '+s.SuggestedLimit:'');
  const hardware=[r.LogicalCPUs?r.LogicalCPUs+' logical processors':'',r.MemoryTotalBytes?formatBytes(r.MemoryTotalBytes)+' installed memory':'',r.MemoryKnown?formatBytes(r.MemoryAvailableBytes)+' memory available':'Available memory not measured',r.HeapBytes?formatBytes(r.HeapBytes)+' Go heap':''].filter(Boolean);
  $('tuning-resources').textContent=hardware.join(' · ');
  $('tuning-explanation').textContent=s.Mode==='observe'?'Suggested changes are measured while keeping proven defaults.':s.Mode==='fixed'?'Using the proven parallel request settings.':status.ResourceReason&&status.ResourceReason!=='within resource limits'?'Reducing activity: '+status.ResourceReason:/throttl/i.test(s.Reason)?'Storage asked Harbor to slow down.':'Learning from completed transfers.';
  select.dataset.commandLineOverride=status.CommandLineOverride?'true':'false';
  if(status.CommandLineOverride)$('tuning-explanation').textContent='Automatic tuning is disabled by --no-auto-tuning for this launch. Restart Harbor without that option to change modes.';
  $('tuning-error').textContent='';
 }catch(error){if(version===tuningVersion){select.value=tuningSavedMode;$('tuning-error').textContent='Performance settings unavailable: '+error.message}}
 finally{if(version===tuningVersion){tuningBusy=false;select.disabled=select.dataset.commandLineOverride==='true'}}
}
$('tuning-panel').ontoggle=()=>{if($('tuning-panel').open)refreshTransferTuning()};
$('tuning-mode').onchange=()=>refreshTransferTuning($('tuning-mode').value);
setInterval(()=>{if($('tuning-panel').open)refreshTransferTuning()},5000);
