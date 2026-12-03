<script>
  import { onMount } from 'svelte'
  import * as Paya from '../wailsjs/go/main/App.js'
  import { EventsOn, ClipboardGetText, ClipboardSetText } from '../wailsjs/runtime/runtime.js'

  // Every visible string lives here so a Persian (RTL) table can be added later.
  const t = {
    connect: 'Connect',
    connecting: 'Connecting…',
    connected: 'Connected',
    disconnecting: 'Disconnecting…',
    to: 'to',
    via: 'via',
    servers: 'Servers',
    test: 'Test',
    testing: 'Testing…',
    add: 'Add',
    adding: 'Adding…',
    back: 'Back',
    cancel: 'Cancel',
    remove: 'Remove',
    removeConfirm: 'Remove?',
    refresh: 'Update',
    refreshing: 'Updating…',
    byHand: 'Added by hand',
    failed: 'failed',
    empty: 'No servers yet. Add a subscription address or a share link to start.',
    noService: 'Waiting for the Paya service to start… If this lasts more than a minute, restart the computer or reinstall Paya.',
    addTitle: 'Add servers',
    addHint: 'Paste a subscription address, or one or more links: vless, vmess, trojan, ss, hy2, wireguard or socks.',
    paste: 'Paste from clipboard',
    settings: 'Settings',
    mux: 'Fewer connections',
    muxHint: 'Shares one connection to the server for many apps (mux). Turn off if a server misbehaves.',
    autoConnect: 'Connect when Windows starts',
    autoConnectHint: 'Only if Paya was connected when the computer shut down.',
    dns: 'DNS server',
    dnsHint: 'A DNS-over-HTTPS address, sent through the tunnel. Leave empty for the default.',
    dnsDefault: 'https://8.8.8.8/dns-query',
    used: 'used',
    of: 'of',
    unlimited: 'Unlimited',
    daysLeft: (d) => d === 1 ? '1 day left' : `${d} days left`,
    expired: 'Expired',
    updated: 'Updated',
    about: (v) => `Paya ${v} · free and open source (GPL-3.0)`,
    modeLabel: 'Route',
    modeGlobal: 'All traffic',
    modeBypass: 'Iran direct',
    modeBypassHint: 'Iranian sites and apps skip the VPN.',
    fastest: 'Fastest server',
    fastestHint: 'Tests all servers when you connect',
    autoSwitch: 'Switch when a server stops working',
    autoSwitchHint: 'Moves to the fastest working server if this one fails for about 45 seconds.',
    iranDns: 'DNS for Iranian sites',
    iranDnsHint: 'Used in Iran direct mode. Leave empty for the defaults (217.218.155.155, 78.157.42.100).',
    rules: 'Iran site list',
    rulesNone: 'Not downloaded yet. It downloads the first time you use Iran direct.',
    rulesAt: (d) => `Updated ${d}. It refreshes itself every few days.`,
    rulesUpdate: 'Update now',
    rulesUpdating: 'Updating…',
    rulesDone: 'Iran site list updated',
    killSwitch: 'Block the internet if Paya drops',
    killSwitchHint: 'If the connection to the server is lost, nothing gets out until Paya reconnects. Turning Paya off lifts the block.',
    blocking: 'Internet is blocked until Paya reconnects. It keeps trying.',
    stopBlocking: 'Turn off and unblock',
    logs: 'Logs',
    logsEmpty: 'Nothing logged yet.',
    copy: 'Copy',
    copied: 'Copied',
  }

  let service = $state(true)
  let status = $state({ state: 'disconnected' })
  let data = $state({ servers: [], subscriptions: [], settings: {} })
  let view = $state('home')
  let busy = $state('')          // '', 'test', 'add', or 'refresh:<id>'
  let armed = $state('')         // id waiting for a second click to remove
  let notice = $state(null)      // { text, kind: 'ok' | 'error' }
  let now = $state(Date.now())
  let addText = $state('')
  let dnsText = $state('')
  let iranDnsText = $state('')
  let rules = $state('')          // Iran rules download time (ISO), '' if none
  let blocking = $state(false)    // the kill switch is holding traffic
  let logLines = $state([])
  let appVersion = $state('')

  const st = $derived(status.state)
  const on = $derived(st === 'connected')
  const pending = $derived(st === 'connecting' || st === 'disconnecting')
  const selected = $derived(data.settings?.selectedId || '')
  const servers = $derived(data.servers || [])
  const subs = $derived(data.subscriptions || [])
  const manual = $derived(servers.filter((s) => !s.subId))
  const mode = $derived(data.settings?.mode === 'bypass-iran' ? 'bypass-iran' : 'global')
  const activeName = $derived(status.profile || (selected === 'auto' ? t.fastest : servers.find((s) => s.id === selected)?.profile.name) || '')
  const rulesDate = $derived(rules && new Date(rules).getUTCFullYear() > 2000 ? new Date(rules).toLocaleDateString() : '')

  function apply(s) {
    if (!s) return
    if (s.status) status = s.status
    if (s.data) data = s.data
    if ('rulesUpdatedAt' in s) rules = s.rulesUpdatedAt
    if ('blocking' in s) blocking = s.blocking
  }

  async function load() {
    try { apply(await Paya.State()); service = true } catch { service = false }
  }

  onMount(() => {
    load()
    Paya.Version().then((v) => (appVersion = v))
    const offs = [
      EventsOn('state', apply),
      EventsOn('status', (s) => (status = s)),
      EventsOn('data', (d) => (data = d)),
      EventsOn('service', (up) => { service = up; if (up) load() }),
    ]
    const timer = setInterval(() => (now = Date.now()), 1000)
    return () => { offs.forEach((off) => off()); clearInterval(timer) }
  })

  function say(text, kind = 'ok') {
    notice = { text, kind }
    setTimeout(() => { if (notice?.text === text) notice = null }, 5000)
  }

  async function run(fn, key = '') {
    if (key) busy = key
    try { return await fn() }
    catch (e) { say(String(e?.message ?? e), 'error') }
    finally { if (key) busy = '' }
  }

  function toggle() {
    if (on || st === 'connecting' || blocking) run(() => Paya.Disconnect())
    else if (st === 'disconnected') run(() => Paya.Connect(selected))
  }

  function choose(id) {
    armed = ''
    if (id === selected && (on || pending)) return
    if (on) run(() => Paya.Connect(id))
    else run(() => Paya.Select(id))
  }

  function remove(id) {
    if (armed !== id) { armed = id; return }
    armed = ''
    run(() => Paya.Delete(id))
  }

  async function openAdd() {
    view = 'add'
    addText = ''
    try {
      const clip = (await ClipboardGetText())?.trim() ?? ''
      if (/^(https?|vless|vmess|trojan|ss|hysteria2|hy2|wireguard|wg|socks):\/\//i.test(clip)) addText = clip
    } catch {}
  }

  async function submitAdd() {
    const msg = await run(() => Paya.Add(addText), 'add')
    if (msg) { say(msg); view = 'home' }
  }

  function openSettings() {
    dnsText = data.settings?.doh || ''
    iranDnsText = (data.settings?.iranDns || []).join(', ')
    view = 'settings'
  }

  function saveIranDNS() {
    if (iranDnsText.trim() !== (data.settings?.iranDns || []).join(', ')) run(() => Paya.SetIranDNS(iranDnsText))
  }

  async function updateRules() {
    if (await run(async () => { await Paya.UpdateRules(); return true }, 'rules')) say(t.rulesDone)
  }

  async function openLogs() {
    view = 'logs'
    logLines = (await run(() => Paya.Logs())) || []
  }

  function saveDNS() {
    if (dnsText.trim() !== (data.settings?.doh || '')) run(() => Paya.SetDoH(dnsText.trim()))
  }

  // Formatting

  function bytes(n) {
    if (!n) return '0 B'
    const u = ['B', 'KB', 'MB', 'GB', 'TB']
    const i = Math.min(Math.floor(Math.log(n) / Math.log(1024)), u.length - 1)
    const v = n / 1024 ** i
    return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${u[i]}`
  }

  function since(iso) {
    const s = Math.max(0, Math.floor((now - Date.parse(iso)) / 1000))
    const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), sec = s % 60
    const pad = (x) => String(x).padStart(2, '0')
    return h ? `${h}:${pad(m)}:${pad(sec)}` : `${m}:${pad(sec)}`
  }

  function latency(sv) {
    if (sv.latencyMs > 0) return { text: `${sv.latencyMs} ms`, kind: sv.latencyMs > 800 ? 'slow' : 'ok' }
    if (sv.latencyMs < 0) return { text: t.failed, kind: 'bad' }
    return { text: '', kind: '' }
  }

  function quota(sub) {
    const i = sub.info
    if (!i) return null
    const used = (i.upload || 0) + (i.download || 0)
    const exp = i.expire && Date.parse(i.expire)
    const hasExp = exp && new Date(exp).getUTCFullYear() > 2000
    const days = hasExp ? Math.ceil((exp - now) / 86400000) : null
    return {
      used,
      total: i.total || 0,
      pct: i.total ? Math.min(100, (used / i.total) * 100) : 0,
      days,
      low: (i.total && used / i.total > 0.9) || (days !== null && days <= 3),
    }
  }
</script>

{#snippet row(sv)}
  {@const lat = latency(sv)}
  <li class="server" class:selected={sv.id === selected} class:live={on && sv.profile.name === status.profile}>
    <button class="pick" onclick={() => choose(sv.id)} aria-pressed={sv.id === selected}>
      <span class="mark" aria-hidden="true"></span>
      <span class="name">{sv.profile.name}</span>
      <span class="proto">{sv.profile.protocol}</span>
      <span class="lat {lat.kind}">{lat.text}</span>
    </button>
    <button class="rm" class:armed={armed === sv.id} onclick={() => remove(sv.id)}
      onblur={() => armed === sv.id && (armed = '')}>
      {armed === sv.id ? t.removeConfirm : t.remove}
    </button>
  </li>
{/snippet}

<main class:on>
  {#if view === 'home'}
    <header>
      <h1>Paya</h1>
      <button class="icon" onclick={openSettings} aria-label={t.settings} title={t.settings}>
        <svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" d="M4 7h10M18 7h2M4 17h2M10 17h10"/><circle cx="16" cy="7" r="2" fill="none" stroke="currentColor" stroke-width="1.6"/><circle cx="8" cy="17" r="2" fill="none" stroke="currentColor" stroke-width="1.6"/></svg>
      </button>
    </header>

    {#if !service}
      <p class="banner error">{t.noService}</p>
    {/if}

    <button class="switch {st}" onclick={toggle} disabled={!service || st === 'disconnecting' || (!servers.length && !on)}
      role="switch" aria-checked={on}>
      <span class="knob" aria-hidden="true"></span>
      <span class="label">{t[st] ?? t.connect}</span>
    </button>

    <div class="mode" role="radiogroup" aria-label={t.modeLabel}>
      <button role="radio" aria-checked={mode === 'global'} class:active={mode === 'global'}
        onclick={() => mode !== 'global' && run(() => Paya.SetMode('global'))}>{t.modeGlobal}</button>
      <button role="radio" aria-checked={mode === 'bypass-iran'} class:active={mode === 'bypass-iran'}
        onclick={() => mode !== 'bypass-iran' && run(() => Paya.SetMode('bypass-iran'))}
        title={t.modeBypassHint}>{t.modeBypass}</button>
    </div>

    <section class="status" aria-live="polite">
      {#if on}
        <p class="where">{t.connected} {t.to} <strong>{status.profile}</strong></p>
        <dl>
          <div><dt>Time</dt><dd>{since(status.since)}</dd></div>
          <div><dt>Ping</dt><dd>{Math.round((status.latency || 0) / 1e6)} ms</dd></div>
          <div><dt>Down</dt><dd>{bytes(status.down)}</dd></div>
          <div><dt>Up</dt><dd>{bytes(status.up)}</dd></div>
        </dl>
        <p class="fine">{status.serverIp}{status.ipv6 ? ' · IPv4 + IPv6' : ' · IPv4'} · {t.via} {status.interface}</p>
      {:else if st === 'connecting'}
        <p class="where">{activeName}</p>
      {:else if status.error}
        <p class="where error">{status.error}</p>
      {:else if activeName}
        <p class="where muted">{activeName}</p>
      {/if}
    </section>

    {#if blocking && !on}
      <div class="banner warn" role="alert">
        <p>{t.blocking}</p>
        <button class="link small" onclick={() => run(() => Paya.Disconnect())}>{t.stopBlocking}</button>
      </div>
    {/if}

    {#if notice}
      <p class="banner {notice.kind}" role="status">{notice.text}</p>
    {/if}

    <section class="list">
      <div class="bar">
        <h2>{t.servers}</h2>
        <button class="link" onclick={() => run(() => Paya.TestAll(), 'test')} disabled={!servers.length || busy === 'test'}>
          {busy === 'test' ? t.testing : t.test}
        </button>
        <button class="link" onclick={openAdd}>{t.add}</button>
      </div>

      <div class="scroll">
        {#if !servers.length && service}
          <p class="empty">{t.empty}</p>
        {/if}

        {#if servers.length > 1}
          <ul class="auto">
            <li class="server" class:selected={selected === 'auto'}>
              <button class="pick" onclick={() => choose('auto')} aria-pressed={selected === 'auto'}>
                <span class="mark" aria-hidden="true"></span>
                <span class="name">{t.fastest}</span>
                <span class="proto">{t.fastestHint}</span>
              </button>
            </li>
          </ul>
        {/if}

        {#each subs as sub (sub.id)}
          {@const q = quota(sub)}
          <div class="group">
            <div class="ghead">
              <h3>{sub.name}</h3>
              <button class="link small" onclick={() => run(() => Paya.Refresh(sub.id), 'refresh:' + sub.id)}
                disabled={busy === 'refresh:' + sub.id}>
                {busy === 'refresh:' + sub.id ? t.refreshing : t.refresh}
              </button>
              <button class="link small quiet" class:armed={armed === sub.id} onclick={() => remove(sub.id)}
                onblur={() => armed === sub.id && (armed = '')}>
                {armed === sub.id ? t.removeConfirm : t.remove}
              </button>
            </div>
            {#if q}
              <div class="quota" class:low={q.low}>
                {#if q.total}
                  <div class="meter"><span style="width:{q.pct}%"></span></div>
                {/if}
                <p class="fine">
                  {#if q.total}{bytes(q.used)} {t.of} {bytes(q.total)}{:else}{bytes(q.used)} {t.used} · {t.unlimited}{/if}
                  {#if q.days !== null} · {q.days > 0 ? t.daysLeft(q.days) : t.expired}{/if}
                </p>
              </div>
            {/if}
            {#if sub.lastError}
              <p class="fine error">{sub.lastError}</p>
            {/if}
            <ul>
              {#each servers.filter((s) => s.subId === sub.id) as sv (sv.id)}
                {@render row(sv)}
              {/each}
            </ul>
          </div>
        {/each}

        {#if manual.length}
          <div class="group">
            <div class="ghead"><h3>{t.byHand}</h3></div>
            <ul>
              {#each manual as sv (sv.id)}
                {@render row(sv)}
              {/each}
            </ul>
          </div>
        {/if}
      </div>
    </section>

  {:else if view === 'add'}
    <header>
      <button class="link" onclick={() => (view = 'home')}>{t.back}</button>
      <h1 class="sub">{t.addTitle}</h1>
    </header>
    <section class="form">
      <p class="hint">{t.addHint}</p>
      <!-- svelte-ignore a11y_autofocus -->
      <textarea bind:value={addText} rows="8" spellcheck="false" autofocus
        placeholder="https://… or vless://…"></textarea>
      {#if notice?.kind === 'error'}
        <p class="banner error">{notice.text}</p>
      {/if}
      <div class="actions">
        <button class="link" onclick={async () => (addText = (await ClipboardGetText()) ?? '')}>{t.paste}</button>
        <button class="primary" onclick={submitAdd} disabled={!addText.trim() || busy === 'add'}>
          {busy === 'add' ? t.adding : t.add}
        </button>
      </div>
    </section>

  {:else if view === 'settings'}
    <header>
      <button class="link" onclick={() => (view = 'home')}>{t.back}</button>
      <h1 class="sub">{t.settings}</h1>
    </header>
    <section class="form">
      <label class="toggle">
        <span><strong>{t.mux}</strong><small>{t.muxHint}</small></span>
        <input type="checkbox" checked={data.settings?.mux} onchange={(e) => run(() => Paya.SetMux(e.currentTarget.checked))} />
      </label>
      <label class="toggle">
        <span><strong>{t.autoConnect}</strong><small>{t.autoConnectHint}</small></span>
        <input type="checkbox" checked={data.settings?.autoConnect} onchange={(e) => run(() => Paya.SetAutoConnect(e.currentTarget.checked))} />
      </label>
      <label class="toggle">
        <span><strong>{t.killSwitch}</strong><small>{t.killSwitchHint}</small></span>
        <input type="checkbox" checked={data.settings?.killSwitch} onchange={(e) => run(() => Paya.SetKillSwitch(e.currentTarget.checked))} />
      </label>
      <label class="toggle">
        <span><strong>{t.autoSwitch}</strong><small>{t.autoSwitchHint}</small></span>
        <input type="checkbox" checked={data.settings?.autoSwitch} onchange={(e) => run(() => Paya.SetAutoSwitch(e.currentTarget.checked))} />
      </label>
      <label class="field">
        <strong>{t.iranDns}</strong>
        <small>{t.iranDnsHint}</small>
        <input type="text" bind:value={iranDnsText} placeholder="217.218.155.155, 78.157.42.100" spellcheck="false"
          onblur={saveIranDNS} onkeydown={(e) => e.key === 'Enter' && e.currentTarget.blur()} />
      </label>
      <div class="field">
        <strong>{t.rules}</strong>
        <small>{rulesDate ? t.rulesAt(rulesDate) : t.rulesNone}</small>
        <button class="link small start" onclick={updateRules} disabled={busy === 'rules'}>
          {busy === 'rules' ? t.rulesUpdating : t.rulesUpdate}
        </button>
      </div>
      <label class="field">
        <strong>{t.dns}</strong>
        <small>{t.dnsHint}</small>
        <input type="text" bind:value={dnsText} placeholder={t.dnsDefault} spellcheck="false"
          onblur={saveDNS} onkeydown={(e) => e.key === 'Enter' && e.currentTarget.blur()} />
      </label>
      {#if notice?.kind === 'error'}
        <p class="banner error">{notice.text}</p>
      {/if}
      <div class="foot">
        <button class="link small" onclick={openLogs}>{t.logs}</button>
        <p class="fine">{t.about(appVersion)}</p>
      </div>
    </section>

  {:else}
    <header>
      <button class="link" onclick={() => (view = 'settings')}>{t.back}</button>
      <h1 class="sub">{t.logs}</h1>
      <button class="link small" onclick={openLogs}>{t.refresh}</button>
      <button class="link small" onclick={() => { ClipboardSetText(logLines.join('\n')); say(t.copied) }}>{t.copy}</button>
    </header>
    <div class="logs">
      {#if !logLines.length}<p class="fine">{t.logsEmpty}</p>{/if}
      {#each logLines as line, i (i)}<p>{line}</p>{/each}
    </div>
  {/if}
</main>

<style>
  main {
    height: 100%;
    display: flex;
    flex-direction: column;
    padding: 18px 20px 0;
  }

  header {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 36px;
    margin-bottom: 14px;
  }
  h1 {
    margin: 0;
    flex: 1;
    font-size: 22px;
    font-weight: 750;
    letter-spacing: -0.01em;
  }
  h1.sub { font-size: 17px; font-weight: 650; }
  .icon {
    color: var(--ink-2);
    width: 36px;
    height: 36px;
    display: grid;
    place-items: center;
    border-radius: 10px;
  }
  .icon:hover { background: var(--surface); color: var(--ink); }

  /* The switch: the one bold element on the page. */
  .switch {
    position: relative;
    width: 100%;
    height: 76px;
    border-radius: 38px;
    background: var(--track);
    display: flex;
    align-items: center;
    padding: 0 28px 0 92px;
    transition: background 0.35s ease;
    flex: none;
  }
  .switch:disabled { cursor: default; opacity: 0.55; }
  .switch .knob {
    position: absolute;
    left: 8px;
    top: 8px;
    width: 60px;
    height: 60px;
    border-radius: 50%;
    background: var(--knob);
    box-shadow: 0 1px 3px rgb(20 40 40 / 0.18);
    transition: left 0.35s cubic-bezier(0.3, 0.7, 0.2, 1);
  }
  .switch .label {
    font-size: 19px;
    font-weight: 650;
    color: var(--ink-2);
    transition: color 0.35s ease;
  }
  .switch.connecting { background: var(--firouzeh-soft); }
  .switch.connecting .knob { left: calc(50% - 30px); animation: breathe 1.4s ease-in-out infinite; }
  .switch.connecting .label { opacity: 0; }
  .switch.connected,
  .switch.disconnecting { background: var(--firouzeh); padding: 0 92px 0 28px; }
  .switch.connected .knob,
  .switch.disconnecting .knob { left: calc(100% - 68px); }
  .switch.connected .label,
  .switch.disconnecting .label { color: #fff; }
  .switch.disconnecting { opacity: 0.7; }
  @keyframes breathe { 50% { transform: scale(0.86); } }

  .status { min-height: 30px; margin: 14px 2px 4px; }
  .where { margin: 0; font-size: 15px; color: var(--ink); overflow-wrap: anywhere; }
  .where strong { font-weight: 650; }
  .muted { color: var(--ink-2); }
  dl {
    display: grid;
    grid-template-columns: repeat(4, 1fr);
    gap: 4px;
    margin: 12px 0 6px;
  }
  dl div { display: flex; flex-direction: column; }
  dt { font-size: 12px; color: var(--ink-3); }
  dd { margin: 0; font-size: 15px; font-weight: 600; }

  .fine { margin: 0; font-size: 12px; color: var(--ink-3); }
  .error { color: var(--pomegranate); }

  .banner {
    margin: 8px 0;
    padding: 9px 12px;
    border-radius: 10px;
    font-size: 13px;
    background: var(--surface);
    border-left: 3px solid var(--lapis);
  }
  .banner.error { border-left-color: var(--pomegranate); color: var(--ink); }
  .banner.warn { border-left-color: var(--saffron); }
  .banner.warn p { margin: 0 0 4px; }

  /* Servers */
  .list {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    margin-top: 10px;
  }
  .bar {
    display: flex;
    align-items: baseline;
    gap: 16px;
    padding: 0 2px 8px;
    border-bottom: 1px solid var(--line);
  }
  h2 { margin: 0; flex: 1; font-size: 15px; font-weight: 650; }
  .link { color: var(--lapis); font-weight: 550; }
  .link:disabled { color: var(--ink-3); cursor: default; }
  .link.small { font-size: 12px; }
  .link.quiet { color: var(--ink-3); }
  .link.armed, .rm.armed { color: var(--pomegranate); }

  .scroll { flex: 1; overflow-y: auto; padding-bottom: 20px; margin: 0 -8px; padding-inline: 8px; }
  .empty { color: var(--ink-2); margin: 18px 2px; }

  .group { margin-top: 14px; }
  .ghead { display: flex; align-items: baseline; gap: 12px; padding: 0 2px; }
  h3 { margin: 0; flex: 1; font-size: 13px; font-weight: 600; color: var(--ink-2); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

  .quota { margin: 6px 2px 4px; }
  .meter { height: 4px; border-radius: 2px; background: var(--track); overflow: hidden; margin-bottom: 4px; }
  .meter span { display: block; height: 100%; background: var(--ink-3); }
  .quota.low .meter span { background: var(--saffron); }
  .quota.low .fine { color: var(--saffron); }

  ul { list-style: none; margin: 6px 0 0; padding: 0; background: var(--surface); border-radius: 12px; overflow: hidden; }
  .server { display: flex; align-items: center; border-top: 1px solid var(--line); }
  .server:first-child { border-top: 0; }
  .pick {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 11px 6px 11px 12px;
    text-align: left;
  }
  .pick:hover { background: color-mix(in srgb, var(--bg) 50%, transparent); }
  .mark {
    flex: none;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    border: 1.5px solid var(--line);
  }
  .selected .mark { border-color: var(--lapis); background: var(--lapis); }
  .live .mark { border-color: var(--firouzeh); background: var(--firouzeh); box-shadow: 0 0 0 3px var(--firouzeh-soft); }
  .name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .selected .name { font-weight: 600; }
  .proto { font-size: 11px; color: var(--ink-3); }
  .lat { font-size: 12px; min-width: 52px; text-align: right; color: var(--ink-2); }
  .lat.slow { color: var(--saffron); }
  .lat.bad { color: var(--pomegranate); }
  .rm {
    font-size: 12px;
    color: var(--ink-3);
    padding: 11px 12px 11px 4px;
    opacity: 0;
    width: 0;
    overflow: hidden;
    white-space: nowrap;
  }
  .server:hover .rm, .rm:focus-visible, .rm.armed { opacity: 1; width: auto; }

  /* Add & settings */
  .form { display: flex; flex-direction: column; gap: 14px; flex: 1; min-height: 0; overflow-y: auto; padding-bottom: 18px; margin: 0 -8px; padding-inline: 8px; }
  .hint { margin: 0; color: var(--ink-2); font-size: 13px; }
  textarea, .field input {
    width: 100%;
    background: var(--surface);
    border: 1px solid var(--line);
    border-radius: 12px;
    padding: 10px 12px;
    font-size: 13px;
    resize: none;
    user-select: text;
    outline: none;
  }
  textarea:focus, .field input:focus { border-color: var(--lapis); }
  .actions { display: flex; align-items: center; justify-content: space-between; }
  .primary {
    background: var(--lapis);
    color: #fff;
    font-weight: 600;
    padding: 9px 22px;
    border-radius: 10px;
  }
  .primary:disabled { opacity: 0.45; cursor: default; }

  .toggle, .field {
    display: flex;
    gap: 14px;
    background: var(--surface);
    border-radius: 12px;
    padding: 12px 14px;
  }
  .toggle { align-items: center; justify-content: space-between; cursor: pointer; }
  .toggle span, .field { flex-direction: column; }
  .toggle span { display: flex; }
  .field { gap: 4px; }
  .toggle strong, .field strong { font-weight: 600; }
  small { color: var(--ink-3); font-size: 12px; }
  .field input { margin-top: 6px; }
  .toggle input {
    appearance: none;
    flex: none;
    width: 40px;
    height: 24px;
    border-radius: 12px;
    background: var(--track);
    position: relative;
    cursor: pointer;
    transition: background 0.2s;
  }
  .toggle input::after {
    content: "";
    position: absolute;
    top: 3px;
    left: 3px;
    width: 18px;
    height: 18px;
    border-radius: 50%;
    background: var(--knob);
    box-shadow: 0 1px 2px rgb(0 0 0 / 0.2);
    transition: left 0.2s;
  }
  .toggle input:checked { background: var(--lapis); }
  .toggle input:checked::after { left: 19px; }
  .foot { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; margin-top: 4px; }
  .start { align-self: flex-start; margin-top: 6px; }

  /* Route: a quiet two-way choice under the switch. */
  .mode {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 4px;
    margin-top: 10px;
    padding: 4px;
    border-radius: 12px;
    background: var(--track);
  }
  .mode button {
    padding: 6px 0;
    border-radius: 9px;
    font-size: 13px;
    font-weight: 550;
    color: var(--ink-2);
  }
  .mode button.active { background: var(--surface); color: var(--ink); box-shadow: 0 1px 2px rgb(20 40 40 / 0.12); }

  ul.auto { margin-top: 14px; }

  .logs {
    flex: 1;
    min-height: 0;
    overflow: auto;
    background: var(--surface);
    border-radius: 12px;
    padding: 10px 12px;
    margin-bottom: 18px;
    user-select: text;
  }
  .logs p { margin: 0 0 6px; font-size: 11.5px; line-height: 1.45; color: var(--ink-2); overflow-wrap: anywhere; }
</style>
