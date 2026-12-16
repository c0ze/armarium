<script lang="ts">
  import type { FolderCheck, LibrarySettings } from '../lib/api';
  import { defaultName, uniqueName } from '../lib/setup';

  // The library list of setup and Settings. `checks` holds the last folder
  // check per row (by root); rows whose check failed show its message.
  let {
    libs = $bindable(),
    canChoose,
    check,
    choose,
    onremove,
    fresh,
  }: {
    libs: LibrarySettings[];
    canChoose: boolean;
    check: (path: string) => Promise<FolderCheck>;
    choose: () => Promise<{ path: string } | undefined>;
    onremove?: (lib: LibrarySettings, index: number) => void;
    /** Rows that saving will make a new library: their old one was removed. */
    fresh?: (lib: LibrarySettings) => boolean;
  } = $props();

  let checks = $state<Record<string, FolderCheck>>({});
  let typed = $state('');
  let error = $state('');
  // What is being waited for: the folder dialog, or the look at a folder.
  let waiting = $state<'' | 'dialog' | 'folder'>('');
  const busy = $derived(waiting !== '');

  async function add(path: string) {
    path = path.trim();
    if (!path) return;
    error = '';
    if (libs.some((l) => l.root === path)) {
      error = 'That folder is already in the list.';
      return;
    }
    waiting = 'folder';
    try {
      const c = await check(path);
      checks[path] = c;
      if (!c.ok) {
        error = c.error;
        return;
      }
      const name = uniqueName(defaultName(path), libs.map((l) => l.name));
      libs = [...libs, { name, root: path, kind: c.kind || 'books', calibre: c.calibre }];
      typed = '';
    } catch (e) {
      error = (e as Error).message;
    } finally {
      waiting = '';
    }
  }

  async function pick() {
    error = '';
    waiting = 'dialog';
    let r: { path: string } | undefined;
    try {
      r = await choose();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      waiting = '';
    }
    if (r?.path) await add(r.path);
  }

  function remove(i: number) {
    if (onremove) onremove(libs[i], i);
    else libs = libs.filter((_, j) => j !== i);
  }
</script>

{#if libs.length}
  <ul class="rows">
    {#each libs as lib, i (lib.root)}
      <li class:fresh={fresh?.(lib)}>
        <input aria-label="Library name" bind:value={lib.name} maxlength="60" />
        <span class="path" title={lib.root}><bdi dir="ltr">{lib.root}</bdi></span>
        {#if lib.calibre}
          <span class="caps tag">Calibre</span>
        {:else}
          <div class="seg" role="group" aria-label="What's in {lib.name}">
            <button class:on={lib.kind === 'books'} aria-pressed={lib.kind === 'books'} onclick={() => (lib.kind = 'books')}>Books</button>
            <button class:on={lib.kind === 'comics'} aria-pressed={lib.kind === 'comics'} onclick={() => (lib.kind = 'comics')}>Comics</button>
          </div>
        {/if}
        <button class="quiet" onclick={() => remove(i)} aria-label="Remove {lib.name}">Remove</button>
        {#if fresh?.(lib)}
          <p class="note small">
            <span class="caps tag new">New library</span>
            You removed this folder's library and added the folder back. Saving scans it again as a new library;
            the reading progress of the removed one is not kept.
          </p>
        {/if}
        {#if checks[lib.root] && !checks[lib.root].ok}<p class="error small">{checks[lib.root].error}</p>{/if}
      </li>
    {/each}
  </ul>
{:else}
  <p class="muted">No folders yet. Add the folder that holds your books, comics or Calibre library.</p>
{/if}

<div class="add">
  {#if canChoose}
    <button onclick={pick} disabled={busy}>{waiting === 'dialog' ? 'Choosing…' : 'Choose folder…'}</button>
    <span class="muted small">or type a path:</span>
  {/if}
  <form onsubmit={(e) => { e.preventDefault(); add(typed); }}>
    <input bind:value={typed} placeholder={navigator.userAgent.includes('Windows') ? 'D:\\Books' : '/Users/you/Books'} aria-label="Folder path" />
    <button disabled={busy || !typed.trim()}>Add</button>
  </form>
</div>
<p class="waiting" role="status" aria-live="polite">
  {#if waiting}
    <span class="pulse" aria-hidden="true"></span>
    {waiting === 'dialog' ? 'The folder dialog is open. Choose a folder there, or cancel it.' : 'Looking at the folder…'}
  {/if}
</p>
{#if error}<p class="error" role="alert">{error}</p>{/if}

<style>
  .rows { list-style: none; margin: 0 0 1rem; padding: 0; display: grid; gap: 0.6rem; }
  li { display: grid; grid-template-columns: minmax(8rem, 14rem) 1fr auto auto; gap: 0.7rem; align-items: center; padding: 0.6rem 0; border-bottom: 1px solid var(--line); }
  .path { font-size: 13px; color: var(--text-2); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; direction: rtl; text-align: left; }
  .tag { padding: 0.5rem 0.7rem; border: 1px solid var(--line); border-radius: 3px; }
  li .error, li .note { grid-column: 1 / -1; margin: 0; }
  li.fresh { border-bottom-color: var(--amber); }
  .note { color: var(--text-2); line-height: 1.5; }
  .new { display: inline-block; margin-right: 0.5rem; padding: 0.15rem 0.45rem; color: var(--amber); border-color: var(--amber); }
  .add { display: flex; flex-wrap: wrap; gap: 0.7rem; align-items: center; }
  .add form { display: flex; gap: 0.7rem; flex: 1; min-width: 16rem; }
  .add input { flex: 1; }
  .small { font-size: 13px; }
  .waiting { display: flex; align-items: center; gap: 0.6rem; margin: 0; font-size: 13px; color: var(--amber); }
  .waiting:empty { display: none; }
  .pulse { width: 0.5rem; height: 0.5rem; border-radius: 50%; background: var(--amber); animation: pulse 1.4s var(--ease) infinite; }
  @keyframes pulse { 50% { opacity: 0.25; } }
  @media (prefers-reduced-motion: reduce) { .pulse { animation: none; } }
  @media (max-width: 640px) {
    li { grid-template-columns: 1fr auto; }
    .path { grid-column: 1 / -1; grid-row: 2; }
  }
</style>
