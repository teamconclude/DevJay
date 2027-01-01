import test from 'node:test';
import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
let source = await readFile(new URL('../cmd/devjay/frontend/suggested-actions.js', import.meta.url), 'utf8');
const prSource = await readFile(new URL('../cmd/devjay/frontend/pr-status.js', import.meta.url), 'utf8');
source = source.replace('./pr-status.js', `data:text/javascript;base64,${Buffer.from(prSource).toString('base64')}`);
const {postMergeSuggestion} = await import(`data:text/javascript;base64,${Buffer.from(source).toString('base64')}`);
const git = {branch:'feature',defaultBranch:'trunk',mergedPR:{number:4,sameHead:true,base:'trunk'}};
test('suggestions require a merged PR and return to its target independent of the repository default', () => {
 assert.equal(postMergeSuggestion(undefined),null);
 assert.equal(postMergeSuggestion({git:{branch:'feature'}}),null);
 const s = postMergeSuggestion({git});
 assert.equal(s.target,'trunk'); assert.equal(s.branch,'feature'); assert.equal(s.canDelete,true);
 for (const defaultBranch of ['production', '']) {
  const suggestion = postMergeSuggestion({git:{...git,defaultBranch}});
  assert.equal(suggestion.target, 'trunk');
  assert.equal(suggestion.title, 'Return to trunk');
 }
});
test('return suggestion is absent for changed, conflicted, stale, reused or missing/self-target branches', () => {
 for(const change of [{changes:1},{conflicts:1},{localNote:'cached'},{isMainBranch:true},{mergedPR:{number:4,sameHead:false,base:'trunk'}},{mergedPR:{number:4,sameHead:true,base:''}},{mergedPR:{number:4,sameHead:true,base:'feature'}}]) {
  const s=postMergeSuggestion({git:{...git,...change}});
  assert.equal(s,null);
 }
});

const {siteSuggestions, suggestionSteps, actionLabels, mountSuggestedActions, mountViewerSuggestions, recommendedActions} = await import(`data:text/javascript;base64,${Buffer.from(source).toString('base64')}`);
test('default branch behind upstream suggests a fast-forward update', () => {
 const [s] = siteSuggestions({git:{branch:'develop',isMainBranch:true,tracking:'origin/develop',behind:3}});
 assert.equal(s.kind,'update'); assert.equal(s.blocked,false);
 assert.match(suggestionSteps(s).join(' '), /Fast-forward develop/);
 for (const patch of [{ahead:1},{rewritten:true},{changes:1},{localNote:'cached'}]) {
  assert.equal(siteSuggestions({git:{branch:'develop',tracking:'origin/develop',behind:3,...patch}})[0].blocked,true);
 }
});
test('feature upstream and default-branch comparisons are independent', () => {
 const feature = {branch:'feature',tracking:'origin/feature',pushTarget:'origin/feature',base:{branch:'develop',tracking:'origin/develop',behind:6}};
 const [s] = siteSuggestions({git:feature});
 assert.equal(s.kind,'rebase-push'); assert.equal(s.target,'develop'); assert.equal(s.blocked,false);
 const both = siteSuggestions({git:{...feature,behind:2}});
 assert.deepEqual(both.map(s=>s.kind),['update','rebase-push']);
 assert.equal(both[1].blocked,true); assert.match(both[1].warning,/own remote first/);
 const dirty=siteSuggestions({git:{...feature,changes:1}})[0];
 assert.equal(dirty.blocked,true);assert.equal(dirty.warning,'Commit or stash your local edits before rebasing.');
 assert.deepEqual(siteSuggestions({git:{...feature,base:{...feature.base,behind:0}}}),[]);
 assert.equal(siteSuggestions({git:{...feature,defaultBranch:'develop',mergedPR:{number:1,sameHead:true,base:'develop'}}}).length,1);
 assert.equal(siteSuggestions({git:{...feature,defaultBranch:'develop',mergedPR:{number:1,sameHead:true,base:'develop'}}})[0].kind,'merged');
});
class Element {
 constructor(tag) {this.tag=tag;this.children=[];this.hidden=false;this.disabled=false;this.attrs={};}
 append(...nodes){this.children.push(...nodes);}
 replaceChildren(...nodes){this.children=nodes;}
 setAttribute(name,value){this.attrs[name]=value;}
}
function nodes(root) {const result=[];const walk=n=>{result.push(n);n.children.forEach(walk);};walk(root);return result;}
// Node has sessionStorage only from version 25. Give a test the window's own.
function withSessionStorage(fn) {
 const previous=Object.getOwnPropertyDescriptor(globalThis,'sessionStorage'),stored=new Map();
 Object.defineProperty(globalThis,'sessionStorage',{configurable:true,value:{getItem:k=>stored.get(k)??null,setItem:(k,v)=>stored.set(k,v)}});
 try{fn();}finally{if(previous)Object.defineProperty(globalThis,'sessionStorage',previous);else delete globalThis.sessionStorage;}
}
function withDocument(fn) {const previous=globalThis.document;globalThis.document={createElement:tag=>new Element(tag)};try{fn();}finally{globalThis.document=previous;}}

const classNode=(root,name)=>nodes(root).find(n=>n.className?.split(' ').includes(name));
const branchState=()=>({suggestedSite:'site',sites:[{id:'site',name:'project',path:'/tmp/project',git:{branch:'stale',head:'stale-head'}}],
 action:{siteID:'site',kind:'switch',status:'choosing',currentBranch:'feature',currentHead:'head123456',message:'Known remote branches are listed. The selected upstream is checked before confirmation.',branches:[
  {name:'feature',local:true,current:true},{name:'main',local:true,current:false},{name:'release/next',remote:'origin',local:false,current:false},
 ]}});
const switchPlan=(patch={})=>({id:'switch-token',kind:'switch',branch:'feature',head:'head123456',target:'main',targetHead:'target123456',targetRemote:'',remoteTarget:'origin/main',canUpdateTarget:true,updateTarget:false,remoteAhead:3,localAhead:0,createTarget:false,...patch});

test('confirmation hashes and steps are optional details while warnings stay visible',()=>withDocument(()=>{
 const root=new Element('root'),render=mountSuggestedActions(root,()=>{},()=>{}),state=branchState();
 const action={siteID:'site',kind:'replace',status:'ready',plan:switchPlan({id:'replace-token',kind:'replace'})};
 render({...state,action});
 const details=classNode(root,'confirmation-details'),summary=details.children[0],plan=classNode(root,'suggestion-plan');
 assert.equal(details.open,false);assert.equal(summary.textContent,'Show details');
 assert.ok(details.children.some(n=>n.textContent==='head1234 → target12'));
 assert.equal(nodes(details).filter(n=>n.tag==='li').length,4);
 assert.ok(plan.children.some(n=>n.className==='warning' && /rewritten remote history/.test(n.textContent)));
 details.open=true;details.ontoggle();assert.equal(summary.textContent,'Hide details');
 render({...state,sites:[{...state.sites[0],git:{...state.sites[0].git,changes:1}}],action});
 assert.equal(classNode(root,'confirmation-details'),details);assert.equal(details.open,true);
 render({...state,action:{...action,plan:{...action.plan,id:'new-plan'}}});
 assert.equal(details.open,false);assert.equal(summary.textContent,'Show details');
 render.dispose();
}));

