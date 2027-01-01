import { prDescription, prTagTone } from './pr-status.js';
// Delivery failures and missing acknowledgements must leave a retry available.
async function recoverRequest(send, restore) {
  try { if (await send() !== false) return; } catch { /* The bridge displays the error. */ }
  restore();
}

function localWarning(git, operation) {
  if (git.localNote) return `Local status is unavailable. Check the checkout before ${operation}.`;
  if (git.conflicts) return `Resolve the local conflicts before ${operation}.`;
  if (git.changes) return `Commit or stash your local edits before ${operation}.`;
  return '';
}

export function rebasedPublishWarning(git) {
  return localWarning(git, 'pushing this rebased branch') || (!git.head || !git.branch ? 'Local branch status is unavailable. Refresh the Site.' : '') ||
    (!git.pushTarget || git.isMainBranch || git.canReplaceRemote ? 'The remote destination or history needs manual review with Claude or Astra.' : '');
}

export function postMergeSuggestion(site) {
  if (!site?.git.mergedPR) return null;
  const git = site.git;
  // A reused branch name is history, not a completed development context.
  if (!git.mergedPR.sameHead || !git.mergedPR.base || git.mergedPR.base === git.branch || git.isMainBranch || localWarning(git, 'returning to the PR target branch')) return null;
  return {kind: 'merged', branch: git.branch, target: git.mergedPR.base, number: git.mergedPR.number,
    title: `Return to ${git.mergedPR.base}`,
    canDelete: true, blocked: false, warning: ''};
}

export function siteSuggestions(site) {
  if (!site?.git) return [];
  const merged = postMergeSuggestion(site);
  if (merged) return [merged];
  if (site.git.canReplaceRemote && site.git.tracking) {
    const warning = localWarning(site.git, 'replacing this branch');
    return [{kind:'replace',branch:site.git.branch,target:site.git.tracking,
      title:`Replace ${site.git.branch} with ${site.git.tracking}`,
      status:'Remote history was rewritten; this local tip was previously published.',
      warning,blocked:!!warning}];
  }
  if (site.git.rebased) {
    if (!site.git.pushTarget) return [];
    const warning = rebasedPublishWarning(site.git);
    return [{kind:'publish',branch:site.git.branch,target:site.git.pushTarget,
      title:'Push rebased branch',status:'Check the latest remote history for conflicts before publishing.',
      warning,blocked:!!warning}];
  }
  const git = site.git, suggestions = [];
  if (git.ahead > 0 && git.behind === 0 && git.pushTarget && !git.rewritten) {
    suggestions.push({kind: 'push', branch: git.branch, target: git.pushTarget,
      title: `Push ${git.ahead} ${git.ahead === 1 ? 'commit' : 'commits'} to ${git.pushTarget}`,
      status: `${git.ahead} ${git.ahead === 1 ? 'commit' : 'commits'} ready to push. Local edits stay on your computer.`,
      warning: localWarning({...git,changes:0}, 'pushing'),
      blocked: !!git.localNote || !!git.conflicts});
  }
  if (git.behind > 0 && git.tracking) {
    const warning = localWarning(git, 'updating this branch');
    const diverged = git.ahead > 0 || !!git.rewritten;
    suggestions.push({kind: 'update', branch: git.branch, target: git.tracking,
      title: `Update ${git.branch} from ${git.tracking}`,
      status: `${git.behind} ${diverged ? 'remote-only' : 'incoming'} ${git.behind === 1 ? 'commit' : 'commits'}`,
      warning: warning || (diverged ? 'This branch has commits on both sides or rewritten history. Resolve it in your Git tool before updating.' : ''),
      blocked: !!warning || diverged});
  }
  if (git.base?.behind > 0 && !git.isMainBranch) {
    const warning = localWarning(git, 'rebasing');
    const needsUpdate = git.behind > 0 && git.tracking !== git.base.tracking;
    suggestions.push({kind: 'rebase-push', branch: git.branch, target: git.base.branch, tracking: git.base.tracking,
      title: `Rebase onto ${git.base.branch} and push`,
      status: `${git.base.branch} · ${git.base.behind} newer ${git.base.behind === 1 ? 'commit' : 'commits'}`,
      warning: warning || (needsUpdate ? 'Update this branch from its own remote first, then check the rebase.' : !git.pushTarget ? 'Rebase and push manually with Claude or Astra: a matching origin upstream is required.' : git.base.note || ''),
      blocked: !!warning || needsUpdate || !git.pushTarget});
  }
  return suggestions;
}

const returnsToBranch = kind => kind === 'merged' || kind === 'approved' || kind === 'synced' || kind === 'merge-pr';

