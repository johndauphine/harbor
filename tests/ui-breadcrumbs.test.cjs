const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),vm=require('node:vm'),path=require('node:path');
class Element{
 constructor(tag='div'){this.tag=tag;this.children=[];this.dataset={};this.attributes={};this.value='';this.classes=new Set();this.classList={add:v=>this.classes.add(v),remove:v=>this.classes.delete(v)};}
 set textContent(v){this.text=v;this.children=[]}get textContent(){return this.children.length?this.children.map(e=>e.textContent).join(''):this.text||''}
 append(e){e.parentElement=this;this.children.push(e)}replaceChildren(...items){this.text='';this.children=[];items.forEach(e=>this.append(e))}
 showModal(){this.open=true}close(){this.open=false}
 setAttribute(k,v){this.attributes[k]=v}closest(){return false}click(){return this.onclick?.()}
}
async function setup(){
 const elements=new Map(),get=id=>{if(!elements.has(id))elements.set(id,new Element());return elements.get(id)};
 const requests=[];let responder=async req=>({Objects:[{Key:req.Prefix+'child/',Folder:true},{Key:req.Prefix+'file.txt',Size:4,Folder:false}],Next:''});
 const context={document:{getElementById:get,createElement:tag=>new Element(tag)},location:{hash:'#test',pathname:'/'},sessionStorage:{getItem(){},setItem(){}},history:{replaceState(){}},setInterval(){},setTimeout,clearTimeout,URL,URLSearchParams,
 fetch:async(url,options)=>{const req=JSON.parse(options.body);let value;if(url.endsWith('/profiles'))value=[{ID:'one',Name:'One',Identity:'one-identity'},{ID:'two',Name:'Two',Identity:'two-identity'}];else if(url.endsWith('/buckets'))value=['bucket-a','bucket-b'];else if(url.endsWith('/browse')){requests.push(req);value={ConnectionIdentity:req.ProfileID+'-identity',...await responder(req)}}else throw Error(url);return{ok:true,json:async()=>value}}};
 vm.createContext(context);vm.runInContext(fs.readFileSync(path.join(__dirname,'../frontend/app.js'),'utf8'),context);await new Promise(r=>setImmediate(r));await get('profiles').children[0].children[0].click();await get('buckets').children[0].children[0].click();
 return{get,requests,context,setResponder:fn=>responder=fn,crumbs:()=>get('location').children.filter(e=>e.tag==='button'),go:async value=>{get('path').value=value;await get('go').click()}};
}
test('deep paths: drill down, jump to every ancestor and root, clear selection and pagination',async()=>{
 const h=await setup();await h.go('one/two/three/');assert.deepEqual(h.crumbs().map(e=>e.textContent),['bucket-a','one','two','three']);
 assert.equal(h.crumbs()[3].attributes['aria-current'],'location');assert.equal(h.crumbs()[0].attributes['aria-current'],undefined);
 await h.get('objects').children[1].click();assert.equal(h.get('download').disabled,false);
 await h.crumbs()[2].click();assert.equal(h.requests.at(-1).Prefix,'one/two/');assert.equal(h.requests.at(-1).Token,'');assert.equal(h.get('download').disabled,true);
 await h.get('objects').children[0].ondblclick();assert.equal(h.get('path').value,'one/two/child/');
 await h.crumbs()[1].click();assert.equal(h.get('path').value,'one/');await h.crumbs()[0].click();assert.equal(h.get('path').value,'');assert.equal(h.crumbs().length,1);
});
test('spaces, Unicode, percent signs, HTML-like names and repeated slashes preserve exact keys',async()=>{
 const h=await setup();for(const prefix of ['a space/日本語/%2F/<img onerror=x>/','/first//last/','a.b/../tail/','simple/']){
 await h.go(prefix);const parts=prefix.match(/[^/]*\/|[^/]+$/g)||[];let expected='';const captured=h.crumbs();
 for(let i=0;i<parts.length;i++){expected+=parts[i];await captured[i+1].click();assert.equal(h.requests.at(-1).Prefix,expected);assert.equal(captured[i+1].children.length,0,'labels remain plain text')}
 }
});
test('switching buckets or connections removes old path segments',async()=>{
 const h=await setup();await h.go('old/path/');await h.get('buckets').children[1].children[0].click();assert.deepEqual(h.crumbs().map(e=>e.textContent),['bucket-b']);assert.equal(h.requests.at(-1).Prefix,'');
 await h.go('new/path/');await h.get('profiles').children[1].children[0].click();assert.equal(h.crumbs().length,0);assert.equal(h.get('location').textContent,'Choose a bucket');
});
test('a slow previous listing cannot overwrite newer breadcrumb navigation',async()=>{
 const h=await setup();await h.go('parent/child/');let release;
 h.setResponder(req=>req.Prefix==='slow/'?new Promise(r=>release=r):Promise.resolve({Objects:[],Next:''}));
 const pending=h.go('slow/');await h.crumbs()[0].click();release({Objects:[{Key:'slow/stale',Folder:false}],Next:'old-token'});await pending;
 assert.equal(h.get('path').value,'');assert.deepEqual(h.crumbs().map(e=>e.textContent),['bucket-a']);assert.equal(h.get('objects').children.length,0);assert.equal(h.get('more').hidden,true);
});
test('refresh and pagination retain the current breadcrumb path',async()=>{
 const h=await setup();h.setResponder(async req=>({Objects:[],Next:req.Token?'':'next-page'}));await h.go('parent/child/');await h.get('more').click();assert.equal(h.requests.at(-1).Token,'next-page');assert.equal(h.requests.at(-1).Prefix,'parent/child/');await h.get('refresh').click();assert.equal(h.requests.at(-1).Token,'');assert.deepEqual(h.crumbs().map(e=>e.textContent),['bucket-a','parent','child']);
});