test('branch discovery waits for explicit choice and filtering survives snapshots without replacing search',()=>withDocument(()=>{
 const root=new Element('root'),calls=[],render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args)),state=branchState();
 render({...state,action:{...state.action,status:'loading-branches',branches:undefined}});
 assert.ok(nodes(root).some(n=>n.textContent==='Loading branches…'));assert.equal(calls.length,0);
 render(state);
 const search=nodes(root).find(n=>n.type==='search'),rows=nodes(root).filter(n=>n.className==='branch-choice');
 assert.equal(rows.length,3);assert.equal(rows[0].disabled,true);rows[0].onclick();assert.equal(calls.length,0);
 assert.match(rows[2].attrs['aria-label'],/^release\/next · Remote · origin/);
 search.value='release';search.oninput();assert.deepEqual(rows.map(n=>n.hidden),[true,true,false]);
 render({...state,sites:[{...state.sites[0],git:{branch:'unrelated',head:'other'}}],action:{...state.action,message:'Remote list refreshed'}});
 assert.equal(nodes(root).find(n=>n.type==='search'),search);assert.equal(search.value,'release');
 assert.equal(nodes(root).find(n=>n.className==='branch-choice'),rows[0]);
 rows[2].onclick();rows[2].onclick();
 assert.deepEqual(calls,[['action-prepare',{siteID:'site',kind:'switch',branch:'feature',head:'head123456',targetBranch:'release/next',targetRemote:'origin',updateTarget:false}]]);
 assert.equal(search.disabled,true);assert.ok(rows.every(n=>n.disabled));
 assert.equal(calls.some(([kind])=>kind==='action-confirm'),false);
}));

test('switch defaults to the local tip and remote opt-in prepares a new plan before confirmation',()=>withDocument(()=>{
 const root=new Element('root'),calls=[],render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args)),state=branchState(),plan=switchPlan();
 render({...state,action:{siteID:'site',kind:'switch',status:'ready',plan}});
 assert.equal(calls.length,0);
 assert.ok(nodes(root).some(n=>n.textContent==='Switch to existing local branch main at its current commit.'));
 const option=classNode(root,'branch-remote-option'),checkbox=classNode(root,'branch-remote-checkbox'),confirm=classNode(root,'suggestion-primary');
 assert.equal(option.hidden,false);assert.equal(checkbox.checked,false);
 assert.ok(nodes(root).some(n=>n.textContent==='Use newer remote version from origin/main (3 newer commits)'));
 checkbox.checked=true;checkbox.onchange();confirm.onclick();
 assert.deepEqual(calls,[['action-prepare',{siteID:'site',kind:'switch',branch:'feature',head:'head123456',targetBranch:'main',targetRemote:'',updateTarget:true}]]);
 render({...state,action:{siteID:'site',kind:'switch',status:'ready',plan:{...plan,id:'updated-token',updateTarget:true}}});
 assert.ok(nodes(root).some(n=>n.textContent==='Switch to main and fast-forward it to the confirmed origin/main commit.'));
 assert.equal(checkbox.checked,true);checkbox.checked=false;checkbox.onchange();
 assert.equal(calls[1][1].updateTarget,false);
 render({...state,action:{siteID:'site',kind:'switch',status:'ready',plan:{...plan,id:'local-token'}}});
 confirm.onclick();confirm.onclick();
 assert.deepEqual(calls[2],['action-confirm','local-token']);assert.equal(calls.length,3);
}));

test('diverged or locally ahead targets never offer remote replacement and remote-only creation is explicit',()=>withDocument(()=>{
 const root=new Element('root'),calls=[],render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args)),state=branchState();
 for(const patch of [{localAhead:2,remoteAhead:0},{localAhead:2,remoteAhead:3},{canUpdateTarget:false},{remoteAhead:0}]){
  render({...state,action:{siteID:'site',kind:'switch',status:'ready',plan:switchPlan({...patch,remoteNote:'Local commits are kept.'})}});
  assert.equal(classNode(root,'branch-remote-option').hidden,true);
  const checkbox=classNode(root,'branch-remote-checkbox');checkbox.checked=true;checkbox.onchange();assert.equal(calls.length,0);
  assert.ok(nodes(root).some(n=>n.textContent==='Local commits are kept.'));
 }
 render({...state,action:{siteID:'site',kind:'switch',status:'ready',plan:switchPlan({localAhead:2,remoteAhead:3,canUpdateTarget:false})}});
 assert.ok(nodes(root).some(n=>n.textContent==='main has 2 local commits not in origin/main; its local version will be kept.'));
 render({...state,action:{siteID:'site',kind:'switch',status:'ready',plan:switchPlan({localAhead:2,remoteNote:'Remote unavailable; keeping the local version.'})}});
 assert.equal(nodes(root).some(n=>n.textContent?.includes('2 local commits not in')),false,'unavailable remote notes take precedence over counts');
 render({...state,action:{siteID:'site',kind:'switch',status:'ready',plan:switchPlan({target:'release/next',targetRemote:'origin',remoteTarget:'origin/release/next',createTarget:true})}});
 assert.equal(classNode(root,'branch-remote-option').hidden,true);
 assert.ok(nodes(root).some(n=>n.textContent==='Create local branch release/next from origin/release/next and switch to it.'));
 classNode(root,'suggestion-primary').onclick();assert.deepEqual(calls,[['action-confirm','switch-token']]);
}));

test('blocked branch switches show saved local-work guidance and can reopen the chooser without mutation',()=>withDocument(()=>{
 const root=new Element('root'),calls=[],render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args)),state=branchState();
 state.sites[0].git.changes=2;
 render({...state,action:{siteID:'site',kind:'switch',status:'failed',message:'Commit or stash local changes before switching.',files:['file.txt'],currentBranch:'feature',currentHead:'head123456'}});
 assert.ok(nodes(root).some(n=>n.textContent==='Commit or stash local changes before switching.'));
 assert.match(classNode(root,'suggestion-preview').textContent,/Stash unfinished edits in your Git client/);
 assert.ok(nodes(root).some(n=>n.textContent==='file.txt'));assert.equal(classNode(root,'suggestion-primary').hidden,true);
 const back=classNode(root,'branch-back');assert.equal(back.hidden,false);back.onclick();back.onclick();
 assert.deepEqual(calls,[['branches-open',{siteID:'site'}]]);
 render({...state,action:{...state.action,status:'loading-branches'}});render(state);
 assert.equal(nodes(root).find(n=>n.type==='search').disabled,false);
 assert.equal(nodes(root).filter(n=>n.className==='branch-choice'&&!n.disabled).length,2);
}));

test('branch-choice and remote-option delivery failures restore retry without accepting an old plan',async()=>{
 const previous=globalThis.document;globalThis.document={createElement:tag=>new Element(tag)};
 try {
  const root=new Element('root'),state=branchState(),render=mountSuggestedActions(root,()=>{},async()=>false);
  render(state);const choice=nodes(root).find(n=>n.attrs['aria-label']?.startsWith('main · Local branch'));
  const selecting=choice.onclick();assert.equal(choice.disabled,true);await selecting;assert.equal(choice.disabled,false);
  assert.equal(nodes(root).find(n=>n.type==='search').disabled,false);
  render({...state,action:{siteID:'site',kind:'switch',status:'ready',plan:switchPlan()}});
  const checkbox=classNode(root,'branch-remote-checkbox'),confirm=classNode(root,'suggestion-primary');
  checkbox.checked=true;const preparing=checkbox.onchange();assert.equal(confirm.disabled,true);await preparing;
  assert.equal(checkbox.checked,false);assert.equal(checkbox.disabled,false);assert.equal(confirm.disabled,false);
  const back=classNode(root,'branch-back'),opening=back.onclick();assert.equal(back.disabled,true);await opening;assert.equal(back.disabled,false);
 } finally {globalThis.document=previous;}
});