export function suggestionSteps(suggestion, deleteBranch) {
  if (suggestion.kind === 'merge-pr') return [
    `${suggestion.pinnedPR.unreviewed ? 'Recheck that no review is required, no changes are requested and checks pass' : 'Recheck approval and passing checks'}, then merge PR #${suggestion.pinnedPR.number} into ${suggestion.target} on GitHub using ${suggestion.mergeMethod === 'squash' ? 'squash and merge' : suggestion.mergeMethod === 'rebase' ? 'rebase and merge' : 'a merge commit'}.`,
    suggestion.replaceDefault ? `Fetch the merged ${suggestion.target}, preserve its current local tip in a recovery reference, then replace the local branch and switch to it.` :
      `Fetch the merged ${suggestion.target}, switch to it, and fast-forward the local branch.`,
    `Delete local branch ${suggestion.branch} only after the return succeeds. Keep its commits in a recovery reference.`,
  ];
  if (suggestion.kind === 'rebase-push') return [`Rebase ${suggestion.branch} onto the latest ${suggestion.publishBase || suggestion.target}, then push the branch.`, 'Stop if either branch changes. Keep recovery copies of the original commits.'];
  if (suggestion.kind === 'publish') return [
    `Fetch the branch and latest ${suggestion.publishBase || 'base branch'}. Test the remote rebase and verify its commits are preserved locally.`,
    'Repeat the checks. Stop on conflicts or unverified history and resolve these manually with Claude or Astra.',
    `Push to ${suggestion.target} using force-with-lease tied to its exact confirmed commit. Keep a local recovery copy.`,
    'Keep local files unchanged. Never retry automatically or overwrite newer remote work.',
  ];
  if (suggestion.kind === 'switch') return [
    'Check that the checkout has no local changes or untracked files. Stop if the checkout or target branch has changed.',
    suggestion.createTarget ? `Create local branch ${suggestion.target} from ${suggestion.remoteTarget} and switch to it.` :
      suggestion.updateTarget ? `Switch to ${suggestion.target} and fast-forward it to the confirmed ${suggestion.remoteTarget} commit.` :
      `Switch to existing local branch ${suggestion.target} at its current commit.`,
    `Keep local branch ${suggestion.branch}. Nothing is stashed, reset, or pushed automatically.`,
  ];
  if (suggestion.kind === 'replace') return [
    `Fetch ${suggestion.target} and verify that the exact local tip was previously recorded on that upstream.`,
    'Stop if there are local edits, untracked files, unverified local commits, or changes since this confirmation.',
    `Preserve the old commits in a recovery reference, then replace ${suggestion.branch} with the confirmed remote history.`,
    'Keep the branch name and tracking settings. Nothing is pushed.',
  ];
  if (suggestion.kind === 'push') return [
    `Fetch ${suggestion.target} and verify it has no incoming commits.`,
    `Push the confirmed commits from ${suggestion.branch} to ${suggestion.target}. Stop if the remote has changed.`,
    'Keep local files and branch unchanged. Never force-push or publish other branches or tags.',
  ];
  if (suggestion.kind === 'update') return [
    'Require a clean checkout, then fetch the latest commits from the remote.',
    `Fast-forward ${suggestion.branch} to ${suggestion.target}. Stop if the branches have diverged.`,
    'Keep all local work. Do not reset, stash, or push automatically.',
  ];
  if (suggestion.kind === 'rebase') return [
    `Fetch ${suggestion.tracking} and check the complete rebase in a temporary checkout.`,
    'Repeat the conflict check against the confirmed commits. Stop for manual rebase and push with Claude or Astra if conflicts are found.',
    `Rebase ${suggestion.branch} onto the checked base commit, preserving merges. Stop if the checkout or remote changes.`,
    'Do not push automatically. Previously pushed commits may need a separately confirmed force-with-lease push.',
  ];
  return [
    suggestion.kind === 'approved' ? `Verify that PR #${suggestion.pinnedPR.number} is still open and approved and that its remote branch matches your local commit.` :
      suggestion.kind === 'synced' ? `Verify that the published upstream still points to the same commit as ${suggestion.branch}.` :
      'Check that local work is saved and refresh the remote status.',
    suggestion.replaceDefault ? `Preserve the current ${suggestion.target} tip in a recovery reference, then replace ${suggestion.target} with the confirmed ${suggestion.remoteTarget} version and switch to it.` :
      `Switch to ${suggestion.target} and fast-forward it to the confirmed remote version.`,
    deleteBranch ? `Delete local branch ${suggestion.branch} after the switch succeeds.` : `Keep local branch ${suggestion.branch}.`,
  ];
}