test('prefix search queries storage, preserves breadcrumbs, and resets when navigating',async()=>{
 const h=await setup();await h.go('folder/');h.get('object-search').value='report';await h.get('object-search-form').onsubmit({preventDefault(){}});
 assert.equal(h.requests.at(-1).Prefix,'folder/report');assert.deepEqual(h.crumbs().map(e=>e.textContent),['bucket-a','folder']);
 await h.get('clear-search').click();assert.equal(h.requests.at(-1).Prefix,'folder/');
 h.get('object-search').value='again';await h.get('object-search-form').onsubmit({preventDefault(){}});await h.crumbs()[0].click();assert.equal(h.requests.at(-1).Prefix,'');assert.equal(h.get('object-search').value,'');
});
test('column sorting preserves explicit selection and reports loaded scope',async()=>{
 const h=await setup();h.setResponder(async()=>({Objects:[{Key:'b',Size:1,Folder:false},{Key:'a',Size:20,Folder:false}],Next:'next'}));await h.get('refresh').click();
 assert.equal(h.get('objects').children[0].children[1].textContent,'a');
 const radio=h.get('objects').children[0].children[0].children[0];await radio.onclick({stopPropagation(){}});assert.equal(h.get('selection-count').textContent,'1 file selected');
 h.get('sort-size').click();assert.equal(h.get('objects').children[0].children[1].textContent,'b');assert.match(h.get('details').textContent,/Selected: a/);assert.equal(h.get('objects').children[1].children[0].children[0].checked,true);
 assert.match(h.get('sort-scope').textContent,/loaded entries only/);assert.equal(h.get('object-count').textContent,'(2+)');
 h.get('sort-size').click();assert.equal(h.get('objects').children[0].children[1].textContent,'a');
 await h.get('profiles').children[1].children[0].click();assert.equal(h.get('object-count').textContent,'(0)');assert.equal(h.get('selection-count').textContent,'No file selected');
});

