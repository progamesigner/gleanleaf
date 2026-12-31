<script lang="ts">
  import { onMount } from 'svelte';
  import { isTauri } from '@tauri-apps/api/core';
  import { createBackend, type Config, type Backend, type Feed } from '../lib/backends';
  import { createSync } from '../lib/sync';
  import Reader from '../lib/Reader.svelte';
  import '../reader.css';

  let kind: Config['kind'] = $state('gleanleaf');
  let base = $state(''), username = $state('reader'), problem = $state('');
  let token = $state(false), cache = $state(false), busy = $state(false);
  let session: {
    backend: Backend;
    sync?: ReturnType<typeof createSync>;
    feeds: Feed[];
    admin: boolean;
    offline: boolean;
    kind: Config['kind'];
  } | undefined = $state();

  const desktop = isTauri();
  const dark = matchMedia('(prefers-color-scheme: dark)');
  let theme = $state('auto'), face = $state('serif'), size = $state('19');
  try {
    theme = localStorage.theme || 'auto';
    size = localStorage.size || '19';
    face = localStorage.face || 'serif';
  } catch {}

  function apply(theme: string, size: string, face: string) {
    const root = document.documentElement;
    root.dataset.theme = theme === 'auto' ? (dark.matches ? 'dark' : 'light') : theme;
    root.style.setProperty('--size', Number(size) + 'px');
    root.style.setProperty('--face', face === 'sans' ? 'var(--sans)' : 'var(--serif)');
    try { Object.assign(localStorage, {theme, size, face}); } catch {}
  }
  $effect(() => {
    apply(theme, size, face);
  });
  onMount(() => {
    dark.onchange = () => apply(theme, size, face);
    return () => { dark.onchange = null; };
  });

  function reset() {
    username = kind === 'gleanleaf' ? 'reader' : '';
    base = problem = '';
    token = cache = false;
  }

  async function login(form: HTMLFormElement) {
    if (busy) return;
    busy = true;
    problem = '';
    try {
      const url = new URL(base.trim() || location.origin);
      if (url.username || url.password || url.hash || url.search ||
          !(url.protocol === 'https:' || (url.protocol === 'http:' &&
            ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)))) {
        problem = '請使用 HTTPS 網址，不要在網址中加入帳密或查詢參數。本機可用 HTTP。';
        return;
      }
      const secret = String(new FormData(form).get('password'));
      const config: Config = { kind, base: base.trim(), username: username.trim(),
        password: token ? '' : secret, ...(token ? {token: secret} : {}) };
      const backend = createBackend(config);
      const sync = cache ? createSync(backend, config) : undefined;
      let offline = false;
      if (sync) {
        try { await sync.sync(); } catch (error) { if (!(error instanceof TypeError)) throw error; offline = true; }
      }
      const feeds = await (sync ?? backend).request('feeds');
      session = { backend, sync, feeds, offline, kind, admin: kind === 'gleanleaf' && !token };
    } catch {
      form.querySelector<HTMLInputElement>('input[name=password]')!.value = '';
      problem = '登入失敗。請確認服務網址、帳密和網路連線。跨網站登入需要伺服器允許。';
    } finally { busy = false; }
  }
</script>

{#if session}
  <Reader {...session} bind:theme bind:face bind:size logout={() => { session = undefined; reset(); }}/>
{:else}
  <main class="login">
    <div class="cover">
      <img src="/seal.svg" width="56" height="56" alt="">
      <h1>拾頁 <span>Gleanleaf</span></h1>
      <img class="hills" src="/hills.svg" alt="">
    </div>
    <form method="post" onsubmit={e => { e.preventDefault(); login(e.currentTarget); }}>
      <h2>登入閱讀器</h2>
      <fieldset disabled={busy}>
        <label>閱讀服務
          <select name="kind" bind:value={kind} onchange={() => queueMicrotask(reset)}>
            <option value="gleanleaf">拾頁 Gleanleaf</option>
            <option value="google">Google Reader 相容服務</option>
            <option value="fever">Fever 相容服務</option>
          </select>
        </label>
        <label>{kind === 'fever' ? 'Fever API 網址' : '服務網址'}
          <input name="base" type="url" bind:value={base} required={desktop || kind !== 'gleanleaf'}
            placeholder={desktop || kind !== 'gleanleaf' ? 'https://' : '留白使用本站服務'}>
        </label>
        {#if kind === 'gleanleaf'}
          <label class="check"><input type="checkbox" bind:checked={token}>使用裝置權杖登入</label>
        {/if}
        {#key kind + String(token)}
          {#if !token}
            <label>帳號<input required name="username" autocomplete="username" bind:value={username}></label>
          {/if}
          <label>{token ? '裝置權杖' : '密碼'}<input required type="password" name="password" autocomplete={token ? 'off' : 'current-password'}></label>
        {/key}
        {#if kind === 'gleanleaf'}
          <label class="check"><input type="checkbox" bind:checked={cache}>在這部裝置保留文章，供離線閱讀</label>
        {/if}
        <button type="submit" class="primary">{busy ? '正在登入…' : '登入'}</button>
      </fieldset>
      <small>拾頁不會儲存密碼或權杖。請只登入你信任的服務。</small>
      {#if problem}<p role="alert" class="warn">{problem}</p>{/if}
    </form>
  </main>
{/if}