export function actionLabels(plan, status = 'ready') {
  const labels = {
    switch: {ready:'Confirm branch switch',preparing:'Checking branch switch…',running:'Switching branch…',complete:'Branch switched',failed:'Branch switch stopped',button:`Switch to ${plan.target || 'branch'}`},
    replace: {ready:'Confirm branch replacement',preparing:'Checking branch replacement…',running:'Replacing branch…',complete:'Branch replaced',failed:'Branch replacement stopped',button:'Replace branch'},
    push: {ready:'Confirm push',preparing:'Checking push…',running:'Pushing commits…',complete:'Commits pushed',failed:'Push stopped',button:`Push ${plan.commits} ${plan.commits === 1 ? 'commit' : 'commits'}`},
    publish: {ready:'Push rebased branch',preparing:'Checking rebased branch…',running:'Pushing rebased branch…',complete:'Rebased branch pushed',failed:'Rebased push stopped',button:'Push rebased branch'},
    'rebase-push': {ready:'Rebase and push',preparing:'Checking rebase and push…',running:'Rebasing and pushing…',complete:'Branch rebased and pushed',failed:'Rebase and push stopped',button:'Rebase and push'},
    update: {ready:'Confirm branch update',preparing:'Checking branch update…',running:'Updating branch…',complete:'Branch updated',failed:'Branch update stopped',button:'Update branch'},
    rebase: {ready:'Confirm rebase',preparing:'Checking rebase…',running:'Rebasing branch…',complete:'Branch rebased',failed:'Rebase stopped',button:'Rebase branch'},
    'merge-pr': {ready:'Confirm PR merge and return',preparing:'Checking PR merge…',running:'Merging PR and returning…',complete:'PR merged and branch returned',failed:'PR merge and return stopped',button:`Merge & return to ${plan.target || 'PR target branch'}`},
    return: {ready:`Confirm return to ${plan.target || 'PR target branch'}`,preparing:`Checking return to ${plan.target || 'PR target branch'}…`,running:`Returning to ${plan.target || 'PR target branch'}…`,complete:`Returned to ${plan.target || 'PR target branch'}`,failed:'Branch return stopped',button:`Return to ${plan.target}${plan.deleteBranch ? ' & delete branch' : ''}`},
  };
  const label = labels[plan.kind === 'merge-pr' ? plan.kind : returnsToBranch(plan.kind) ? 'return' : plan.kind] || labels.return;
  return {title:label[status] || label.ready,button:label.button};
}

// Best available action goes on the right; prerequisites outrank publishing.
export function recommendedActions(suggestions) {
  const priority = {merged:0, replace:1, update:2, rebase:3, 'rebase-push':3, push:4, publish:4};
  return [...suggestions].sort((a,b) => Number(!!a.blocked)-Number(!!b.blocked) ||
    (priority[a.kind] ?? 99)-(priority[b.kind] ?? 99)).slice(0,3).reverse();
}

export function suggestionButtonLabel(suggestion, git) {
  if (suggestion.kind === 'replace') return 'Replace from remote';
  if (suggestion.kind === 'publish') return 'Push rebased branch';
  if (suggestion.kind === 'push') return `Push ${git.ahead} ${git.ahead === 1 ? 'commit' : 'commits'}`;
  if (suggestion.kind === 'update') return `Update ${suggestion.branch}`;
  if (suggestion.kind === 'rebase-push') return 'Rebase and push';
  if (suggestion.kind === 'rebase') return `Rebase onto ${suggestion.target}`;
  return `Return to ${suggestion.target}`;
}