test('sort and quiet refresh preserve selection, select-all includes loaded folders',async()=>{
 const h=await setup();h.setResponder(async()=>({Objects:[{Key:'a',Size:1},{Key:'b',Size:2},{Key:'folder/',Folder:true}],Next:''}));await h.get('refresh').click();
 const rows=h.get('objects').children;
 await rows[1].click();await rows[2].onclick({ctrlKey:true});
 assert.equal(h.get('selection-count').textContent,'2 files selected');assert.equal(h.get('select-all').indeterminate,true);
 h.get('sort-size').click();await h.context.browse(false,{quiet:true,preserveSelection:true});assert.equal(h.get('selection-count').textContent,'2 files selected');
 h.get('select-all').click();assert.equal(h.get('selection-count').textContent,'2 files and 1 folder selected');
 assert.equal(h.get('objects').children.filter(r=>r.children[0].children[0]?.checked).length,3);
 assert.equal(h.get('delete').disabled,true);
 h.get('select-all').click();assert.equal(h.get('selection-count').textContent,'No file selected');
});
test('batch download queues each file once and retains only failed files for retry',async()=>{
 const h=await setup();h.setResponder(async()=>({Objects:[{Key:'a.txt',Size:1},{Key:'b.txt',Size:2}],Next:''}));await h.get('refresh').click();h.get('select-all').click();
 const original=h.context.fetch,calls=[];let fail=true;
 h.context.fetch=async(url,options)=>{const data=JSON.parse(options.body);let value;if(url.endsWith('/save-locations'))value={Path:'/Downloads',Folders:[]};else if(url.endsWith('/transfers'))value=[];else if(url.endsWith('/download')){calls.push(data);if(data.Key==='b.txt'&&fail)return{ok:false,json:async()=>({error:'Disk full'})};value={Path:'/Downloads/'+data.Name}}else return original(url,options);return{ok:true,json:async()=>value}};
 await h.get('download').click();assert.equal(h.get('save-name-label').hidden,true);await h.get('save-form').onsubmit({preventDefault(){}});assert.equal(calls.length,2);assert.match(h.get('save-error').textContent,/b.txt: Disk full/);assert.equal(h.get('save-dialog').open,true);
 fail=false;await h.get('save-form').onsubmit({preventDefault(){}});assert.equal(calls.length,3);assert.equal(calls[2].Key,'b.txt');assert.equal(h.get('save-dialog').open,false);
});
test('batch delete cancel makes no requests; partial failure remains selected',async()=>{
 const h=await setup();let files=[{Key:'a',Size:1,ETag:'a-tag'},{Key:'b',Size:2,ETag:'b-tag'}];h.setResponder(async()=>({Objects:files,Next:''}));await h.get('refresh').click();h.get('select-all').click();
 const original=h.context.fetch,calls=[];
 h.context.fetch=async(url,options)=>{if(!url.endsWith('/delete-file'))return original(url,options);const data=JSON.parse(options.body);calls.push(data);if(data.Key==='b')return{ok:false,json:async()=>({error:'Access denied'})};files=files.filter(f=>f.Key!==data.Key);return{ok:true,json:async()=>data.Key}};
 await h.get('delete').click();assert.equal(calls.length,0);assert.match(h.get('delete-targets').textContent,/bucket-a/);assert.match(h.get('delete-rows').textContent,/aObject/);assert.match(h.get('delete-rows').textContent,/bObject/);h.get('delete-cancel').click();
 await h.get('delete').click();h.get('delete-confirmation').value='delete';await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(calls.length,2);assert.equal(calls[0].ETag,'a-tag');assert.match(h.get('message').textContent,/Deleted 1 file.*Failed: b: Access denied/);assert.equal(h.get('selection-count').textContent,'1 file selected');assert.match(h.get('details').textContent,/Selected: b/);
});

test('path completion fills folder and file names without navigating or selecting',async()=>{
 const h=await setup();h.setResponder(async()=>({Objects:[{Key:'a space/',Folder:true},{Key:'a.txt',Size:3}],Next:''}));
 h.get('path').value='a';await h.context.suggestPaths();assert.equal(h.get('path-suggestions').children.length,2);
 const requests=h.requests.length;await h.context.choosePath({Key:'a space/',Folder:true});assert.equal(h.get('path').value,'a space/');assert.equal(h.requests.length,requests+1);assert.equal(h.get('selection-count').textContent,'No file selected');
 h.get('path').value='a';await h.context.suggestPaths();await h.context.choosePath({Key:'a.txt'});assert.equal(h.get('path').value,'a.txt');assert.equal(h.get('selection-count').textContent,'No file selected');
 h.get('path').value='a';await h.context.suggestPaths();h.get('path').onkeydown({key:'ArrowDown',preventDefault(){}});h.get('path').onkeydown({key:'Tab',preventDefault(){}});assert.equal(h.get('path').value,'a space/');await new Promise(r=>setImmediate(r));assert.equal(h.get('path-suggestions').hidden,false);
});
test('path completion discards stale responses and Escape dismisses suggestions',async()=>{
 const h=await setup();let release;h.setResponder(req=>req.Prefix==='old'?new Promise(r=>release=r):Promise.resolve({Objects:[{Key:'new/',Folder:true}],Next:''}));
 h.get('path').value='old';const pending=h.context.suggestPaths();h.get('path').value='new';await h.context.suggestPaths();release({Objects:[{Key:'old/',Folder:true}],Next:''});await pending;
 assert.match(h.get('path-suggestions').textContent,/new/);assert.equal(h.get('path-suggestions').textContent,'new/');
 h.get('path').onkeydown({key:'ArrowDown',preventDefault(){}});assert.equal(h.get('path').attributes['aria-activedescendant'],'path-option-0');
 h.get('path').onkeydown({key:'Escape',preventDefault(){}});assert.equal(h.get('path-suggestions').hidden,true);
});