test('direct update opens confirmation without a second review step',()=>withDocument(()=>{
 const root=new Element('root'),calls=[];
 const render=mountSuggestedActions(root,()=>calls.push(['close']),(...args)=>calls.push(args));
 const site={id:'c2',name:'c2',git:{branch:'develop',head:'oldhead123',tracking:'origin/develop',behind:3}};
 const state={suggestedSite:'c2',sites:[site]};
 render({...state,action:{siteID:'c2',kind:'update',status:'preparing',message:'Checking'}});
 assert.equal(calls.length,0);assert.equal(nodes(root).some(n=>n.textContent==='Review action'),false);
 const plan={id:'confirmation-token',kind:'update',branch:'develop',head:site.git.head,target:'origin/develop',targetHead:'newhead123'};
 render({...state,action:{siteID:'c2',kind:'update',status:'ready',plan}});
 const button=nodes(root).find(n=>n.tag==='button'&&n.textContent==='Update branch');button.onclick();button.onclick();
 assert.deepEqual(calls,[['action-confirm','confirmation-token']]);
 render({...state,action:{siteID:'c2',kind:'update',status:'running'}});
 assert.equal(nodes(root).find(n=>n.textContent==='Cancel').disabled,true);
 render({...state,action:{siteID:'c2',kind:'update',status:'complete',message:'Updated'}});
 assert.ok(nodes(root).some(n=>n.textContent==='Done'));assert.ok(nodes(root).some(n=>n.textContent==='✓ Completed'));
}));

test('a recognized rebase never suggests pulling its old upstream history', () => {
 const git={rebased:true,branch:'feature',ahead:11,behind:5,tracking:'origin/feature'};
 assert.deepEqual(siteSuggestions({git}),[]);
 assert.equal(siteSuggestions({git:{...git,rebased:false}})[0].kind,'update');
});

test('rebased publication prepares separately and explains conflict checks and exact lease',()=>withDocument(()=>{
 const git={rebased:true,branch:'feature',head:'new-head',ahead:2,behind:1,tracking:'origin/feature',pushTarget:'origin/feature'};
 const [suggestion]=siteSuggestions({git});
 assert.equal(suggestion.kind,'publish');assert.equal(suggestion.blocked,false);
 for(const change of [{changes:1},{conflicts:1},{localNote:'cached'}]) assert.equal(siteSuggestions({git:{...git,...change}})[0].blocked,true);
 assert.match(suggestionSteps(suggestion).join(' '),/Claude or Astra/);
 assert.match(suggestionSteps(suggestion).join(' '),/force-with-lease tied to its exact confirmed commit/);
 const root=new Element('section'),calls=[];
 const render=mountViewerSuggestions(root,request=>calls.push(request));render({id:'a',git});
 const button=nodes(root).find(n=>n.textContent==='Push rebased branch');
 assert.equal(calls.length,0);button.onclick();
 assert.deepEqual(calls,[{siteID:'a',kind:'publish',branch:'feature',head:'new-head',deleteBranch:false}]);
 assert.deepEqual(actionLabels({kind:'publish'}),{title:'Push rebased branch',button:'Push rebased branch'});
}));

test('viewer action buttons follow live checkout, preserve warnings and prepare only',()=>withDocument(()=>{
 const root=new Element('section'),calls=[];
 const render=mountViewerSuggestions(root,request=>calls.push(request));
 const site={id:'c2',git:{branch:'develop',head:'current',tracking:'origin/develop',behind:3,changes:2}};
 render(site);assert.equal(root.hidden,false);assert.equal(calls.length,0);
 let button=nodes(root).find(n=>n.tag==='button');
 assert.equal(button.textContent,'Update develop');assert.equal(button.disabled,true);
 button.onclick();assert.equal(calls.length,0);
 assert.ok(nodes(root).some(n=>n.textContent==='Commit or stash your local edits before updating this branch.'));
 render({...site,git:{...site.git,changes:0,head:'new-current'}});
 button=nodes(root).find(n=>n.tag==='button');button.onclick();button.onclick();
 assert.deepEqual(calls,[{siteID:'c2',kind:'update',branch:'develop',head:'new-current',deleteBranch:false}]);
 render({...site,git:{...site.git,changes:0}},{status:'running'});assert.equal(nodes(root).find(n=>n.tag==='button').disabled,true);
 render({...site,git:{...site.git,behind:0}});assert.equal(root.hidden,true);
 render(undefined);assert.equal(root.hidden,true);
}));

test('local-only commits suggest an explicit normal push to origin', () => {
 const git={branch:'main',head:'localsha',ahead:2,behind:0,pushTarget:'origin/main',tracking:'origin/main',isMainBranch:true};
 const [s]=siteSuggestions({git});
 assert.equal(s.kind,'push'); assert.equal(s.title,'Push 2 commits to origin/main'); assert.equal(s.blocked,false);
 assert.match(suggestionSteps(s).join(' '),/Never force-push/);
 for(const patch of [{behind:1},{ahead:0},{rebased:true},{rewritten:true},{pushTarget:''}]) {
  assert.equal(siteSuggestions({git:{...git,...patch}}).some(s=>s.kind==='push'),false);
 }
 for(const patch of [{conflicts:1},{localNote:'cached'}]) {
  assert.equal(siteSuggestions({git:{...git,...patch}})[0].blocked,true);
 }
 assert.equal(siteSuggestions({git:{...git,changes:3}})[0].blocked,false);
 // Offline status can be refreshed during push preparation; backend checks it afresh.
 assert.equal(siteSuggestions({git:{...git,remoteNote:'offline'}})[0].blocked,false);
});

test('push button opens Confirm push and requires a separate confirmation',()=>withDocument(()=>{
 const viewer=new Element('section'),root=new Element('root'),calls=[];
 const site={id:'dj',name:'DevJay',path:'/Users/test/DevJay',git:{branch:'main',head:'localsha',ahead:3,behind:0,pushTarget:'origin/main'}};
 mountViewerSuggestions(viewer,req=>calls.push(['prepare',req]))(site);
 const push=nodes(viewer).find(n=>n.tag==='button');assert.equal(push.textContent,'Push 3 commits');
 assert.equal(push.className,'suggestion-primary');push.onclick();
 assert.deepEqual(calls,[['prepare',{siteID:'dj',kind:'push',branch:'main',head:'localsha',deleteBranch:false}]]);
 const render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args));
 const state={suggestedSite:'dj',sites:[site]};
 render({...state,action:{siteID:'dj',kind:'push',status:'preparing'}});
 assert.equal(nodes(root).find(n=>n.tag==='h2').textContent,'Checking push…');
 assert.equal(calls.length,1);
 const plan={id:'token',kind:'push',branch:'main',target:'origin/main',head:'localsha',targetHead:'oldremote',commits:3};
 render({...state,action:{siteID:'dj',kind:'push',status:'ready',plan}});
 const confirm=nodes(root).find(n=>n.tag==='button'&&n.textContent==='Push 3 commits');confirm.onclick();confirm.onclick();
 assert.deepEqual(calls[1],['action-confirm','token']);assert.equal(calls.length,2);
 assert.equal(nodes(root).some(n=>n.textContent==='Review options…'||n.textContent==='Review action'),false);
 render({...state,action:{siteID:'dj',status:'complete',kind:'push',message:'Pushed'}});
 assert.ok(nodes(root).some(n=>n.textContent==='Done'));assert.equal(nodes(root).some(n=>n.textContent?.includes('recovery reference')),false);
}));

test('best action is rightmost, prerequisite actions win, and at most three are shown',()=>withDocument(()=>{
 const cases=[
  {git:{branch:'feature',head:'sha',behind:2,tracking:'origin/feature',pushTarget:'origin/feature',base:{branch:'develop',behind:5}},labels:['Rebase and push','Update feature']},
  {git:{branch:'feature',head:'sha',ahead:2,behind:0,pushTarget:'origin/feature',base:{branch:'develop',behind:5}},labels:['Push 2 commits','Rebase and push']},
 ];
 for(const tc of cases){
  const root=new Element('section');mountViewerSuggestions(root,()=>{})({id:'site',git:tc.git});
  const buttons=nodes(root).filter(n=>n.tag==='button');
  assert.deepEqual(buttons.map(b=>b.textContent),tc.labels);
  assert.equal(buttons.at(-1).className,'suggestion-primary');assert.equal(buttons[0].className,'suggestion-secondary');
 }
 const ranked=recommendedActions([{kind:'push'},{kind:'rebase-push'},{kind:'update'},{kind:'merged'}]);
 assert.equal(ranked.length,3);assert.equal(ranked.at(-1).kind,'merged');
 assert.equal(recommendedActions([{kind:'update',blocked:true},{kind:'push'}]).at(-1).kind,'push');
}));

