<script lang="ts">
  import { SvelteSet } from 'svelte/reactivity';
  import { onMount, tick } from 'svelte';
  import type { Backend, Feed, Article, Config } from './backends';
  import type { createSync } from './sync';
  import Icon from './Icon.svelte';
  import Panel from './Panel.svelte';

  interface Props {
    backend: Backend;
    feeds: Feed[];
    kind: Config['kind'];
    sync?: ReturnType<typeof createSync> | undefined;
    offline: boolean;
    admin: boolean;
    logout: () => void;
    theme: string;
    size: string;
    face: string;
  }

  let {
    backend,
    feeds = $bindable(),
    kind,
    sync = undefined,
    offline = $bindable(),
    admin,
    logout,
    theme = $bindable(),
    size = $bindable(),
    face = $bindable()
  }: Props = $props();
  const caps = $derived(backend.capabilities);
  const client = $derived(sync ?? backend);
  let articles: Article[] = $state([]);
  let folder = $state(''), saved = $state(false), unread = $state(false);
  let feedId: number | undefined = $state();
  let index = $state(0), more = $state(false), loading = $state(true), failed = $state(false);
  let view = $state('list'), notice = $state(''), ai = $state(false), refreshing = $state(false), updates = $state(false);
  let paper: HTMLElement, panel: ReturnType<typeof Panel>, heading: HTMLElement;
  let version = 0, timer: number, poll: number, stopped = false;
  const pending = new SvelteSet<number>();
  const belongs = (f: Feed, path: string) => !path || f.folder === path || f.folder.startsWith(path + '/');
  const date = (value: string, full = false) => {
    if (!value || isNaN(Date.parse(value))) return '';
    const d = new Date(value);
    return d.toLocaleString('zh-TW', {
      year: full || d.getFullYear() !== new Date().getFullYear() ? 'numeric' : undefined,
      month:'numeric', day:'numeric', hour:'2-digit', minute:'2-digit', hour12:false
    });
  };
  function group(feeds: Feed[]) {
    const paths = new Map<string, {path: string; count: number; rows: Feed[]}>();
    for (const f of feeds) {
      let path = '';
      for (const part of ['', ...f.folder.split('/').filter(Boolean)]) {
        path = path ? path + '/' + part : part;
        if (!paths.has(path)) paths.set(path, {path, count:0, rows:[]});
        const item = paths.get(path)!;
        item.count += f.unread;
        if (path === f.folder) item.rows.push(f);
      }
    }
    return paths.size ? [...paths.values()].sort((a,b) => a.path.localeCompare(b.path,'zh-TW'))
      : [{path:'',count:0,rows:[]}];
  }

  function notify(text: string) {
    clearTimeout(timer);
    notice = text;
    timer = window.setTimeout(() => notice = '', 5000);
  }

  function plainText(content: string) {
    if (!/[<&]/.test(content)) return content;
    const template = document.createElement('template');
    template.innerHTML = content;
    const fragment = template.content;
    fragment.querySelectorAll('script,style').forEach(node => node.remove());
    fragment.querySelectorAll('br,p,li,div').forEach(node => node.after('\n'));
    return fragment.textContent?.trim() ?? '';
  }

  async function load(append = false) {
    if (append && loading) return;
    const seq = ++version;
    loading = true;
    failed = false;
    if (!append) {
      articles = [];
      index = 0;
      more = updates = false;
      if (paper) paper.scrollTop = 0;
    }
    const query = new URLSearchParams({limit:'50'});
    if (feedId !== undefined) query.set('feed', String(feedId));
    if (folder) query.set('folder', folder);
    if (unread) query.set('unread','1');
    if (saved) query.set('starred','1');
    try {
      const seen = new Set(articles.map(a => a.id));
      const native = kind === 'gleanleaf';
      const last = native ? articles.at(-1)?.id : undefined;
      if (last !== undefined) query.set('before_id', String(last));
      const count = articles.filter(a => (!saved || a.starred) && (!unread || !a.read)).length;
      let offset = native ? 0 : count;
      let previous: number | undefined;
      let limit = 50, firstPage = 50, maxLimit = 500;
      let probe = false;
      // Bound work when an older server ignores before_id or an adapter repeats pages.
      for (let page = 0; page < 10; page++) {
        if (!query.has('before_id')) query.set('offset', String(offset));
        let rows: Article[];
        while (true) {
          query.set('limit', String(limit));
          try {
            rows = await client.request('articles?' + query);
            break;
          } catch (error) {
            if (seq !== version) return;
            if (!native || limit === 1 || !(error instanceof Error) || error.cause !== 'RESPONSE_TOO_LARGE') throw error;
            maxLimit = limit = Math.floor(limit / 2);
          }
        }
        if (seq !== version) return;
        if (page === 0) firstPage = rows.length;
        // A shorter list can put the guessed offset past the boundary. Resume after page one.
        if (probe && last !== undefined && (!rows.length || rows[0].id < last)) {
          probe = false;
          offset = firstPage;
          limit = maxLimit;
          continue;
        }
        const fresh = rows.filter(a => !seen.has(a.id) && (last === undefined || a.id < last));
        if (fresh.length) {
          more = rows.length === limit || fresh.length >= 50;
          articles = [...articles, ...fresh.slice(0,50).map(a => native ? a : {...a, content:plainText(a.content)})];
          return true;
        }
        const end = rows.at(-1)?.id;
        if (end !== undefined && previous !== undefined && (native ? end >= previous : end === previous)) break;
        if (rows.length < limit) {
          more = false;
          return;
        }
        previous = end;
        offset += rows.length;
        probe = query.has('before_id') && count > firstPage;
        if (probe) offset = count - 1;
        if (native) limit = probe ? Math.min(51, maxLimit) : maxLimit;
        query.delete('before_id');
      }
      notify('無法繼續載入文章，請重新整理清單。');
    } catch {
      if (seq !== version) return;
      if (append) notify('無法載入更多文章，請稍後再試。');
      else failed = true;
    } finally { if (seq === version) loading = false; }
  }

  async function navigate(id?: number, path = '', bookmarks = false) {
    feedId = id;
    folder = path;
    saved = bookmarks;
    view = 'list';
    await tick();
    heading.focus();
    await load();
  }

  async function reload(id?: number, path = '', bookmarks = false) {
    await sync?.sync();
    feeds = await client.request('feeds');
    offline = false;
    await navigate(id, path, bookmarks);
  }

  async function toggle(a: Article, field: 'read' | 'starred') {
    if (pending.has(a.id)) return;
    pending.add(a.id);
    const value = !a[field];
    try {
      await client.request('articles/' + a.id, 'PATCH', {[field]:value});
      const i = articles.findIndex(item => item.id === a.id);
      if (i >= 0) articles[i][field] = value;
      if (field === 'read') {
        const f = feeds.findIndex(f => f.id === a.feed_id);
        if (f >= 0) feeds[f].unread = Math.max(0, feeds[f].unread + (value ? -1 : 1));
      }
      if (saved && field === 'starred' && !value && i >= 0) {
        articles = articles.filter(item => item.id !== a.id);
        index = Math.max(0, Math.min(index, articles.length - 1));
        paper.scrollTop = 0;
        if (!articles.length) { view = 'list'; if (more) await load(); }
      }
    } catch { notify('無法儲存變更，請稍後再試。'); }
    finally { pending.delete(a.id); }
  }

  async function select(i: number) {
    if (i === articles.length && more && !await load(true)) return;
    if (!articles[i]) return;
    index = i;
    view = 'article';
    const a = articles[i];
    await tick();
    document.getElementById('a' + a.id)?.scrollIntoView({block:'nearest'});
    paper.scrollTop = 0;
    paper.focus({preventScroll:true});
    if (!a.read) await toggle(a, 'read');
  }

  async function refresh(remote = true) {
    if (refreshing) return;
    refreshing = true;
    clearTimeout(poll);
    const target = feedId;
    const before = feeds.filter(f => (!feed || f.id === target) && f.kind !== 'newsletter');
    try {
      if (remote && caps.refresh && before.length) {
        await backend.request('refresh','POST', feed ? {feed_id:target} : {});
        notify('正在更新訂閱…');
      }
      for (let attempt = 0; !stopped; attempt++) {
        await sync?.sync();
        feeds = await client.request('feeds');
        offline = false;
        if (!remote || !caps.refresh || attempt >= 8 ||
            before.every(f => feeds.find(item => item.id === f.id)?.last_checked !== f.last_checked)) break;
        await new Promise(resolve => poll = window.setTimeout(resolve, Math.min(5000, 700 * (attempt+1))));
      }
      if (stopped) return;
      if (view === 'article') updates = true;
      else await load();
      notify('已重新載入訂閱清單。');
    } catch {
      offline = !!sync;
      notify('更新失敗，請檢查連線或重新登入。');
    } finally { refreshing = false; }
  }

  async function changeView(mode: string) {
    view = mode;
    await tick();
    if (mode === 'nav') document.getElementById('closeNav')?.focus();
    else (document.getElementById('a' + current?.id) ?? heading).focus();
  }

  function filter(value: boolean) {
    unread = value;
    view = 'list';
    load();
  }

  function shortcut(e: KeyboardEvent) {
    if (document.querySelector('dialog[open]') || e.altKey || e.ctrlKey || e.metaKey || e.isComposing) return;
    if (e.key === 'Enter' && (e.target as Element)?.closest?.('button,a')) return;
    const keys: Record<string, () => unknown> = {
      j: () => select(index+1), k: () => select(index-1), enter: () => select(index),
      m: () => current && toggle(current,'read'), s: () => current && toggle(current,'starred'),
      u: () => filter(!unread), r: () => refresh(), '?': () => panel.open('鍵盤快速鍵'),
      escape: () => changeView('list')
    };
    const action = keys[e.key.toLowerCase()];
    if (action) { e.preventDefault(); action(); }
  }

  onMount(() => {
    load();
    if (caps.ask) backend.request('status').then(data => ai = !!data.ai).catch(() => {});
    return () => { stopped = true; clearTimeout(timer); clearTimeout(poll); };
  });
  let current = $derived(articles[index] as Article | undefined);
  let sources = $derived(new Map(feeds.map(f => [f.id, f])));
  let feed = $derived(feedId === undefined ? undefined : sources.get(feedId));
  let title = $derived(saved ? '我的書籤' : feed?.title || folder || '所有文章');
  let broken = $derived(feeds.filter(f => belongs(f, folder) && f.error));
  let groups = $derived(group(feeds));
  let total = $derived(groups[0].count);