test('completing a folder lists its contents, then typed filename narrows suggestions',async()=>{
 const h=await setup();h.setResponder(async req=>({Objects:[{Key:'folder/alpha.txt',Size:1},{Key:'folder/beta.txt',Size:1}].filter(o=>o.Key.startsWith(req.Prefix)),Next:''}));
 await h.context.choosePath({Key:'folder/',Folder:true});assert.equal(h.get('path-suggestions').children.length,2);assert.equal(h.get('path').value,'folder/');
 h.get('path').value='folder/b';await h.context.suggestPaths();assert.equal(h.get('path-suggestions').children.length,1);assert.equal(h.get('path-suggestions').textContent,'folder/beta.txt');
});

test('Tab completes the shared prefix instead of choosing the first match',async()=>{
 const h=await setup();h.setResponder(async req=>({Objects:[{Key:'folder/report-january.txt'},{Key:'folder/report-june.txt'}].filter(o=>o.Key.startsWith(req.Prefix)),Next:''}));
 h.get('path').value='folder/r';await h.context.suggestPaths();h.get('path').onkeydown({key:'Tab',preventDefault(){}});await new Promise(r=>setImmediate(r));assert.equal(h.get('path').value,'folder/report-j');
 h.get('path').onkeydown({key:'Tab',preventDefault(){}});assert.equal(h.get('path').value,'folder/report-j');assert.equal(h.get('path-suggestions').hidden,false);
 h.get('path').value='folder/report-ja';await h.context.suggestPaths();h.get('path').onkeydown({key:'Tab',preventDefault(){}});assert.equal(h.get('path').value,'folder/report-january.txt');
});

test('choosing a file suggestion retains its complete path in the input',async()=>{
 const h=await setup();const file={Key:'folder/report.txt',Size:12};h.setResponder(async()=>({Objects:[file],Next:''}));
 await h.context.choosePath(file,true);assert.equal(h.get('path').value,file.Key);assert.equal(h.get('selection-count').textContent,'1 file selected');assert.deepEqual(h.crumbs().map(e=>e.textContent),['bucket-a','folder']);
});

test('Tab followed by Go keeps a completed filename visible and selected',async()=>{
 const h=await setup();const file={Key:'folder/report.txt',Size:12};h.setResponder(async()=>({Objects:[file],Next:''}));
 h.get('path').value='folder/rep';await h.context.suggestPaths();h.get('path').onkeydown({key:'Tab',preventDefault(){}});await h.get('go').click();
 assert.equal(h.get('path').value,file.Key);assert.equal(h.get('objects').children[0].children[1].textContent,'report.txt');assert.equal(h.get('selection-count').textContent,'1 file selected');assert.deepEqual(h.crumbs().map(e=>e.textContent),['bucket-a','folder']);
});

test('edit connection allows direct credential entry while blank fields keep saved keys',async()=>{
 const h=await setup();h.context.editConnection({ID:'one',Name:'One'});assert.equal(h.get('connection-title').textContent,'Edit connection');assert.equal(h.get('connection-Name').value,'One');assert.equal(h.get('connection-AccessKey').value,'••••••••••••');assert.equal(h.context.credentialValue('AccessKey'),'');assert.equal(h.get('connection-SecretKey').disabled,false);assert.equal(h.get('connection-SecretKey').required,false);assert.match(h.get('connection-SecretKey').placeholder,/leave blank to keep/);
 h.get('add').click();assert.equal(h.get('connection-title').textContent,'New connection');assert.equal(h.get('connection-AccessKey').required,true);
});