test('merged viewer action pins the PR target and names it in confirmation',()=>withDocument(()=>{
 const root=new Element('section'),calls=[];
 const site={id:'site',git:{branch:'feature',head:'merged-head',defaultBranch:'production',mergedPR:{number:42,sameHead:true,base:'develop'}}};
 mountViewerSuggestions(root,request=>calls.push(request))(site);
 nodes(root).find(n=>n.textContent==='Return to develop').onclick();
 assert.deepEqual(calls,[{siteID:'site',kind:'merged',branch:'feature',head:'merged-head',deleteBranch:false,targetBranch:'develop'}]);
 assert.deepEqual(actionLabels({kind:'merged',target:'develop',deleteBranch:true}),{title:'Confirm return to develop',button:'Return to develop & delete branch'});
 assert.equal(actionLabels({kind:'merged',target:'develop'},'complete').title,'Returned to develop');
}));

test('optional merged-branch deletion requires a newly prepared confirmation',()=>withDocument(()=>{
 const root=new Element('root'),calls=[];
 const render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args));
 const site={id:'site',name:'site',git:{branch:'feature',defaultBranch:'develop'}};
 const plan={id:'old',kind:'merged',branch:'feature',head:'oldhead12',target:'develop',targetHead:'newhead12',deleteBranch:false};
 const state={suggestedSite:'site',sites:[site],action:{siteID:'site',kind:'merged',status:'ready',plan}};
 render(state);
 const checkbox=nodes(root).find(n=>n.tag==='input'&&n.type==='checkbox'&&n.className==='');assert.equal(checkbox.checked,false);checkbox.checked=true;checkbox.onchange();
 assert.deepEqual(calls,[['action-prepare',{siteID:'site',kind:'merged',branch:'feature',head:'oldhead12',targetBranch:'develop',deleteBranch:true}]]);
 nodes(root).find(n=>n.tag==='button'&&n.textContent==='Return to develop').onclick();assert.equal(calls.length,1);
 render({...state,action:{...state.action,plan:{...plan,id:'new',deleteBranch:true}}});
 nodes(root).find(n=>n.tag==='button'&&n.textContent==='Return to develop & delete branch').onclick();assert.deepEqual(calls[1],['action-confirm','new']);
}));

for (const kind of ['approved', 'synced']) test(`${kind} return explains the upstream check and requires a click to delete the local branch`,t=>withDocument(()=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const root=new Element('root'),calls=[];
 const render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args));
 const site={id:'site',git:{branch:'feature',defaultBranch:'develop'}};
 const plan={id:'delete',kind,branch:'feature',head:'tip',target:'develop',targetHead:'base',deleteBranch:true};
 if (kind === 'approved') plan.pinnedPR = {number:42};
 const state={suggestedSite:'site',sites:[site],action:{siteID:'site',kind,status:'ready',plan}};
 render(state);
 assert.match(suggestionSteps(plan,true).join(' '),kind === 'approved' ? /PR #42 is still open and approved/ : /published upstream still points to the same commit as feature/);
 assert.equal(classNode(root,'action-countdown').hidden,true);
 t.mock.timers.tick(10000);assert.deepEqual(calls,[]);
 const checkbox=nodes(root).find(n=>n.tag==='input'&&n.type==='checkbox'&&n.className==='');
 assert.equal(checkbox.checked,true);assert.equal(checkbox.disabled,false);
 assert.equal(classNode(root,'suggestion-primary').textContent,'Return to develop & delete branch');
 checkbox.checked=false;checkbox.onchange();
 assert.deepEqual(calls,[['action-prepare',{siteID:'site',kind,branch:'feature',head:'tip',targetBranch:'develop',deleteBranch:false}]]);
 render({...state,action:{...state.action,plan:{...plan,id:'keep',deleteBranch:false}}});
 classNode(root,'suggestion-primary').onclick();
 assert.deepEqual(calls[1],['action-confirm','keep']);
}));

test('merge and return explicitly confirms GitHub merge and local deletion without a countdown',t=>withDocument(()=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const root=new Element('root'),calls=[];
 const render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args));
 const plan={id:'merge-token',kind:'merge-pr',pinnedPR:{number:42},branch:'feature',head:'tip',target:'develop',targetHead:'base',deleteBranch:true,mergeMethod:'merge',mergeMethods:['merge','squash','rebase']};
 render({suggestedSite:'site',sites:[{id:'site',git:{branch:'feature'}}],action:{siteID:'site',kind:'merge-pr',status:'ready',plan}});
 assert.match(suggestionSteps(plan,true).join(' '),/merge PR #42 into develop on GitHub using a merge commit/);
 assert.match(suggestionSteps(plan,true).join(' '),/Delete local branch feature only after the return succeeds/);
 assert.match(classNode(root,'suggestion-preview').textContent,/PR remains merged/);
 assert.equal(classNode(root,'action-countdown').hidden,true);
 t.mock.timers.tick(10000);assert.deepEqual(calls,[]);
 assert.equal(classNode(root,'suggestion-primary').textContent,'Merge & return to develop');
 const checkbox=nodes(root).find(n=>n.tag==='input'&&n.type==='checkbox'&&n.className==='');
 assert.equal(checkbox.checked,true);assert.equal(checkbox.disabled,true);
 assert.equal(classNode(root,'merge-method').value,'merge');
 classNode(root,'suggestion-primary').onclick();
 assert.deepEqual(calls,[['action-confirm','merge-token']]);
 assert.equal(actionLabels(plan,'running').title,'Merging PR and returning…');
 assert.equal(actionLabels(plan,'failed').title,'PR merge and return stopped');
}));

