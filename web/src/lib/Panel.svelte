<script lang="ts">
  import { tick } from 'svelte';
  import type { Backend, Feed, Article, Config } from './backends';
  import type { createSync } from './sync';
  import Icon from './Icon.svelte';

  interface Props {
    backend: Backend;
    sync: ReturnType<typeof createSync> | undefined;
    kind: Config['kind'];
    admin: boolean;
    saved: boolean;
    feed: Feed | undefined;
    current: Article | undefined;
    groups: {path:string}[];
    broken: Feed[];
    theme: string;
    face: string;
    size: string;
    folder: string;
    navigate: (id?: number) => Promise<void>;
    reload: (id?: number, path?: string, saved?: boolean) => Promise<void>;
    logout: () => void;
    notify: (message:string) => void;
  }

  let {
    backend,
    sync,
    kind,
    admin,
    saved,
    feed,
    current,
    groups,
    broken,
    theme = $bindable(),
    face = $bindable(),
    size = $bindable(),
    folder,
    navigate,
    reload,
    logout,
    notify
  }: Props = $props();

  const caps = $derived(backend.capabilities);
  type Device = {id: number|string; name:string; created:string};
  let devices: Device[] = $state([]), device: Device | undefined = $state();
  let dialog: HTMLDialogElement, heading = $state(''), problem = $state(''), result = $state(''), token = $state('');
  let busy = $state(false), type = $state('rss'), pending = $state(0);
  let editing: Feed | undefined = $state();
  let newsletter: Pick<Article,'id'|'title'> | undefined = $state();
  const keys = [['J / K','下一篇／上一篇'],['Enter','開啟目前文章'],['M','切換已讀或未讀'],
    ['S','加入或移除書籤'],['U','切換全部或未讀'],['R','更新訂閱'],['Esc','關閉視窗或回到清單'],['?','顯示快速鍵']];

  export async function open(title:string) {
    heading = title;
    problem = result = token = '';
    editing = title === '編輯訂閱' ? feed : undefined;
    newsletter = title === '刪除這封電子報？' && current ? {id:current.id, title:current.title} : undefined;
    type = editing?.kind ?? 'rss';
    await tick();
    if (!dialog.open) dialog.showModal();
    dialog.scrollTop = 0;
    dialog.querySelector<HTMLInputElement>('input[name=title]')?.focus();
    if (sync && title === '設定與匯入') pending = await sync.pending().catch(() => -1);
  }

  async function run(action: () => Promise<void>) {
    if (busy) return;
    busy = true;
    problem = '';
    try { await action(); }
    catch (e) {
      problem = e instanceof Error && 'status' in e ? e.message : '操作失敗，請檢查連線後再試。';
      if (!dialog.open) notify(problem);
    } finally { busy = false; }
  }

  async function save(data: FormData) {
    const body = Object.fromEntries(data);
    const payload = !caps.editFeed || type === 'newsletter' ? body :
      {...body, interval:Number(body.interval), selector:body.selector || ''};
    const res = await backend.request(editing ? 'feeds/'+editing.id : 'feeds', editing ? 'PATCH' : 'POST', payload);
    dialog.close();
    notify(editing ? '已儲存訂閱設定' : '已加入訂閱');
    await reload(editing?.id ?? res.id);
  }

  async function upload(data: FormData) {
    const mail = /\.eml$/i.test((data.get('file') as File).name);
    const res = await backend.request(mail ? 'newsletter' : 'import','POST',data);
    await open('匯入結果');
    result = mail ? '已匯入電子報。' : `新增 ${res.added} 筆，重複 ${res.duplicates} 筆，失敗 ${res.failed} 筆。`;
    await reload();
  }

  async function download() {
    const link = document.createElement('a');
    link.href = URL.createObjectURL(await backend.request('export'));
    link.download = 'subscriptions.opml';
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href),30000);
  }

  async function listDevices() {
    devices = await backend.request('devices');
    await open('管理裝置');
  }
  async function addDevice(data: FormData) {
    const res = await backend.request('devices','POST',{name:data.get('name')});
    await open('裝置權杖');
    token = res.token;
  }

  async function remove() {
    if (heading === '撤銷裝置權杖？') {
      await backend.request('devices/'+encodeURIComponent(device!.id),'DELETE');
      await listDevices();
    } else if (heading === '清除離線資料？') {
      await sync?.clear();
      logout();
    } else {
      const mail = heading === '刪除這封電子報？';
      await backend.request(mail ? 'articles/'+newsletter!.id : 'feeds/'+feed!.id,'DELETE');
      dialog.close();
      if (mail) await reload(feed?.id,folder,saved);
      else await reload();
    }
  }

  async function ask(data: FormData) {
    result = '';
    result = (await backend.request('ask','POST',{article_id:current!.id,question:data.get('question')})).answer;
  }