// The Changes window opens the branch chooser or prepares another action.
// Selecting a branch only prepares a plan. Applying it requires confirmation.
export function mountSuggestedActions(root, close, actionEvent) {
  const el = (tag, cls, text) => {
    const node = document.createElement(tag); node.className = cls;
    if (text !== undefined) node.textContent = text;
    return node;
  };
  const chrome = el('header', 'dialog-chrome');
  const dismiss = el('button', 'dialog-close', '×');
  dismiss.type = 'button'; dismiss.title = 'Cancel';
  dismiss.setAttribute('aria-label', 'Cancel action'); dismiss.onclick = close;
  chrome.append(dismiss);
  const heading = el('h2', 'confirmation-title');
  const context = el('p', 'help copyable');
  const chooser = el('section', 'branch-chooser'); chooser.hidden = true;
  const searchLabel = el('label', 'branch-search', 'Find a branch');
  const search = el('input', ''); search.type = 'search'; search.placeholder = 'Branch name'; search.value = '';
  search.setAttribute('aria-label', 'Find a branch'); searchLabel.append(search);
  const choices = el('div', 'branch-options');
  const empty = el('p', 'branch-empty', 'No matching branches.'); empty.hidden = true;
  const discovery = el('p', 'branch-discovery-note help copyable');
  chooser.append(searchLabel, choices, empty, discovery);
  const plan = el('section', 'suggestion-plan');
  const confirmationDetails = el('details', 'action-details confirmation-details');
  const detailsSummary = el('summary', '', 'Show details');
  confirmationDetails.append(detailsSummary);
  confirmationDetails.ontoggle = () => { detailsSummary.textContent = confirmationDetails.open ? 'Hide details' : 'Show details'; };
  let detailsIdentity = '';
  const deletion = el('label', 'suggestion-delete');
  const checkbox = el('input', ''); checkbox.type = 'checkbox';
  const deleteText = el('span', ''); deletion.append(checkbox, deleteText);
  const remoteOption = el('label', 'suggestion-delete branch-remote-option'); remoteOption.hidden = true;
  const remoteCheckbox = el('input', 'branch-remote-checkbox'); remoteCheckbox.type = 'checkbox';
  const remoteText = el('span', ''); remoteOption.append(remoteCheckbox, remoteText);
  const mergeOption = el('label', 'merge-option'); mergeOption.hidden = true;
  mergeOption.title = 'Your choice is remembered for future merge dialogs.';
  const mergeMethod = el('select', 'merge-method'); mergeMethod.setAttribute('aria-label', 'Merge method');
  mergeOption.append(el('span', '', 'Merge method'), mergeMethod);
  const preview = el('p', 'suggestion-preview');
  const countdown = el('label', 'action-countdown help'); countdown.hidden = true;
  const autoCountdown = el('input', 'action-auto-countdown'); autoCountdown.type = 'checkbox'; autoCountdown.disabled = true;
  const countdownText = el('span', 'action-countdown-text'); countdownText.setAttribute('role', 'status');
  countdown.append(autoCountdown, countdownText);
  const footer = el('div', 'suggestion-footer');
  const back = el('button', 'branch-back', 'Choose another branch'); back.type = 'button'; back.hidden = true;
  const cancel = el('button', '', 'Cancel'); cancel.type = 'button'; cancel.onclick = close;
  const next = el('button', 'suggestion-primary'); next.type = 'button';
  footer.append(back, countdown, cancel, next); root.append(chrome, heading, context, chooser, plan, deletion, remoteOption, mergeOption, preview, footer);
  let current = null, identity = '', choicesIdentity = '', chooserContext = '', preparingChoice = false;
  let countdownIdentity = '', countdownMode = '', timer = null, deadline = 0, countdownStopped = false;
  let closing = false, generation = 0, confirming = '', disposed = false;
  let preparingMergeMethod = '';
  const confirmationKey = action => action?.status === 'ready' && action.plan?.id ? JSON.stringify([generation, action.siteID, action.plan.id]) : '';
  const countdownVerb = () => countdownMode === 'update' ? 'updating' : 'closing';
  // A reloaded page must not restart a countdown that the user stopped. Each
  // checked plan therefore starts one countdown, however often it is shown.
  const countdownStorage = 'devjay-action-countdown';
  const startsCountdown = id => {
    const plan = `${generation}:${id}`;
    try {
      if (sessionStorage.getItem(countdownStorage) === plan) return false;
      sessionStorage.setItem(countdownStorage, plan);
    } catch { /* Without storage the page cannot tell; its first countdown runs. */ }
    return true;
  };
  const clearCountdown = () => { clearTimeout(timer); timer = null; };
  const stopCountdown = () => {
    clearCountdown(); countdownStopped = true; autoCountdown.checked = false;
    countdownText.textContent = `Auto ${countdownVerb()} stopped.`;
  };
  const closeDialog = () => {
    if (disposed || closing || confirming || current?.status === 'running') return;
    closing = true; clearCountdown();
    const closingGeneration = generation;
    return recoverRequest(() => close({generation}), () => {
      if (generation === closingGeneration) {
        closing = false;
        next.disabled = !!preparingMergeMethod;
        if (countdownIdentity) stopCountdown();
      }
    });
  };
  dismiss.onclick = cancel.onclick = closeDialog;
  const tickCountdown = () => {
    if (disposed || !countdownIdentity || countdownStopped || closing || confirming) return;
    const seconds = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
    if (!seconds) {
      if (countdownMode === 'update') next.onclick();
      else closeDialog();
      return;
    }
    countdownText.textContent = `Auto ${countdownVerb()} in ${seconds} ${seconds === 1 ? 'second' : 'seconds'}.`;
    timer = setTimeout(tickCountdown, Math.min(1000, deadline - Date.now()));
  };
  const updateCountdown = action => {
    // Only a checked fast-forward plan may start automatically. Rewrites,
    // publication, branch switching and deletion still require a button click.
    const mode = action?.status === 'complete' ? 'close' :
      confirmationKey(action) && action.plan.kind === 'update' ? 'update' : '';
    const key = mode ? JSON.stringify([generation, action.siteID, mode, mode === 'update' ? action.plan.id : action.id || action]) : '';
    if (key === countdownIdentity) return;
    clearCountdown(); countdownIdentity = key; countdownMode = mode; countdownStopped = false; closing = false;
    countdown.hidden = !key;
    autoCountdown.disabled = !key; autoCountdown.checked = !!key;
    if (!key) return;
    if (mode === 'update' && !startsCountdown(action.plan.id)) { stopCountdown(); return; }
    deadline = Date.now() + 5000; tickCountdown();
  };
  autoCountdown.onchange = () => {
    if (disposed || autoCountdown.disabled || !countdownIdentity || closing || confirming) return;
    if (!autoCountdown.checked) { stopCountdown(); return; }
    clearCountdown(); countdownStopped = false;
    deadline = Date.now() + 5000; tickCountdown();
  };
  const publishNotes = p => [
    p.baseUnverified && el('p', 'warning', `GitHub could not be checked. If an open pull request merges into another branch than ${p.publishBase || p.target}, cancel and try again later.`),
    p.skipsPrePush && el('p', 'warning', 'This repository has a pre-push hook. DevJay does not run it, so its checks are skipped.'),
  ].filter(Boolean);
  let branchRows = [];
  const filterBranches = () => {
    const query = search.value.trim().toLocaleLowerCase();
    let visible = 0;
    for (const {button, choice} of branchRows) {
      button.hidden = !`${choice.name} ${choice.remote || ''} ${(choice.pullRequests || []).map(prDescription).join(' ')}`.toLocaleLowerCase().includes(query);
      button.disabled = !!choice.current || preparingChoice;
      if (!button.hidden) visible++;
    }
    search.disabled = preparingChoice;
    empty.hidden = visible > 0;
  };
  search.oninput = filterBranches;
  const switchRequest = (pending, target, updateTarget) => ({siteID:pending.siteID,kind:'switch',
    branch:pending.plan?.branch || pending.currentBranch,head:pending.plan?.head || pending.currentHead,
    targetBranch:target.name,targetRemote:target.remote || '',updateTarget});
  next.onclick = () => {
    if (disposed || closing || confirming || next.disabled || !confirmationKey(current)) return;
    next.disabled = remoteCheckbox.disabled = mergeMethod.disabled = back.disabled = true;
    cancel.disabled = dismiss.disabled = true;
    const pending = current, pendingKey = confirming = confirmationKey(current);
    clearCountdown();
    if (countdownMode === 'update') {
      autoCountdown.disabled = true;
      countdownText.textContent = 'Starting update…';
    }
    return recoverRequest(() => actionEvent('action-confirm', pending.plan.id), () => {
      if (!disposed && confirming === pendingKey && confirmationKey(current) === pendingKey) {
        confirming = ''; next.disabled = back.disabled = cancel.disabled = dismiss.disabled = false;
        remoteCheckbox.disabled = remoteOption.hidden;
        mergeMethod.disabled = mergeOption.hidden;
        if (countdownMode === 'update') { stopCountdown(); autoCountdown.disabled = false; }
      }
    });
  };
  mergeMethod.onchange = () => {
    if (disposed || mergeMethod.disabled || mergeOption.hidden || current?.status !== 'ready' || current.plan?.kind !== 'merge-pr') return;
    const pending = current, pendingKey = preparingMergeMethod = confirmationKey(current);
    mergeMethod.disabled = next.disabled = true;
    return recoverRequest(() => actionEvent('action-prepare', {siteID:pending.siteID,kind:'merge-pr',branch:pending.plan.branch,
      head:pending.plan.head,targetBranch:pending.plan.target,deleteBranch:true,mergeMethod:mergeMethod.value}), () => {
      if (!disposed && preparingMergeMethod === pendingKey && confirmationKey(current) === pendingKey) {
        preparingMergeMethod = ''; mergeMethod.disabled = next.disabled = false; mergeMethod.value = pending.plan.mergeMethod;
      }
    });
  };
  checkbox.onchange = () => {
    if (checkbox.disabled || current?.status !== 'ready' || !returnsToBranch(current.plan?.kind)) return;
    checkbox.disabled = next.disabled = true;
    const pending = current;
    return recoverRequest(() => actionEvent('action-prepare', {siteID:pending.siteID,kind:pending.plan.kind,branch:pending.plan.branch,
      head:pending.plan.head,targetBranch:pending.plan.target,deleteBranch:checkbox.checked}), () => {
        if (current === pending) { checkbox.disabled = next.disabled = false; checkbox.checked = !!pending.plan.deleteBranch; }
      });
  };
  remoteCheckbox.onchange = () => {
    if (remoteCheckbox.disabled || current?.status !== 'ready' || current.plan?.kind !== 'switch' || remoteOption.hidden) return;
    remoteCheckbox.disabled = next.disabled = back.disabled = true;
    const pending = current;
    return recoverRequest(() => actionEvent('action-prepare', switchRequest(pending,
      {name:pending.plan.target,remote:pending.plan.targetRemote}, remoteCheckbox.checked)), () => {
      if (current === pending) { remoteCheckbox.disabled = next.disabled = back.disabled = false; remoteCheckbox.checked = !!pending.plan.updateTarget; }
    });
  };
  back.onclick = () => {
    if (back.hidden || back.disabled || !['ready','failed'].includes(current?.status)) return;
    const pending = current;
    back.disabled = next.disabled = remoteCheckbox.disabled = true;
    return recoverRequest(() => actionEvent('branches-open', {siteID:pending.siteID}), () => {
      if (current === pending) { back.disabled = next.disabled = false; remoteCheckbox.disabled = remoteOption.hidden; }
    });
  };
  const render = state => {
    if (disposed) return;
    const nextGeneration = state.actionGeneration || 0;
    if (generation !== nextGeneration) closing = false;
    generation = nextGeneration;
    const action = state.action?.siteID === state.suggestedSite ? state.action : null;
    const site = state.sites.find(s => s.id === state.suggestedSite);
    const key = JSON.stringify([generation, action, site?.path, site?.git.changes, site?.git.conflicts]);
    if (key === identity) return;
    identity = key; current = action;
    if (confirming !== confirmationKey(action)) confirming = '';
    if (preparingMergeMethod !== confirmationKey(action)) preparingMergeMethod = '';
    updateCountdown(action);
    const p = action?.plan;
    const kind = p?.kind || action?.kind;
    const labels = actionLabels(p || {kind, target:action?.target}, action?.status);
    const compact = kind === 'rebase-push' || kind === 'publish';
    const choosing = kind === 'switch' && action?.status === 'choosing';
    heading.textContent = kind === 'switch' && ['loading-branches','choosing'].includes(action?.status) ? 'Switch branch' : action ? labels.title : 'Confirm action';
    context.textContent = site ? `${site.name || site.path || ''} · ${p?.branch || action?.currentBranch || site.git.branch}${p ? ` → ${kind === 'rebase-push' ? p.publishBase : p.target}` : ''}` : '';
    context.title = site?.path || '';
    next.hidden = action?.status !== 'ready'; next.disabled = closing || !!confirming || !!preparingMergeMethod;
    back.hidden = kind !== 'switch' || !['ready','failed'].includes(action?.status); back.disabled = !!confirming;
    next.textContent = labels.button;
    cancel.disabled = dismiss.disabled = action?.status === 'running' || !!confirming;
    cancel.textContent = action?.status === 'complete' ? 'Done' : action?.status === 'failed' ? 'Close' : 'Cancel';
    const finished = action?.status === 'complete' || action?.status === 'failed';
    dismiss.title = finished ? 'Close' : 'Cancel'; dismiss.setAttribute('aria-label', finished ? 'Close dialog' : 'Cancel action');
    deletion.hidden = action?.status !== 'ready' || !returnsToBranch(kind) || kind === 'merge-pr';
    checkbox.disabled = deletion.hidden; checkbox.checked = !!p?.deleteBranch;
    deleteText.textContent = `Delete local branch ${p?.branch || ''} afterward`;
    remoteOption.hidden = action?.status !== 'ready' || kind !== 'switch' || !p?.canUpdateTarget || p.createTarget || p.localAhead > 0 || !(p.remoteAhead > 0);
    remoteCheckbox.disabled = remoteOption.hidden || !!confirming; remoteCheckbox.checked = !!p?.updateTarget;
    remoteText.textContent = `Use newer remote version from ${p?.remoteTarget || ''} (${p?.remoteAhead || 0} newer ${p?.remoteAhead === 1 ? 'commit' : 'commits'})`;
    mergeOption.hidden = action?.status !== 'ready' || kind !== 'merge-pr';
    mergeMethod.disabled = mergeOption.hidden || !!confirming || !!preparingMergeMethod;
    if (!mergeOption.hidden && !preparingMergeMethod) {
      const names = {merge:'Create a merge commit',squash:'Squash and merge',rebase:'Rebase and merge'};
      mergeMethod.replaceChildren(...(p.mergeMethods || []).map(method => { const option = el('option', '', names[method]); option.value = method; return option; }));
      mergeMethod.value = p.mergeMethod;
    }
    preview.hidden = compact || action?.status === 'complete';
    preview.textContent = action?.status === 'running' ? 'Finishing the operation before this window can close.' :
      choosing ? 'Select a branch to review before switching.' :
      kind === 'merge-pr' ? 'This merges the PR on GitHub and deletes the local feature branch after returning. If local cleanup fails, the PR remains merged.' :
      kind === 'approved' ? 'This cleans up your local checkout. The pull request stays open on GitHub.' :
      kind === 'synced' ? 'The branch stays on the remote. DevJay verifies its published commit before deleting the local branch.' :
      kind === 'switch' ? (site?.git.conflicts ? 'Resolve the conflicted files before switching branches.' :
        site?.git.changes ? 'Stash unfinished edits in your Git client, or commit them if ready, then switch branches. DevJay does not stash or restore edits automatically.' :
        'Switching requires a clean working tree. Your current branch is kept.') :
      kind === 'push' || kind === 'publish' ? 'Only the confirmed commits are published. Your local checkout stays unchanged.' :
      'Nothing is pushed automatically. Original commits are kept in a recovery reference.';
    chooser.hidden = !choosing; plan.hidden = choosing;
    if (!choosing) preparingChoice = false;
    if (choosing) {
      const contextKey = JSON.stringify([action.siteID,action.currentBranch,action.currentHead]);
      if (contextKey !== chooserContext) { chooserContext = contextKey; search.value = ''; preparingChoice = false; }
      const branchKey = JSON.stringify([contextKey,action.branches]);
      if (branchKey !== choicesIdentity) {
        choicesIdentity = branchKey;
        const scroll = choices.scrollTop;
        const focused = branchRows.find(row => row.button === document.activeElement)?.choice.name;
        branchRows = []; choices.replaceChildren();
        for (const choice of action.branches || []) {
          const button = el('button', 'branch-choice'); button.type = 'button';
          const description = choice.current ? 'Current branch' : choice.local ? 'Local branch' : `Remote · ${choice.remote}`;
          const heading = el('span', 'branch-choice-heading');
          heading.append(el('span', 'branch-choice-name', choice.name), el('span', 'branch-choice-kind', description));
          const details = el('span', 'branch-choice-prs');
          const prs = choice.pullRequests || [];
          for (const pr of prs) details.append(el('span', `branch-pr ${prTagTone(pr)}`.trim(), prDescription(pr)));
          const note = choice.prStatus === 'unavailable' ? 'PR status unavailable' :
            choice.prStatus === 'partial' ? 'PR list incomplete' : choice.prStatus === 'no-upstream' ? 'No remote branch linked' :
            choice.prStatus === 'known' ? (prs.length ? '' : 'No open PR') : 'Checking PR status…';
          if (note) details.append(el('span', 'branch-pr-note', note));
          button.append(heading, details);
          button.title = [choice.name, description, ...prs.map(prDescription), note].filter(Boolean).join(' · ');
          button.setAttribute('aria-label', [choice.name, description, ...prs.map(prDescription), note].filter(Boolean).join(' · '));
          button.onclick = () => {
            if (button.disabled || current?.status !== 'choosing') return;
            preparingChoice = true; filterBranches();
            const pending = current;
            return recoverRequest(() => actionEvent('action-prepare', switchRequest(pending, choice, false)), () => {
              if (current?.status === 'choosing' && current.siteID === pending.siteID && current.currentHead === pending.currentHead && current.currentBranch === pending.currentBranch) { preparingChoice = false; filterBranches(); }
            });
          };
          branchRows.push({button,choice}); choices.append(button);
          if (focused === choice.name) button.focus?.({preventScroll:true});
        }
        choices.scrollTop = scroll;
      }
      discovery.textContent = action.message || ''; discovery.hidden = !action.message;
      filterBranches();
    } else if (compact) {
      const status = action?.status;
      const titles = {preparing:'Checking rebase and push…',running:'Rebasing and pushing…',complete:'✓ Completed',failed:'Manual action needed',ready:'✓ Safe to continue'};
      if (kind === 'publish') { titles.preparing = 'Checking the rebased branch…'; titles.running = 'Pushing rebased branch…'; }
      let message = status === 'ready' ? 'No Git conflicts found. Remote work is preserved.' :
        status === 'preparing' ? 'Testing in a temporary checkout. Your branch is unchanged.' :
        status === 'running' ? 'Rechecking the branch and remote before applying.' : action?.message || '';
      if (status === 'failed') message = message.match(/^.*?\.(?=\s|$)/)?.[0] ?? message;
      plan.replaceChildren(el('strong', status === 'ready' || status === 'complete' ? 'good' : status === 'failed' ? 'warning' : '', titles[status] || 'Checking…'), el('p', 'copyable', message));
      if (status === 'ready') plan.append(el('p','help', kind === 'rebase-push' ?
        `Rebase onto ${p.publishBase}, then push to ${p.target}.` : `Push the checked rebased commits to ${p.target}.`),
        el('p','help',`Replaces the commits on ${p.target} (force push). Stops if either branch changes. Original commits are kept for recovery.`),
        ...publishNotes(p));
      if (status === 'failed' || action?.recovery) {
        const details = el('details','action-details'); details.append(el('summary','','Details'));
        details.append(el('p','help copyable',action.message || ''));
        if (action?.files?.length) { const files = el('ul','copyable'); for (const file of action.files) files.append(el('li','',file)); details.append(files); }
        if (action?.recovery) details.append(el('p','help copyable',`Recovery: ${action.recovery}`));
        if (action?.remoteRecovery) details.append(el('p','help copyable',`Remote recovery: ${action.remoteRecovery}`));
        plan.append(details);
      }
    } else if (action?.status === 'ready') {
      const list = el('ol', '');
      for (const step of suggestionSteps({...p,tracking:site?.git.base?.tracking || p.target}, p.deleteBranch)) list.append(el('li', '', step));
      const revisions = p.kind === 'merge-pr' ? `PR ${p.head.slice(0,8)} → ${p.target} (currently ${p.targetHead.slice(0,8)})` :
        p.kind === 'push' || p.kind === 'publish' ? `${p.targetHead.slice(0,8)} → ${p.head.slice(0,8)}` : `${p.head.slice(0,8)} → ${p.targetHead.slice(0,8)}`;
      const nextDetailsIdentity = JSON.stringify([generation, p.id]);
      if (detailsIdentity !== nextDetailsIdentity) {
        detailsIdentity = nextDetailsIdentity;
        confirmationDetails.open = false;
        detailsSummary.textContent = 'Show details';
      }
      confirmationDetails.replaceChildren(detailsSummary, el('p', 'help copyable', revisions), list);
      plan.replaceChildren(confirmationDetails, ...(compact ? [] : publishNotes(p)));
      if (p.kind === 'merge-pr' && p.pinnedPR.unreviewed) plan.append(el('p', 'warning unreviewed', `Not reviewed: nobody has approved PR #${p.pinnedPR.number}. GitHub does not require a review to merge it into ${p.target}.`));
      if (p.deleteBranch) plan.append(el('p', 'warning', `This also deletes local branch ${p.branch}. A recovery reference will retain its commits.`));
      if (returnsToBranch(p.kind) && p.replaceDefault) plan.append(el('p', 'warning default-return', `Local ${p.target} has ${p.localAhead} ${p.localAhead === 1 ? 'commit' : 'commits'} outside ${p.remoteTarget}'s history. Their changes may already exist upstream under different commit IDs. All current ${p.target} commits will be retained in a separate recovery reference; only the remote version will be used for ${p.target}.`));
      if (p.kind === 'replace') plan.append(el('p', 'warning', 'The local branch will use the rewritten remote history. Its old commits will be kept in a recovery reference.'));
      if (p.kind === 'rebase') plan.append(el('p', 'warning', 'Rebasing rewrites commit IDs. Review the result before pushing.'));
      if (p.kind === 'publish') plan.append(el('p', 'warning', 'Remote commit IDs will change. Git conflict checks do not replace tests or code review.'));
      if (p.kind === 'switch' && p.remoteNote) plan.append(el('p', 'help copyable', p.remoteNote));
      if (p.kind === 'switch' && !p.remoteNote && !p.createTarget && p.localAhead > 0 && p.remoteTarget) {
        plan.append(el('p', 'help copyable', `${p.target} has ${p.localAhead} local ${p.localAhead === 1 ? 'commit' : 'commits'} not in ${p.remoteTarget}; its local version will be kept.`));
      }
    } else {
      const titles = {'loading-branches':'Loading branches…',preparing:'Checking action…',running:'Applying action…',complete:'✓ Completed',failed:'Action stopped'};
      const message = kind === 'update' && action?.status === 'running' ? 'Rechecking the branch and remote, then applying the update. Please wait…' : action?.message || '';
      plan.replaceChildren(el('strong', action?.status === 'complete' ? 'good' : '', titles[action?.status] || 'Choose an action in the Site’s changes window.'),
        el('p', 'copyable', message));
      if (action?.files?.length) { const files=el('ul','copyable'); for(const file of action.files) files.append(el('li','',file)); plan.append(files); }
      if (action?.currentHead) plan.append(el('p','help copyable',`Current checkout: ${action.currentBranch} · ${action.currentHead.slice(0,8)}`));
      if (action?.recovery) plan.append(el('p','help copyable',`Recovery: ${action.recovery}`));
      if (action?.defaultRecovery) plan.append(el('p','help copyable default-return',`Target branch recovery: ${action.defaultRecovery}`));
    }
  };
  render.escape = () => {
    if (disposed || confirming) return;
    if (countdownIdentity) stopCountdown();
    else closeDialog();
  };
  render.dispose = () => { disposed = true; clearCountdown(); };
  return render;
}