test('merging an unreviewed PR says so outside the collapsed details',()=>withDocument(()=>{
 const root=new Element('root'),render=mountSuggestedActions(root,()=>{},()=>{});
 const plan={id:'merge-token',kind:'merge-pr',pinnedPR:{number:42,unreviewed:true},branch:'feature',head:'tip',target:'develop',targetHead:'base',deleteBranch:true,mergeMethod:'rebase',mergeMethods:['rebase']};
 const state=plan=>({suggestedSite:'site',sites:[{id:'site',git:{branch:'feature'}}],action:{siteID:'site',kind:'merge-pr',status:'ready',plan}});
 render(state(plan));
 const note=nodes(root).find(n=>n.className==='warning unreviewed');
 assert.equal(note.textContent,'Not reviewed: nobody has approved PR #42. GitHub does not require a review to merge it into develop.');
 assert.ok(!nodes(classNode(root,'confirmation-details')).includes(note));
 assert.match(suggestionSteps(plan,true)[0],/^Recheck that no review is required, no changes are requested and checks pass, then merge PR #42 into develop/);
 const approved={...plan,id:'approved-token',pinnedPR:{number:42}};
 render(state(approved));
 assert.ok(!nodes(root).some(n=>n.className==='warning unreviewed'));
 assert.match(suggestionSteps(approved,true)[0],/^Recheck approval and passing checks/);
}));

test('return progress and results name the PR target instead of the default branch',()=>withDocument(()=>{
 const root=new Element('root'),render=mountSuggestedActions(root,()=>{},()=>{});
 const site={id:'site',git:{branch:'feature',defaultBranch:'production'}};
 for(const kind of ['approved','merged','synced']) for(const [status,title] of [['preparing','Checking return to develop…'],['running','Returning to develop…'],['complete','Returned to develop']]) {
  render({suggestedSite:'site',sites:[site],action:{siteID:'site',kind,status,target:'develop'}});
  assert.ok(nodes(root).some(n=>n.textContent===title),`${kind} ${status}`);
  assert.ok(!nodes(root).some(n=>/production/.test(n.textContent)),`${kind} ${status}`);
 }
}));

test('merge method changes require a fresh confirmation and cannot confirm the previous plan while pending',()=>withDocument(()=>{
 const root=new Element('root'),calls=[],render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args));
 const plan={id:'squash-token',kind:'merge-pr',pinnedPR:{number:42},branch:'feature',head:'tip',target:'develop',targetHead:'base',deleteBranch:true,mergeMethod:'squash',mergeMethods:['squash','rebase']};
 const state={suggestedSite:'site',sites:[{id:'site',git:{branch:'feature'}}],action:{siteID:'site',kind:'merge-pr',status:'ready',plan}};
 render(state);
 const select=classNode(root,'merge-method'),confirm=classNode(root,'suggestion-primary');
 assert.deepEqual(select.children.map(n=>n.value),['squash','rebase']);
 assert.equal(select.value,'squash');
 assert.match(suggestionSteps(plan,true).join(' '),/using squash and merge/);
 select.value='rebase';select.onchange();
 assert.deepEqual(calls,[['action-prepare',{siteID:'site',kind:'merge-pr',branch:'feature',head:'tip',targetBranch:'develop',deleteBranch:true,mergeMethod:'rebase'}]]);
 render({...state,sites:[{...state.sites[0],path:'/repo'}]});
 assert.equal(confirm.disabled,true);assert.equal(select.disabled,true);
 confirm.onclick();assert.equal(calls.length,1);
 render({...state,action:{...state.action,plan:{...plan,id:'rebase-token',mergeMethod:'rebase'}}});
 assert.equal(select.value,'rebase');assert.equal(confirm.disabled,false);
 assert.match(suggestionSteps({...plan,mergeMethod:'rebase'},true).join(' '),/using rebase and merge/);
 confirm.onclick();assert.deepEqual(calls[1],['action-confirm','rebase-token']);assert.equal(select.disabled,true);
}));

test('failed merge method preparation restores the confirmed choice',()=>withDocument(async()=>{
 const root=new Element('root'),render=mountSuggestedActions(root,()=>{},()=>Promise.reject(new Error('bridge disconnected')));
 const plan={id:'merge-token',kind:'merge-pr',pinnedPR:{number:42},branch:'feature',head:'tip',target:'develop',targetHead:'base',deleteBranch:true,mergeMethod:'squash',mergeMethods:['squash','rebase']};
 render({suggestedSite:'site',sites:[{id:'site',git:{branch:'feature'}}],action:{siteID:'site',status:'ready',plan}});
 const select=classNode(root,'merge-method');select.value='rebase';await select.onchange();
 assert.equal(select.disabled,false);assert.equal(select.value,'squash');assert.equal(classNode(root,'suggestion-primary').disabled,false);
}));

test('return discloses default replacement and preserves both recovery references',()=>withDocument(()=>{
 const root=new Element('root'),calls=[];
 const render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args));
 const site={id:'site',name:'site',git:{branch:'feature',defaultBranch:'develop'}};
 const plan={id:'return',kind:'merged',branch:'feature',head:'oldhead12',target:'develop',targetHead:'newhead12',deleteBranch:true,replaceDefault:true,remoteTarget:'origin/develop',localAhead:2};
 const state={suggestedSite:'site',sites:[site],action:{siteID:'site',kind:'merged',status:'ready',plan}};
 render(state);
 assert.equal(calls.length,0);
 assert.ok(nodes(root).some(n=>n.textContent?.includes('Local develop has 2 commits outside origin/develop')));
 assert.match(suggestionSteps(plan,true).join(' '),/Preserve the current develop tip.*replace develop with the confirmed origin\/develop/);
 assert.equal(nodes(root).find(n=>n.className?.includes('action-countdown')).hidden,true);
 nodes(root).find(n=>n.tag==='button'&&n.textContent==='Return to develop & delete branch').onclick();
 assert.deepEqual(calls,[['action-confirm','return']]);
 for(const status of ['failed','complete']) {
  render({...state,action:{...state.action,status,recovery:'refs/devjay/backups/return',defaultRecovery:'refs/devjay/default-backups/return'}});
  assert.ok(nodes(root).some(n=>n.textContent==='Recovery: refs/devjay/backups/return'));
  assert.ok(nodes(root).some(n=>n.textContent==='Target branch recovery: refs/devjay/default-backups/return'));
 }
 render.dispose();
}));

test('verified remote rewrites offer replacement instead of an unsafe update or push',()=>{
 const git={branch:'solo',head:'old',tracking:'origin/solo',ahead:3,behind:10,canReplaceRemote:true,base:{branch:'develop',behind:4}};
 const [s]=siteSuggestions({git});
 assert.equal(s.kind,'replace');assert.equal(s.blocked,false);assert.equal(siteSuggestions({git}).length,1);
 assert.match(suggestionSteps(s).join(' '),/exact local tip/);
 assert.match(suggestionSteps(s).join(' '),/recovery reference/);
 assert.equal(siteSuggestions({git:{...git,canReplaceRemote:false}}).some(s=>s.kind==='replace'),false);
 for(const change of [{changes:1},{conflicts:1},{localNote:'cached'}]) assert.equal(siteSuggestions({git:{...git,...change}})[0].blocked,true);
 // A remote rewind can have zero incoming commits, but is still a replacement.
 assert.equal(siteSuggestions({git:{...git,behind:0,pushTarget:'origin/solo'}})[0].kind,'replace');
});

test('replacement requires explicit confirmation and never starts from rendering',()=>withDocument(()=>{
 const viewer=new Element('section'),root=new Element('root'),calls=[];
 const site={id:'site',name:'checkout',git:{branch:'solo',head:'oldtip123',tracking:'origin/solo',ahead:3,behind:10,canReplaceRemote:true}};
 mountViewerSuggestions(viewer,req=>calls.push(['prepare',req]))(site);
 const button=nodes(viewer).find(n=>n.tag==='button');assert.equal(button.textContent,'Replace from remote');
 assert.equal(calls.length,0);button.onclick();assert.equal(calls[0][1].kind,'replace');
 const render=mountSuggestedActions(root,()=>calls.push(['cancel']),(...args)=>calls.push(args));
 const plan={id:'replacement-token',kind:'replace',branch:'solo',head:'oldtip123',target:'origin/solo',targetHead:'newtip123'};
 const state={suggestedSite:'site',sites:[site],action:{siteID:'site',kind:'replace',status:'ready',plan}};
 render(state);render(state);
 assert.equal(calls.length,1);assert.ok(nodes(root).some(n=>n.textContent==='Confirm branch replacement'));
 assert.ok(nodes(root).some(n=>n.textContent?.includes('old commits will be kept')));
 const confirm=nodes(root).find(n=>n.tag==='button'&&n.textContent==='Replace branch');confirm.onclick();confirm.onclick();
 assert.deepEqual(calls[1],['action-confirm','replacement-token']);assert.equal(calls.length,2);
}));

test('a feature tracking the default branch requires manual publication',()=>{
 const suggestions=siteSuggestions({git:{branch:'feature',ahead:1,behind:2,tracking:'origin/main',base:{branch:'main',tracking:'origin/main',behind:2}}});
 assert.equal(suggestions.find(s=>s.kind==='rebase-push').blocked,true);
 assert.equal(suggestions.find(s=>s.kind==='update').blocked,true);
});