</script>

<dialog bind:this={dialog} aria-labelledby="heading" onclose={() => { token = heading = result = ''; }}>
  <header><h2 id="heading">{heading}</h2><button id="close" title="關閉" onclick={() => dialog.close()}><Icon name="close"/></button></header>
  <div id="panel">
    {#if heading === '鍵盤快速鍵'}
      {#each keys as [key,description]}<p><kbd>{key}</kbd>{description}</p>{/each}
    {:else if heading === '更新失敗'}
      {#each broken as f}
        <button onclick={() => { dialog.close(); navigate(f.id); }}>{f.title}</button><p class="warn">{f.error}</p>
      {/each}
    {:else if heading === '新增訂閱' || heading === '編輯訂閱'}
      <form onsubmit={e => { e.preventDefault(); run(() => save(new FormData(e.currentTarget))); }}>
        {#if caps.editFeed}
          <label>類型<select name="kind" bind:value={type} disabled={type === 'newsletter'}>
            <option value="rss">RSS 或 Atom</option><option value="web">追蹤網頁變動</option>
            {#if type === 'newsletter'}<option value="newsletter">電子報</option>{/if}
          </select></label>
        {/if}
        <label>訂閱名稱<input name="title" required={caps.editFeed} value={editing?.title ?? ''}></label>
        {#if type !== 'newsletter'}
          <label>網址<input type="url" name="url" required placeholder="https://" value={editing?.url ?? ''}></label>
        {/if}
        {#if type === 'web'}
          <label>CSS 選擇器<input name="selector" placeholder="例如 article" value={editing?.selector ?? ''}><small>指定要追蹤的區塊，留白則追蹤整頁。</small></label>
        {/if}
        <label>資料夾<input name="folder" list="folders" placeholder="例如 生活/旅行" value={editing?.folder ?? folder}><small>用半形斜線 / 分隔多層資料夾。</small></label>
        <datalist id="folders">{#each groups as group}<option value={group.path}></option>{/each}</datalist>
        {#if caps.editFeed && type !== 'newsletter'}
          <label>每隔幾分鐘檢查一次？<input type="number" name="interval" min="5" max="525600" value={editing?.interval ?? 60} required></label>
        {/if}
        <div class="actions">
          {#if editing}<button class="danger" type="button" onclick={() => open('刪除這個訂閱？')}>刪除訂閱</button>{/if}
          <button class="primary" type="submit" disabled={busy}>{editing ? '儲存' : '加入訂閱'}</button>
        </div>
      </form>
    {:else if heading === '設定與匯入'}
      <label>外觀<select name="theme" bind:value={theme}><option value="auto">跟隨系統</option><option value="light">淺色</option><option value="dark">深色</option></select></label>
      <label>內文字型<select name="face" bind:value={face}><option value="serif">宋體</option><option value="sans">黑體</option></select></label>
      <label>內文字級<select name="size" bind:value={size}><option>16</option><option>19</option><option>22</option><option>26</option></select></label>
      <small>閱讀設定會保存在這個瀏覽器。</small>
      {#if caps.opml}
        <h3>匯入檔案</h3>
        <form onsubmit={e => { e.preventDefault(); run(() => upload(new FormData(e.currentTarget))); }}>
          <label>訂閱清單（.opml）或單封電子報（.eml）<input type="file" name="file" accept=".opml,.xml,.eml" required></label>
          <button type="submit" class="primary" disabled={busy}>匯入</button>
        </form>
        <button id="export" disabled={busy} onclick={() => run(download)}>匯出 OPML 訂閱清單</button>
        <small>OPML 不含文章和閱讀紀錄。訂閱網址可能含有私人存取碼，請妥善保管檔案。</small>
      {/if}
      <h3>{kind === 'gleanleaf' ? '拾頁' : kind === 'google' ? 'Google Reader' : 'Fever'}</h3>
      {#if sync}
        <p>已啟用離線閱讀{pending >= 0 ? '，有 '+pending+' 篇文章待同步。' : '。'}</p>
        <button onclick={() => open('清除離線資料？')}>清除離線資料並登出</button>
      {/if}
      {#if admin}<button id="devices" disabled={busy} onclick={() => run(listDevices)}>管理裝置</button>{/if}
      <button id="logout" onclick={logout}>登出並切換服務</button>
    {:else if heading === '匯入結果'}
      <p>{result}</p><button class="primary" onclick={() => dialog.close()}>完成</button>
    {:else if heading === '詢問 AI'}
      <b>{current?.title}</b>
      <form onsubmit={e => { e.preventDefault(); run(() => ask(new FormData(e.currentTarget))); }}>
        <label>你想問什麼？<textarea name="question" required rows="3" placeholder="請摘要這篇文章"></textarea></label>
        <small>送出後，伺服器會將文章和問題交給設定的 AI 服務處理，可能產生費用。</small>
        <button type="submit" class="primary" disabled={busy}>{busy ? '等待回答…' : '送出問題'}</button>
      </form>
      {#if result}<p class="answer">{result}</p>{/if}
    {:else if heading === '管理裝置'}
      <form onsubmit={e => { e.preventDefault(); run(() => addDevice(new FormData(e.currentTarget))); }}>
        <label>裝置名稱<input name="name" required placeholder="例如 我的平板"></label>
        <button type="submit" disabled={busy} class="primary">建立裝置權杖</button>
      </form>
      {#each devices as d}
        <div class="actions"><span>{d.name} · {d.created.slice(0,10)}</span>
          <button class="danger" disabled={busy} onclick={() => { device = d; open('撤銷裝置權杖？'); }}>撤銷</button>
        </div>
      {/each}
    {:else if heading === '裝置權杖'}
      <p>權杖只會顯示一次。請複製到你的裝置，並妥善保管。</p>
      <label>新權杖<input readonly value={token} onfocus={e => e.currentTarget.select()}></label>
      <button disabled={busy} onclick={() => run(listDevices)}>完成</button>
    {:else if heading.endsWith('？')}
      <form onsubmit={e => { e.preventDefault(); run(remove); }}>
        {#if heading === '清除離線資料？'}
          <p>這部裝置上此帳號的離線文章和未同步的變更都會消失。</p>
        {:else if heading === '撤銷裝置權杖？'}
          <p>「{device?.name}」將無法再用這個權杖連線。</p>
        {:else}
          <b>{heading === '刪除這封電子報？' ? newsletter?.title : feed?.title}</b>
          <p>{heading === '刪除這個訂閱？' && caps.editFeed ? '這個訂閱的文章也會一併刪除。' : ''}刪除後就無法復原。</p>
        {/if}
        <div class="actions">
          <button type="button" onclick={() => dialog.close()}>取消</button>
          <button class="danger" type="submit" disabled={busy}>{heading === '撤銷裝置權杖？' ? '確定撤銷' : '確定刪除'}</button>
        </div>
      </form>
    {/if}
  </div>
  <p role="alert" id="problem">{problem}</p>
</dialog>