test('connection menus target their own connection; delete cancel sends no request',async()=>{
 const h=await setup();const row=h.get('profiles').children[1],choices=row.children[1].children[1];
 await choices.children[0].click();assert.equal(h.get('connection-Name').value,'Two');
 const pending=choices.children[1].click();
 assert.equal(h.get('question-dialog').open,true);assert.match(h.get('question-title').textContent,/Two/);
 assert.match(h.get('question-text').textContent,/Buckets and files will not be deleted/);
 h.get('question-no').click();await pending;assert.equal(h.get('profiles').children.length,2);
});

test('bucket menu previews its intended scope and cancel preserves all data',async()=>{
 const h=await setup(),original=h.context.fetch,requests=[];
 h.context.fetch=async(url,options)=>{if(url.endsWith('/preview-delete')){requests.push(JSON.parse(options.body));return{ok:true,json:async()=>({PlanID:'plan-b',Confirmation:'bucket-b',Objects:2,Versions:1,DeleteMarkers:0,MultipartUploads:0,TotalBytes:4,Keys:['a','b']})}}return original(url,options)};
 await h.get('buckets').children[1].children[1].children[1].children[0].click();assert.equal(requests[0].Bucket,'bucket-b');assert.equal(requests[0].ConnectionIdentity,'one-identity');assert.match(h.get('delete-context').textContent,/bucket-b/);assert.equal(h.get('delete-confirm').disabled,true);h.get('delete-cancel').click();assert.equal(h.get('delete-dialog').open,false);assert.equal(h.get('buckets').children.length,2);
});
test('bucket deletion requires exact typed name and executes only the bound preview token',async()=>{
 const h=await setup(),original=h.context.fetch,requests=[];
 h.context.fetch=async(url,options)=>{if(url.endsWith('/preview-delete'))return{ok:true,json:async()=>({PlanID:'plan-b',Confirmation:'bucket-b',Objects:0,Versions:0,DeleteMarkers:0,MultipartUploads:0,TotalBytes:0,Keys:[]})};if(url.endsWith('/execute-delete')){requests.push(JSON.parse(options.body));return{ok:true,json:async()=>({Deleted:0,Aborted:0,Failures:[],Completed:true,BucketDeleted:true})}}return original(url,options)};
 await h.context.deleteBucket('one','bucket-b','one-identity');h.get('delete-confirmation').value='wrong';await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(requests.length,0);
 h.get('delete-confirmation').value='bucket-b';await h.get('delete-form').onsubmit({preventDefault(){}});assert.equal(requests.length,1);assert.deepEqual(requests[0],{PlanID:'plan-b',Confirmation:'bucket-b'});
});

test('credential masks are never submitted and typing replaces only the edited key',async()=>{
 const h=await setup();h.context.editConnection({ID:'one',Name:'One'});assert.equal(h.context.credentialValue('SecretKey'),'');
 h.get('connection-AccessKey').value='replacement';h.get('connection-AccessKey').oninput();assert.equal(h.context.credentialValue('AccessKey'),'replacement');assert.equal(h.context.credentialValue('SecretKey'),'');
 h.context.editConnection({ID:'one',Name:'One'});assert.equal(h.context.credentialValue('AccessKey'),'');
});