test('failed prepare and confirm delivery re-enable the same rendered buttons',async()=>{
 const previous=globalThis.document;
 globalThis.document={createElement:tag=>new Element(tag)};
 try {
  const site={id:'site',git:{branch:'main',head:'old',tracking:'origin/main',behind:1}};
  const viewer=new Element('section');
  mountViewerSuggestions(viewer,async()=>false)(site);
  const prepare=nodes(viewer).find(n=>n.tag==='button');
  const preparing=prepare.onclick();assert.equal(prepare.disabled,true);await preparing;assert.equal(prepare.disabled,false);
  const popup=new Element('section');
  const render=mountSuggestedActions(popup,()=>{},async()=>{throw new Error('bridge failed');});
  render({suggestedSite:'site',sites:[site],action:{siteID:'site',status:'ready',plan:{id:'token',kind:'update',branch:'main',target:'origin/main',head:'old',targetHead:'new'}}});
  const confirm=nodes(popup).find(n=>n.textContent==='Update branch');
  const confirming=confirm.onclick();assert.equal(confirm.disabled,true);await confirming;assert.equal(confirm.disabled,false);
 } finally {globalThis.document=previous;}
});

test('branch rows show PR review and CI independently, support PR search, and preserve filtering during enrichment',()=>withDocument(()=>{
 const root=new Element('root'),render=mountSuggestedActions(root,()=>{},()=>{}),state=branchState();
 render(state);
 const search=nodes(root).find(n=>n.type==='search');search.value='main';search.oninput();
 const enriched={...state,action:{...state.action,branches:state.action.branches.map(branch=>({...branch,prStatus:'known',pullRequests:branch.name==='main'?[{number:42,state:'Approved',ciState:'failure'}]:[]}))}};
 render(enriched);assert.equal(search.value,'main');
 const tag=classNode(root,'branch-pr');assert.match(tag.textContent,/#42 · Approved · CI failed/);assert.match(tag.className,/ci-failed/);assert.doesNotMatch(tag.className,/pr-approved/);
 const rows=nodes(root).filter(n=>n.className==='branch-choice');assert.deepEqual(rows.map(n=>n.hidden),[true,false,true]);
 search.value='#42';search.oninput();assert.deepEqual(rows.map(n=>n.hidden),[true,false,true]);
 enriched.action.branches[1].pullRequests[0].ciState='success';render(enriched);
 assert.match(classNode(root,'branch-pr').className,/pr-approved/);assert.match(classNode(root,'branch-pr').textContent,/CI passed/);
 enriched.action.branches[1].pullRequests[0].mergeConflict=true;render(enriched);
 assert.match(classNode(root,'branch-pr').className,/pr-conflict/);assert.match(classNode(root,'branch-pr').textContent,/Merge conflicts/);
 search.value='merge conflicts';search.oninput();assert.deepEqual(rows.map(n=>n.hidden),[true,false,true]);
}));

test('a typed PR number finds a newly discovered remote branch and selects it for confirmation',()=>withDocument(()=>{
 const root=new Element('root'),calls=[],render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args)),state=branchState();
 render(state);
 const search=nodes(root).find(n=>n.type==='search');search.value='2972';search.oninput();
 assert.equal(nodes(root).filter(n=>n.className==='branch-choice'&&!n.hidden).length,0);
 const remote={name:'lars/teams-reply-edit',remote:'origin',local:false};
 const discovered={...state,action:{...state.action,branches:[...state.action.branches,remote]}};
 render(discovered);assert.equal(search.value,'2972');
 assert.equal(nodes(root).filter(n=>n.className==='branch-choice'&&!n.hidden).length,0);
 render({...discovered,action:{...discovered.action,branches:[...state.action.branches,{...remote,prStatus:'known',pullRequests:[{number:2972,state:'Review required'}]}]}});
 const rows=nodes(root).filter(n=>n.className==='branch-choice'&&!n.hidden);
 assert.equal(search.value,'2972');assert.equal(rows.length,1);assert.equal(rows[0].disabled,false);
 rows[0].onclick();
 assert.deepEqual(calls,[['action-prepare',{siteID:'site',kind:'switch',branch:'feature',head:'head123456',targetBranch:'lars/teams-reply-edit',targetRemote:'origin',updateTarget:false}]]);
}));

test('PR enrichment cannot unlock a branch request in flight and delivery failure still permits retry',async()=>{
 const previous=globalThis.document;globalThis.document={createElement:tag=>new Element(tag)};
 try {
  let finish;const state=branchState(),root=new Element('root');
  const render=mountSuggestedActions(root,()=>{},()=>new Promise(resolve=>{finish=resolve;}));
  render(state);const selecting=nodes(root).find(n=>n.attrs['aria-label']?.startsWith('main ·')).onclick();
  render({...state,action:{...state.action,branches:state.action.branches.map(b=>({...b,prStatus:'known'}))}});
  assert.ok(nodes(root).filter(n=>n.className==='branch-choice').every(n=>n.disabled));
  finish(false);await selecting;
  assert.equal(nodes(root).find(n=>n.attrs['aria-label']?.startsWith('main ·')).disabled,false);
 } finally {globalThis.document=previous;}
});


test('default branch update retries remote checks but still blocks edits and divergence',()=>{
 for(const branch of ['main','master','develop']){
  const git={branch,tracking:`origin/${branch}`,isMainBranch:true,ahead:0,behind:3};
  for(const remoteNote of ['', 'Remote not checked yet', 'Remote check failed · cached comparison']){
   const [suggestion]=siteSuggestions({git:{...git,remoteNote}});
   assert.equal(suggestion.kind,'update');assert.equal(suggestion.blocked,false);
  }
  for(const change of [{changes:1},{conflicts:1},{ahead:1},{rewritten:true},{localNote:'unavailable'}]){
   assert.equal(siteSuggestions({git:{...git,...change}})[0].blocked,true);
  }
 }
});

test('combined rebase and push has one compact verified confirmation and manual-only failures',()=>withDocument(()=>{
 const root=new Element('root'),calls=[],render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args));
 const state={suggestedSite:'a',sites:[{id:'a',name:'project',git:{branch:'feature'}}]};
 const plan={id:'token',kind:'rebase-push',branch:'feature',head:'original-head',target:'origin/feature',targetHead:'remote-head',publishBase:'develop'};
 render({...state,action:{siteID:'a',kind:'rebase-push',status:'preparing'}});
 assert.equal(nodes(root).some(n=>n.textContent==='✓ Safe to continue'),false);
 assert.equal(classNode(root,'suggestion-primary').hidden,true);
 render({...state,action:{siteID:'a',status:'ready',plan}});
 assert.ok(nodes(root).some(n=>n.textContent==='✓ Safe to continue'));
 assert.ok(nodes(root).some(n=>n.textContent==='No Git conflicts found. Remote work is preserved.'));
 assert.equal(nodes(root).some(n=>n.tag==='ol'),false);
 assert.equal(classNode(root,'suggestion-preview').hidden,true);
 const confirm=classNode(root,'suggestion-primary');assert.equal(confirm.textContent,'Rebase and push');
 assert.equal(calls.length,0);confirm.onclick();confirm.onclick();assert.deepEqual(calls,[['action-confirm','token']]);
 render({...state,action:{siteID:'a',kind:'rebase-push',status:'failed',message:'Conflicts found. Long technical explanation.',files:['file']}});
 assert.equal(confirm.hidden,true);assert.equal(nodes(root).some(n=>n.textContent==='✓ Safe to continue'),false);
 assert.ok(nodes(root).some(n=>n.textContent==='Conflicts found.'));
 assert.equal(classNode(root,'action-details').tag,'details');
 assert.equal(classNode(root,'action-details').open,undefined);
}));