// Live actions follow the current checkout, independently of the pinned diff.
// Clicking starts safety checks; only verified fast-forward updates count down
// to automatic confirmation in the popup.
export function mountViewerSuggestions(root, prepareAction) {
  let identity = '';
  const el = (tag, cls, text) => {const n=document.createElement(tag);n.className=cls;if(text!==undefined)n.textContent=text;return n;};
  return (site, action) => {
    const suggestions = recommendedActions(siteSuggestions(site));
    const busy = action?.status === 'preparing' || action?.status === 'running';
    const key = JSON.stringify([site?.id,site?.git.branch,site?.git.head,site?.git.changes,suggestions,busy]);
    if(key===identity)return;
    identity=key;root.replaceChildren();root.hidden=!suggestions.length;
    if(!suggestions.length)return;
    const header=el('div','git-suggestion-header');
    header.setAttribute('aria-label',`Actions for ${site.git.branch}`);
    const buttons=el('div','git-suggestion-buttons');
    suggestions.forEach((suggestion,index)=>{
      const primary=index===suggestions.length-1;
      const button=el('button',primary?'suggestion-primary':'suggestion-secondary',suggestionButtonLabel(suggestion,site.git));
      button.type='button';button.disabled=busy || !!suggestion.blocked;
      button.title=[suggestion.title,suggestion.status,suggestion.warning || 'Fetch, check, and review before confirming'].filter(Boolean).join('\n');
      button.onclick=()=>{
        if(button.disabled)return;
        button.disabled=true;
        return recoverRequest(() => prepareAction({siteID:site.id,kind:suggestion.kind,branch:site.git.branch,head:site.git.head,deleteBranch:false,
          ...(suggestion.kind === 'merged' ? {targetBranch:suggestion.target} : {})}), () => { button.disabled=false; });
      };
      buttons.append(button);
    });
    header.append(buttons);root.append(header);
    const messages=[];
    if(suggestions.some(s=>s.kind==='push'&&!s.blocked)&&site.git.changes)messages.push({tone:'muted',text:'Only committed work is pushed. Your local edits stay on this computer.'});
    const warnings=[...new Set(suggestions.map(s=>s.warning).filter(Boolean))];
    for(const warning of warnings)messages.push({tone:'warning',text:warning});
    if(messages.length){
      const note=el('p','git-suggestion-warning copyable'),copy=el('span','');
      messages.forEach((message,index)=>{if(index)copy.append(el('span','muted',' · '));copy.append(el('span',message.tone,message.text));});
      note.append(copy);note.title=messages.map(message=>message.text).join('\n');root.append(note);
    }
  };
}