</script>
<svelte:window onkeydown={shortcut} ononline={() => refresh(false)} onoffline={() => offline = true}/>
<div class="reader" data-view={view}>
  <aside aria-label="訂閱目錄">
    <header>
      <img width="38" height="38" src="/seal.svg" alt="">
      <strong id="brand"><b>拾頁</b> Gleanleaf</strong>
      <button class="mobile" title="關閉目錄" id="closeNav" onclick={() => changeView('list')}><Icon name="close"/></button>
    </header>
    {#if caps.subscriptions}
      <button class="primary" id="add" onclick={() => panel.open('新增訂閱')}><Icon name="plus"/>新增訂閱</button>
    {/if}
    <nav aria-label="訂閱來源">
      <button aria-current={!saved && !folder && !feed} onclick={() => navigate()}>
        <Icon name="book"/>所有文章{#if total}<small>{total}</small>{/if}
      </button>
      <button id="saved" aria-current={saved} onclick={() => navigate(undefined,'',true)}><Icon name="star"/>我的書籤</button>
      <h3>訂閱來源 · {feeds.length}</h3>
      {#each groups as {path, rows, count}}

        {#if path}
          <button class="folder" title={path} style:--indent={Math.min(path.split("/").length-1,3)*14+'px'}
            aria-current={folder === path} onclick={() => navigate(undefined,path)}>
            <Icon name="folder"/><span>{path.split('/').at(-1)}</span>{#if count}<small>{count}</small>{/if}
          </button>
        {/if}
        {#each rows as f}
          <button title={f.title} style:--indent={(path ? Math.min(path.split("/").length,3) : 0)*14+'px'} aria-current={feedId === f.id} onclick={() => navigate(f.id)}>
            <Icon name={f.kind}/><span>{f.title}</span>{#if f.error}<b class="warn">!</b>{/if}{#if f.unread}<small>{f.unread}</small>{/if}
          </button>
        {/each}
      {/each}
    </nav>
    <footer>
      <button id="settings" onclick={() => panel.open('設定與匯入')}><Icon name="settings"/>{caps.opml ? '設定與匯入' : '設定'}</button>
      <button id="help" title="鍵盤快速鍵" onclick={() => panel.open('鍵盤快速鍵')}><Icon name="keys"/></button>
    </footer>
  </aside>
  <section id="list" aria-label="文章清單">
    <header>
      <button class="mobile" id="menu" title="訂閱目錄" onclick={() => changeView('nav')}><Icon name="menu"/></button>
      <h1 tabindex="-1" bind:this={heading} {title}>{title}</h1>
      {#if feed && caps.subscriptions}
        <button id="edit" title={caps.editFeed ? '編輯訂閱' : '取消訂閱'} onclick={() => panel.open(caps.editFeed ? '編輯訂閱' : '刪除這個訂閱？')}><Icon name="settings"/></button>
      {/if}
      <button id="refresh" title={!caps.refresh ? '重新載入' : feed ? '更新這個訂閱' : '更新所有訂閱'} disabled={refreshing} onclick={() => refresh()}><Icon name="refresh"/></button>
    </header>
    <div class="tabs">
      <button id="all" aria-pressed={!unread} onclick={() => filter(false)}>全部</button>
      <button id="unread" aria-pressed={unread} onclick={() => filter(true)}>未讀 {#if !saved}<span>{feed?.unread ?? groups.find(g => g.path === folder)?.count ?? 0}</span>{/if}</button>
      {#if caps.subscriptions}<button id="mobileAdd" class="mobile" title="新增訂閱" onclick={() => panel.open('新增訂閱')}><Icon name="plus"/></button>{/if}
    </div>
    <div id="status">
      {#if offline}<button class="warn" onclick={() => refresh(false)}>目前離線，重試連線</button>{/if}
      {#if updates}<button onclick={() => filter(unread)}>查看最新文章</button>{/if}
      {#if feed && caps.refresh && feed.kind !== 'newsletter'}
        <p>上次檢查　{date(feed.last_checked,true) || '尚未檢查'}</p>
        <p>上次成功　{date(feed.last_success,true) || '尚未成功'}</p>
        {#if feed.error}<p class="warn">{feed.error}</p>{/if}
      {:else if !feed && broken.length}
        <button class="warn" onclick={() => panel.open('更新失敗')}>{broken.length} 個訂閱更新失敗，查看原因</button>
      {/if}
    </div>
    <div id="items">
      {#each articles as a,i (a.id)}
        <button class={["entry", {unseen:!a.read}]} aria-current={index === i} id={'a'+a.id} onclick={() => select(i)}>
          <span class="meta"><span>{sources.get(a.feed_id)?.title}</span>{#if a.starred}<Icon name="star"/>{/if}<time>{date(a.published)}</time></span>
          <b>{a.title || '無標題'}</b><span class="summary">{a.content.slice(0,180)}</span>
        </button>
      {/each}
      {#if more}<button id="more" disabled={loading} onclick={() => load(true)}>載入更多</button>{/if}
      {#if !articles.length}<div class="listEmpty">{@render empty()}</div>{/if}
    </div>
  </section>
  <main>
    <header>
      <button id="back" class="compact" onclick={() => changeView('list')}><Icon name="left"/>清單</button>
      <button id="prev" title="上一篇（K）" disabled={index < 1} onclick={() => select(index-1)}><Icon name="up"/></button>
      <button id="next" title="下一篇（J）" disabled={!more && index >= articles.length-1} onclick={() => select(index+1)}><Icon name="down"/></button>
      <button id="type" title="閱讀設定" onclick={() => panel.open('設定與匯入')}><Icon name="type"/></button>
      {#if current}
        {#if ai}<button id="ask" title="詢問 AI" onclick={() => panel.open('詢問 AI')}><Icon name="ask"/></button>{/if}
        <button id="star" title={current.starred ? '移除書籤' : '加入書籤'} aria-pressed={current.starred} disabled={pending.has(current.id)} onclick={() => current && toggle(current,'starred')}><Icon name="star"/></button>
        <button id="mark" title={current.read ? '標為未讀' : '標為已讀'} disabled={pending.has(current.id)} onclick={() => current && toggle(current,'read')}>
          <Icon name={current.read ? 'unread' : 'read'}/><span>{current.read ? '標為未讀' : '標為已讀'}</span>
        </button>
        {#if caps.deleteArticle && sources.get(current.feed_id)?.kind === 'newsletter'}
          <button id="remove" title="刪除電子報" onclick={() => panel.open('刪除這封電子報？')}><Icon name="trash"/></button>
        {/if}
      {/if}
    </header>
    <div id="paper" bind:this={paper} tabindex="-1" role="region" aria-label="文章內文">
      {#if current}
        <article>
          <div class="meta"><span>{sources.get(current.feed_id)?.title}</span><time>{date(current.published,true)}</time></div>
          <h2>{current.title || '無標題'}</h2>
          <div class="copy">{current.content || '這篇文章沒有內文。'}</div>
          {#if /^https?:\/\//i.test(current.url)}
            <a class="link" href={current.url} target="_blank" rel="noopener noreferrer">閱讀原文<Icon name="open"/></a>
          {/if}
        </article>
      {:else}
        {@render empty()}
      {/if}
    </div>
  </main>
  <Panel bind:this={panel} bind:theme bind:face bind:size {admin} {backend} {sync} {kind} {feed} {current}
    {groups} {folder} {broken} {navigate} {reload} {logout} {saved} {notify}/>
  <div role="status" id="notice">{notice}</div>
</div>

{#snippet empty()}
  <div class="empty">
    {#if loading}<p>正在載入…</p>
    {:else if failed}
      <p class="warn">無法載入文章。</p><button class="primary" onclick={() => load()}>重新載入</button>
    {:else}
      <img src="/hills.svg" alt="">
      {#if saved && !unread}
        <h3>還沒有書籤</h3><p>閱讀時按下書籤圖示，就能在這裡找到文章。</p>
      {:else if !feeds.length && caps.subscriptions}
        <h3>加入第一個訂閱</h3><p>貼上訂閱網址，開始收集想讀的文章。</p>
        <button class="primary" onclick={() => panel.open('新增訂閱')}>新增訂閱</button>
        {#if caps.opml}<button onclick={() => panel.open('設定與匯入')}>匯入檔案</button>{/if}
      {:else if unread}
        <h3>都讀完了</h3><p>切換到「全部」就能重讀之前的文章。</p>
        <button onclick={() => filter(false)}>顯示全部</button>
      {:else}
        <h3>還沒有文章</h3><p>更新訂閱後，新文章會出現在這裡。</p>
        {#if feed?.kind === 'newsletter' && caps.newsletter}
          <button class="primary" onclick={() => panel.open('設定與匯入')}>匯入電子報</button>
        {:else}<button class="primary" disabled={refreshing} onclick={() => refresh()}>更新訂閱</button>{/if}
      {/if}
    {/if}
  </div>
{/snippet}