test('completed dialogs count down independently and close exactly once after five seconds',t=>withDocument(()=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const first=new Element('root'),second=new Element('root'),closed=[];
 const renderA=mountSuggestedActions(first,data=>closed.push(['a',data]),()=>{});
 const renderB=mountSuggestedActions(second,data=>closed.push(['b',data]),()=>{});
 const complete=(id,generation)=>({...branchState(),actionGeneration:generation,action:{id,siteID:'site',kind:'update',status:'complete',message:'Updated'}});
 renderA(complete('a',1));
 assert.equal(classNode(first,'action-auto-countdown').checked,true);
 assert.equal(classNode(first,'suggestion-footer').children.includes(classNode(first,'action-countdown')),true);
 assert.equal(classNode(first,'action-countdown-text').textContent,'Auto closing in 5 seconds.');
 t.mock.timers.tick(2000);
 assert.equal(classNode(first,'action-countdown-text').textContent,'Auto closing in 3 seconds.');
 renderB(complete('b',2));
 renderA({...complete('a',1),sites:[{...branchState().sites[0],git:{branch:'develop',changes:1}}]});
 t.mock.timers.tick(2999);assert.deepEqual(closed,[]);
 t.mock.timers.tick(1);assert.deepEqual(closed,[['a',{generation:1}]]);
 t.mock.timers.tick(2000);assert.deepEqual(closed,[['a',{generation:1}],['b',{generation:2}]]);
 t.mock.timers.tick(10000);assert.equal(closed.length,2);
}));

test('Escape stops only its completed dialog countdown and snapshots do not restart it',t=>withDocument(()=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const root=new Element('root'),other=new Element('root'),closed=[];
 const render=mountSuggestedActions(root,()=>closed.push('stopped'),()=>{});
 const renderOther=mountSuggestedActions(other,()=>closed.push('other'),()=>{});
 const state={...branchState(),action:{id:'one',siteID:'site',kind:'update',status:'complete'}};
 render(state);renderOther(state);t.mock.timers.tick(4000);render.escape();
 assert.equal(classNode(root,'action-countdown-text').textContent,'Auto closing stopped.');
 assert.equal(classNode(root,'action-auto-countdown').checked,false);
 render({...state,sites:[{...state.sites[0],git:{branch:'develop',changes:2}}]});
 render.escape();t.mock.timers.tick(20000);assert.deepEqual(closed,['other']);
 const checkbox=classNode(root,'action-auto-countdown');checkbox.checked=true;checkbox.onchange();
 assert.equal(classNode(root,'action-countdown-text').textContent,'Auto closing in 5 seconds.');
 t.mock.timers.tick(4000);assert.deepEqual(closed,['other']);
 checkbox.checked=false;checkbox.onchange();
 assert.equal(classNode(root,'action-countdown-text').textContent,'Auto closing stopped.');
 t.mock.timers.tick(10000);assert.deepEqual(closed,['other']);
 checkbox.checked=true;checkbox.onchange();t.mock.timers.tick(4999);assert.deepEqual(closed,['other']);
 t.mock.timers.tick(1);assert.deepEqual(closed,['other','stopped']);
}));

test('new operations replace old countdowns; failures and running actions never auto-close',t=>withDocument(()=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const root=new Element('root'),closed=[],render=mountSuggestedActions(root,()=>closed.push('close'),()=>{});
 const state=branchState(),result=status=>({...state,action:{id:'one',siteID:'site',kind:'update',status,plan:status==='ready'?{...switchPlan(),kind:'update'}:undefined}});
 render(result('complete'));t.mock.timers.tick(3000);
 for(const status of ['preparing','ready','running','failed']) {
  render(result(status));if(status==='running')render.escape();
  assert.equal(classNode(root,'action-countdown').hidden,status!=='ready');
  t.mock.timers.tick(10000);assert.deepEqual(closed,[]);
 }
 render(result('complete'));render.escape();
 render({...result('complete'),action:{...result('complete').action,id:'two'}});
 t.mock.timers.tick(4999);assert.deepEqual(closed,[]);
 t.mock.timers.tick(1);assert.deepEqual(closed,['close']);
}));

test('manual dismissal and document disposal clear timers; Escape still cancels pending confirmation',t=>withDocument(()=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const root=new Element('root'),closed=[],render=mountSuggestedActions(root,()=>closed.push('close'),()=>{});
 const complete={...branchState(),action:{id:'one',siteID:'site',kind:'update',status:'complete'}};
 render(complete);nodes(root).find(n=>n.textContent==='Done').onclick();
 t.mock.timers.tick(10000);assert.deepEqual(closed,['close']);
 render({...complete,action:{...complete.action,id:'two'}});render.dispose();
 t.mock.timers.tick(10000);assert.deepEqual(closed,['close']);
 const pending=mountSuggestedActions(new Element('root'),()=>closed.push('close'),()=>{});
 pending(branchState());pending.escape();assert.deepEqual(closed,['close','close']);
}));

const updateState=(id='update-token',generation=1)=>({...branchState(),actionGeneration:generation,
 action:{id,siteID:'site',kind:'update',status:'ready',plan:{...switchPlan(),id,kind:'update',target:'origin/feature'}}});

test('checked updates start once after five seconds and completion gets a fresh Done countdown',t=>withDocument(()=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const root=new Element('root'),calls=[],closed=[],render=mountSuggestedActions(root,data=>closed.push(data),(...args)=>calls.push(args));
 const ready=updateState();
 render({...ready,action:{...ready.action,status:'preparing',plan:undefined}});
 t.mock.timers.tick(10000);assert.deepEqual(calls,[]);
 assert.equal(classNode(root,'action-countdown').hidden,true);
 render(ready);
 assert.equal(classNode(root,'action-countdown-text').textContent,'Auto updating in 5 seconds.');
 assert.equal(classNode(root,'action-auto-countdown').checked,true);
 t.mock.timers.tick(3000);
 render({...ready,action:{...ready.action,message:'Refreshed'},sites:[{...ready.sites[0],path:'/tmp/renamed'}]});
 assert.equal(classNode(root,'action-countdown-text').textContent,'Auto updating in 2 seconds.');
 t.mock.timers.tick(1999);assert.deepEqual(calls,[]);
 t.mock.timers.tick(1);assert.deepEqual(calls,[['action-confirm','update-token']]);
 assert.equal(classNode(root,'suggestion-primary').disabled,true);
 render({...ready,action:{...ready.action,message:'Another snapshot'}});
 classNode(root,'suggestion-primary').onclick();render.escape();
 t.mock.timers.tick(10000);assert.equal(calls.length,1);assert.deepEqual(closed,[]);
 render({...ready,action:{...ready.action,status:'running',plan:undefined}});
 assert.equal(classNode(root,'action-countdown').hidden,true);
 t.mock.timers.tick(10000);assert.deepEqual(closed,[]);
 render({...ready,action:{...ready.action,status:'complete',plan:undefined}});
 assert.equal(classNode(root,'action-countdown-text').textContent,'Auto closing in 5 seconds.');
 assert.ok(nodes(root).some(n=>n.textContent==='Done'&&!n.disabled));
 t.mock.timers.tick(4999);assert.deepEqual(closed,[]);
 t.mock.timers.tick(1);assert.deepEqual(closed,[{generation:1}]);
}));