test('Tab does not infer a unique name or shared prefix from an incomplete suggestions page',async()=>{
 for(const first of [[{Key:'report-final.txt'}],[{Key:'report-final-a.txt'},{Key:'report-final-b.txt'}]]){
  const h=await setup();h.setResponder(async req=>req.Token?{Objects:[{Key:'report-draft.txt'}],Next:''}:{Objects:first,Next:'next-page'});
  h.get('path').value='report-';await h.context.suggestPaths();
  h.get('path').onkeydown({key:'Tab',preventDefault(){}});
  assert.equal(h.get('path').value,'report-');assert.match(h.get('message').textContent,/More matching names/);
  await h.get('path-suggestions').children.at(-1).click();
  h.get('path').onkeydown({key:'Tab',preventDefault(){}});assert.equal(h.get('path').value,'report-');
 }
});
test('explicitly highlighted completion still works with additional pages available',async()=>{
 const h=await setup();h.setResponder(async()=>({Objects:[{Key:'report-final.txt'}],Next:'next-page'}));
 h.get('path').value='report-';await h.context.suggestPaths();
 h.get('path').onkeydown({key:'ArrowDown',preventDefault(){}});h.get('path').onkeydown({key:'Tab',preventDefault(){}});
 assert.equal(h.get('path').value,'report-final.txt');
});
test('empty suggestion page with continuation retains Load more matches',async()=>{
 const h=await setup();h.setResponder(async req=>req.Token?{Objects:[{Key:'report-final.txt'}],Next:''}:{Objects:[],Next:'next-page'});
 h.get('path').value='report-';await h.context.suggestPaths();
 const more=h.get('path-suggestions').children.at(-1);assert.equal(more.textContent,'Load more matches');await more.click();
 assert.equal(h.get('path-suggestions').children[0].textContent,'report-final.txt');
});

test('Shift+Tab always preserves reverse focus; forward Tab only consumes an advancing completion',async()=>{
 const h=await setup(),key=(shiftKey=false)=>{const event={key:'Tab',shiftKey,defaultPrevented:false,preventDefault(){this.defaultPrevented=true}};h.get('path').onkeydown(event);return event};
 for(const scenario of [
  {input:'r',objects:[{Key:'report.txt'}],next:'',active:false},
  {input:'r',objects:[{Key:'report-a'},{Key:'report-b'}],next:'',active:false},
  {input:'r',objects:[{Key:'report.txt'}],next:'next',active:true}
 ]){
  h.setResponder(async()=>({Objects:scenario.objects,Next:scenario.next}));h.get('path').value=scenario.input;await h.context.suggestPaths();if(scenario.active)h.get('path').onkeydown({key:'ArrowDown',preventDefault(){}});
  assert.equal(key(true).defaultPrevented,false);assert.equal(h.get('path').value,scenario.input);
  assert.equal(key().defaultPrevented,true);
 }
 for(const scenario of [
  {input:'report-',objects:[{Key:'report-a'},{Key:'report-b'}],next:''},
  {input:'r',objects:[{Key:'report.txt'}],next:'next'}
 ]){
  h.setResponder(async()=>({Objects:scenario.objects,Next:scenario.next}));h.get('path').value=scenario.input;await h.context.suggestPaths();assert.equal(key().defaultPrevented,false);assert.equal(h.get('path').value,scenario.input);
 }
});

test('suggestion pagination supplies the reviewed connection identity and rejects mixed identities',async()=>{
 const h=await setup();h.setResponder(async req=>({Objects:[{Key:req.Token?'report-new.txt':'report-old.txt'}],Next:req.Token?'':'next',ConnectionIdentity:req.Token?'changed-identity':'reviewed-identity'}));
 h.get('path').value='report-';await h.context.suggestPaths();await h.get('path-suggestions').children.at(-1).click();
 assert.equal(h.requests.at(-1).ConnectionIdentity,'reviewed-identity');assert.equal(h.get('path-suggestions').hidden,true);assert.match(h.get('message').textContent,/Connection changed/);
});

test('Tab leaves a sole exact match unchanged and permits focus movement unless explicitly selected',async()=>{
 for(const folder of [false,true]){
  const h=await setup(),key=folder?'folder/':'report.txt';h.setResponder(async()=>({Objects:[{Key:key,Folder:folder}],Next:''}));h.get('path').value=key;await h.context.suggestPaths();
  const requests=h.requests.length;let prevented=false;h.get('path').onkeydown({key:'Tab',preventDefault(){prevented=true}});
  assert.equal(prevented,false,'an exact match does not advance the input');assert.equal(h.get('path').value,key);assert.equal(h.requests.length,requests,'exact folder matches must not retrigger suggestions on Tab');
  h.get('path').onkeydown({key:'ArrowDown',preventDefault(){}});h.get('path').onkeydown({key:'Tab',preventDefault(){prevented=true}});assert.equal(prevented,true,'explicitly highlighted suggestions remain selectable');
 }
});