test('update countdowns pause and restart independently; a manual start cancels the timer',t=>withDocument(()=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const root=new Element('root'),other=new Element('root'),calls=[],closed=[];
 const render=mountSuggestedActions(root,()=>closed.push('close'),(...args)=>calls.push(args));
 const renderOther=mountSuggestedActions(other,()=>{},(...args)=>calls.push(args));
 const ready=updateState('paused');render(ready);renderOther(updateState('other'));
 t.mock.timers.tick(2000);render.escape();
 assert.equal(classNode(root,'action-countdown-text').textContent,'Auto updating stopped.');
 const checkbox=classNode(root,'action-auto-countdown');assert.equal(checkbox.checked,false);
 render({...ready,action:{...ready.action,message:'Refreshed'}});
 t.mock.timers.tick(10000);assert.deepEqual(calls,[['action-confirm','other']]);assert.deepEqual(closed,[]);
 checkbox.checked=true;checkbox.onchange();
 t.mock.timers.tick(4000);assert.equal(calls.length,1);
 checkbox.checked=false;checkbox.onchange();t.mock.timers.tick(10000);assert.equal(calls.length,1);
 checkbox.checked=true;checkbox.onchange();
 assert.equal(classNode(root,'action-countdown-text').textContent,'Auto updating in 5 seconds.');
 t.mock.timers.tick(2000);classNode(root,'suggestion-primary').onclick();
 t.mock.timers.tick(10000);assert.deepEqual(calls,[['action-confirm','other'],['action-confirm','paused']]);
}));

test('new plans and generations replace update timers; cancel, disposal and failures prevent a start',t=>withDocument(()=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const root=new Element('root'),calls=[],closed=[],render=mountSuggestedActions(root,data=>closed.push(data),(...args)=>calls.push(args));
 render(updateState('old'));t.mock.timers.tick(4000);render(updateState('new'));
 t.mock.timers.tick(4000);assert.deepEqual(calls,[]);
 render(updateState('new',2));t.mock.timers.tick(4999);assert.deepEqual(calls,[]);
 t.mock.timers.tick(1);assert.deepEqual(calls,[['action-confirm','new']]);
 for(const status of ['failed','running','preparing']) {
  render(updateState(status));t.mock.timers.tick(4000);
  render({...updateState(status),action:{siteID:'site',kind:'update',status}});
  t.mock.timers.tick(10000);assert.equal(calls.length,1);
 }
 render(updateState('cancel'));nodes(root).find(n=>n.textContent==='Cancel').onclick();
 t.mock.timers.tick(10000);assert.equal(calls.length,1);assert.deepEqual(closed,[{generation:1}]);
 render(updateState('dispose'));render.dispose();render(updateState('after-disposal'));
 t.mock.timers.tick(10000);assert.equal(calls.length,1);
}));

test('only ready fast-forward updates start automatically',t=>withDocument(()=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const root=new Element('root'),calls=[],render=mountSuggestedActions(root,()=>{},(...args)=>calls.push(args));
 for(const kind of ['push','publish','rebase','rebase-push','replace','switch','merged']) {
  const ready=updateState(kind);ready.action.kind=ready.action.plan.kind=kind;
  render(ready);assert.equal(classNode(root,'action-countdown').hidden,true);
  t.mock.timers.tick(10000);assert.deepEqual(calls,[]);
 }
 const ready=updateState();delete ready.action.plan.id;
 render(ready);t.mock.timers.tick(10000);assert.deepEqual(calls,[]);
 assert.equal(classNode(root,'action-countdown').hidden,true);
}));

test('failed automatic confirmation delivery stops the timer and allows manual retry after a snapshot',async t=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const previous=globalThis.document;globalThis.document={createElement:tag=>new Element(tag)};
 try {
  const root=new Element('root'),calls=[];let finish;
  const render=mountSuggestedActions(root,()=>{},(...args)=>{calls.push(args);return new Promise(resolve=>{finish=resolve;});});
  const ready=updateState();render(ready);t.mock.timers.tick(5000);
  render({...ready,action:{...ready.action,message:'Refreshed while awaiting acknowledgement'}});
  assert.equal(classNode(root,'suggestion-primary').disabled,true);
  finish(false);await Promise.resolve();await Promise.resolve();
  assert.equal(classNode(root,'action-countdown-text').textContent,'Auto updating stopped.');
  assert.equal(classNode(root,'action-auto-countdown').checked,false);
  assert.equal(classNode(root,'suggestion-primary').disabled,false);
  t.mock.timers.tick(20000);assert.equal(calls.length,1);
  const retry=classNode(root,'suggestion-primary').onclick();assert.equal(calls.length,2);
  render(updateState('new-plan',2));finish(false);await retry;
  assert.equal(classNode(root,'action-countdown-text').textContent,'Auto updating in 5 seconds.');
  t.mock.timers.tick(5000);assert.deepEqual(calls[2],['action-confirm','new-plan']);
  render.dispose();
 } finally {globalThis.document=previous;}
});

test('failed cancellation leaves an update paused and available for an explicit start',async t=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
 const previous=globalThis.document;globalThis.document={createElement:tag=>new Element(tag)};
 try {
  const root=new Element('root'),calls=[];let finish;
  const render=mountSuggestedActions(root,()=>new Promise(resolve=>{finish=resolve;}),(...args)=>calls.push(args));
  const ready=updateState();render(ready);t.mock.timers.tick(4000);
  const cancelling=nodes(root).find(n=>n.textContent==='Cancel').onclick();
  render({...ready,action:{...ready.action,message:'Refreshed'}});
  finish(false);await cancelling;t.mock.timers.tick(10000);
  assert.deepEqual(calls,[]);
  assert.equal(classNode(root,'action-countdown-text').textContent,'Auto updating stopped.');
  assert.equal(classNode(root,'suggestion-primary').disabled,false);
  classNode(root,'suggestion-primary').onclick();assert.deepEqual(calls,[['action-confirm','update-token']]);
 } finally {globalThis.document=previous;}
});

test('review: reload after Escape keeps fast-forward paused', t => withSessionStorage(() => withDocument(() => {
  t.mock.timers.enable({apis:['setTimeout','Date'], now:1000});
  const events = [];
  const mount = () => mountSuggestedActions(new Element('root'), () => {}, (...args) => events.push(args));
  const ready = updateState('paused');
  const first = mount();
  first(ready);
  first.escape();
  first.dispose();
  const second = mount();
  second(ready);
  t.mock.timers.tick(5001);
  assert.deepEqual(events.filter(([op]) => op === 'action-confirm'), []);
  second.dispose();
})));

test('a reloaded page does not restart a stopped update countdown',t=>withSessionStorage(()=>withDocument(()=>{
 t.mock.timers.enable({apis:['setTimeout','Date'],now:1000});
  const calls=[],mount=()=>mountSuggestedActions(new Element('root'),()=>{},(...args)=>{calls.push(args);return true;});
  const first=mount();first(updateState('reloaded'));first.escape();first.dispose();
  const second=mount();second(updateState('reloaded'));t.mock.timers.tick(20000);assert.deepEqual(calls,[]);
  second(updateState('next plan'));t.mock.timers.tick(5001);assert.deepEqual(calls,[['action-confirm','next plan']]);second.dispose();
})));

test('confirmations disclose force pushes, skipped hooks and an unverified base',()=>withDocument(()=>{
 const shown=(kind,patch)=>{
  const root=new Element('root'),render=mountSuggestedActions(root,()=>{},()=>true);
  const plan={id:'p',kind,branch:'feature',target:'origin/feature',publishBase:'main',head:'head12345',targetHead:'target123',commits:1,...patch};
  render({...branchState(),action:{siteID:'site',kind,status:'ready',plan}});const text=nodes(root).map(n=>n.textContent).join('\n');render.dispose();return text;
 };
 for(const kind of ['publish','rebase-push'])assert.match(shown(kind,{}),/force push/);
 assert.doesNotMatch(shown('push',{}),/pre-push hook|GitHub could not be checked/);
 for(const kind of ['push','publish','rebase-push'])assert.match(shown(kind,{skipsPrePush:true}),/pre-push hook/);
 assert.match(shown('rebase-push',{baseUnverified:true}),/GitHub could not be checked/);
}));
