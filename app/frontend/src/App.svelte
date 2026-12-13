<script>
  import { onMount } from 'svelte'
  import * as Pingo from '../wailsjs/go/main/App.js'
  import { EventsOn, ClipboardGetText, ClipboardSetText, BrowserOpenURL } from '../wailsjs/runtime/runtime.js'
  import { en, fa, toFa } from './i18n.js'

  // Language: the user's choice, else Persian when Windows is set to Persian.
  const savedLang = (() => { try { return localStorage.getItem('pingo.lang') } catch { return null } })()
  let lang = $state(savedLang === 'fa' || savedLang === 'en' ? savedLang : (navigator.language || '').toLowerCase().startsWith('fa') ? 'fa' : 'en')
  const t = $derived(lang === 'fa' ? fa : en)
  const num = (x) => (lang === 'fa' ? toFa(x) : String(x))
  $effect(() => {
    document.documentElement.lang = lang
    document.documentElement.dir = lang === 'fa' ? 'rtl' : 'ltr'
    try { localStorage.setItem('pingo.lang', lang) } catch {}
  })

  const protoNames = { vless: 'VLESS', vmess: 'VMess', trojan: 'Trojan', shadowsocks: 'Shadowsocks', hysteria2: 'Hysteria2', wireguard: 'WireGuard', socks: 'SOCKS' }

  let service = $state(true)
  let status = $state({ state: 'disconnected' })
  let data = $state({ servers: [], subscriptions: [], settings: {} })
  let view = $state(globalThis.__previewView || 'home')
  let busy = $state('')          // '', 'test', 'add', 'rules' or 'refresh:<id>'
  let armed = $state('')         // id waiting for a second click to remove
  let menu = $state(globalThis.__previewMenu || '')  // subscription id whose menu is open
  let toast = $state(null)       // { text, kind: 'ok' | 'error' }
  let now = $state(Date.now())
  let addText = $state('')
  let fromLink = $state(false)  // the Add page was opened by a pingo:// link
  let dnsText = $state('')
  let iranDnsText = $state('')
  let rules = $state('')          // Iran rules download time (ISO), '' if none
  let blocking = $state(false)    // the kill switch is holding traffic
  let upd = $state(globalThis.__previewUpdate || null)  // a newer Pingo: { version, page, asset, ready }
  let updating = $state(false)
  let logLines = $state([])
  let appVersion = $state('')
  let rate = $state({ up: 0, down: 0 })
  let lastSample = null
  let toastTimer
  let logBox = $state()

  const st = $derived(status.state)
  const on = $derived(st === 'connected')
  const pending = $derived(st === 'connecting' || st === 'disconnecting')
  const selected = $derived(data.settings?.selectedId || '')
  const servers = $derived(data.servers || [])
  const subs = $derived(data.subscriptions || [])
  const manual = $derived(servers.filter((s) => !s.subId))
  const auto = $derived(selected === 'auto')
  const mode = $derived(data.settings?.mode === 'bypass-iran' ? 'bypass-iran' : 'global')
  const selectedName = $derived(selected === 'auto' ? t.autoCard : servers.find((s) => s.id === selected)?.profile.name || '')
  const rulesDate = $derived(rules && new Date(rules).getUTCFullYear() > 2000 ? new Date(rules).toLocaleDateString(lang === 'fa' ? 'fa-IR' : undefined, { day: 'numeric', month: lang === 'fa' ? 'long' : 'short' }) : '')
  const card = $derived(!service ? 'nosvc' : blocking && !on ? 'blocked' : st)
  const canToggle = $derived(service && st !== 'disconnecting' && (on || pending || blocking || servers.length > 0))

  const addKind = $derived.by(() => {
    const parts = addText.split(/\s+/).filter(Boolean)
    if (!parts.length) return null
    if (/^[[{]/.test(addText.trim()) && addText.includes('"outbounds"')) return { ok: true, text: t.addJson }
    if (parts.length === 1 && /^https?:\/\//i.test(parts[0])) return { ok: true, text: t.addSub }
    const n = parts.filter((p) => /^(vless|vmess|trojan|ss|hysteria2|hy2|wireguard|wg|socks|socks5):\/\//i.test(p)).length
    return n ? { ok: true, text: t.addLinks(n, num(n)) } : { ok: false, text: t.addUnknown }
  })

  function apply(s) {
    if (!s) return
    if (s.status) onStatus(s.status)
    if (s.data) data = s.data
    if ('rulesUpdatedAt' in s) rules = s.rulesUpdatedAt
    if ('blocking' in s) blocking = s.blocking
    if (s.status) upd = s.update || null // a full state: no field means no update
  }

  // Live speed from the once-a-second counters, smoothed so the numbers don't jitter.
  function onStatus(s) {
    const tNow = Date.now()
    if (s.state === 'connected' && lastSample && lastSample.since === s.since) {
      const dt = (tNow - lastSample.t) / 1000
      if (dt > 0.4) {
        const d = Math.max(0, (s.down - lastSample.down) / dt), u = Math.max(0, (s.up - lastSample.up) / dt)
        rate = { down: rate.down * 0.4 + d * 0.6, up: rate.up * 0.4 + u * 0.6 }
      }
    } else if (s.state !== 'connected') {
      rate = { up: 0, down: 0 }
    }
    lastSample = s.state === 'connected' ? { up: s.up, down: s.down, since: s.since, t: tNow } : null
    status = s
  }

  async function load() {
    try { apply(await Pingo.State()); service = true; return true } catch { service = false; return false }
  }

  // The language is kept with the service's settings, so upgrades and reinstalls keep it.
  // (Before 0.2.4 it lived only in the window's storage: move it over once.)
  function syncLang() {
    const l = data.settings?.lang
    if (l === 'en' || l === 'fa') lang = l
    else if (savedLang === 'en' || savedLang === 'fa') Pingo.SetLang(savedLang).catch(() => {})
  }
  function chooseLang(l) {
    lang = l
    Pingo.SetLang(l).catch(() => {})
  }

  // What's new: shown once, the first time the window opens after an upgrade.
  let news = $state('')  // the version whose news is open
  function checkNews(v) {
    if (!/^\d+\.\d+\.\d+$/.test(v)) return  // a development build
    const set = data.settings || {}
    if (set.seenVersion === v) return
    const upgraded = set.seenVersion || data.servers?.length || data.subscriptions?.length
    if (upgraded && t.news[v]) news = v
    else Pingo.SetSeenVersion(v).catch(() => {})  // a fresh install, or nothing to tell
  }
  function closeNews() {
    Pingo.SetSeenVersion(news).catch(() => {})
    news = ''
  }

  onMount(() => {
    const loaded = load()
    loaded.then((ok) => ok && syncLang())
    Pingo.Version().then((v) => {
      appVersion = v
      loaded.then((ok) => ok && checkNews(v))
    }).catch(() => {})
    Pingo.TakeLink().then((l) => l && openLink(l)).catch(() => {})
    const offs = [
      EventsOn('state', apply),
      EventsOn('status', onStatus),
      EventsOn('data', (d) => (data = d)),
      EventsOn('service', (up) => { service = up; if (up) load() }),
      EventsOn('link', openLink),
    ]
    const timer = setInterval(() => (now = Date.now()), 1000)
    const closeMenu = (e) => { if (menu && !e.target.closest?.('.menu-wrap')) { menu = ''; armed = '' } }
    const onKey = (e) => {
      if (e.key !== 'Escape') return
      if (news) closeNews()
      else if (menu) { menu = ''; armed = '' } else if (armed) armed = ''
      else if (view === 'logs') view = 'settings'
      else if (view !== 'home') view = 'home'
    }
    window.addEventListener('pointerdown', closeMenu)
    window.addEventListener('keydown', onKey)
    return () => {
      offs.forEach((off) => off && off())
      clearInterval(timer)
      window.removeEventListener('pointerdown', closeMenu)
      window.removeEventListener('keydown', onKey)
    }
  })

  function say(text, kind = 'ok') {
    toast = { text, kind }
    clearTimeout(toastTimer)
    toastTimer = setTimeout(() => (toast = null), kind === 'error' ? 9000 : 3000)
  }

  async function installUpdate() {
    updating = true
    try {
      await Pingo.InstallUpdate()
    } catch (e) {
      // The service stops while the update installs, which can cut this call short.
      if (!String(e).match(/EOF|closed|reset|broken pipe/i)) { updating = false; say(String(e), 'error') }
    }
  }

  async function checkUpdate() {
    await run(async () => {
      await Pingo.CheckUpdate()
      const s = await Pingo.State()
      apply(typeof s === 'string' ? JSON.parse(s) : s)
      if (!upd) say(t.upToDate)
    }, 'update')
  }

  async function run(fn, key = '') {
    if (key) busy = key
    try { return await fn() }
    catch (e) { say(String(e?.message ?? e), 'error') }
    finally { if (key) busy = '' }
  }

  function toggle() {
    if (on || st === 'connecting' || blocking) run(() => Pingo.Disconnect())
    else if (st === 'disconnected') run(() => Pingo.Connect(selected))
  }

  function choose(id) {
    armed = ''
    if (id === selected && (on || pending)) return
    const sv = servers.find((x) => x.id === id)
    if (on && sv && sv.profile.name === status.profile) { run(() => Pingo.Select(id)); return }
    if (on) run(() => Pingo.Connect(id))
    else run(() => Pingo.Select(id))
  }

  // Turning automatic off keeps the server in use (or the quickest one), so nothing reconnects.
  function setAuto(v) {
    if (v) { run(() => Pingo.Select('auto')); return }
    const live = on && servers.find((x) => x.profile.name === status.profile)
    const tested = servers.filter((x) => x.latencyMs > 0).sort((x, y) => x.latencyMs - y.latencyMs)
    const pick = live || tested[0] || servers[0]
    if (pick) run(() => Pingo.Select(pick.id))
  }

  function remove(id) {
    if (armed !== id) { armed = id; return }
    armed = ''
    menu = ''
    run(() => Pingo.Delete(id))
  }

  // A pingo:// link only fills in the Add page; the user still presses Add.
  function openLink(text) {
    menu = ''
    armed = ''
    addText = text
    fromLink = true
    view = 'add'
  }

  async function openAdd() {
    view = 'add'
    fromLink = false
    addText = ''
    try {
      const clip = (await ClipboardGetText())?.trim() ?? ''
      if (/^(https?|vless|vmess|trojan|ss|hysteria2|hy2|wireguard|wg|socks):\/\//i.test(clip)) addText = clip
    } catch {}
  }

  async function submitAdd() {
    const msg = await run(() => Pingo.Add(addText), 'add')
    if (msg) { say(msg); view = 'home' }
  }

  function openSettings() {
    dnsText = data.settings?.doh || ''
    iranDnsText = (data.settings?.iranDns || []).join(', ')
    view = 'settings'
  }

  async function saveIranDNS() {
    if (iranDnsText.trim() === (data.settings?.iranDns || []).join(', ')) return
    if (await run(async () => { await Pingo.SetIranDNS(iranDnsText); return true })) say(t.saved)
  }

  async function saveDNS() {
    if (dnsText.trim() === (data.settings?.doh || '')) return
    if (await run(async () => { await Pingo.SetDoH(dnsText.trim()); return true })) say(t.saved)
  }

  async function updateRules() {
    if (await run(async () => { await Pingo.UpdateRules(); return true }, 'rules')) say(t.rulesDone)
  }

  // Data use by app: read every two seconds while the page is open.
  let use = $state(null)
  let useDays = $state(Number(localStorage.getItem('pingo.usageDays') ?? 7))
  async function loadUsage() {
    const days = useDays
    try {
      const r = await Pingo.Usage(days)
      if (days === useDays) use = r
    } catch {}
  }
  function setUseDays(n) {
    useDays = n
    localStorage.setItem('pingo.usageDays', String(n))
    loadUsage()
  }
  function openUsage() {
    armed = ''
    view = 'usage'
    loadUsage()
  }
  $effect(() => {
    if (view !== 'usage') return
    const id = setInterval(loadUsage, 2000)
    return () => clearInterval(id)
  })
  async function resetUsage() {
    if (armed !== 'usage') { armed = 'usage'; return }
    armed = ''
    if (await run(async () => { await Pingo.ResetUsage(); return true })) { say(t.usageResetDone); loadUsage() }
  }
  const useRows = $derived.by(() => {
    if (!use) return []
    const rows = (use.apps || []).map((a) => ({
      key: a.key,
      name: a.key === '?' ? t.usageUnknown : t.winApps[a.key] || a.name || a.key,
      hint: a.key === '?' ? t.usageUnknownHint : a.kind === 'service' ? t.usageWindows : '',
      vpn: (a.vpnUp || 0) + (a.vpnDown || 0),
      direct: (a.directUp || 0) + (a.directDown || 0),
    }))
    const pingo = (use.pingoUp || 0) + (use.pingoDown || 0)
    if (pingo > 0) rows.push({ key: 'pingo', name: t.usagePingo, hint: t.usagePingoHint, vpn: pingo, direct: 0 })
    rows.sort((a, b) => b.vpn - a.vpn || b.direct - a.direct)
    return rows.filter((r) => r.vpn + r.direct > 0)
  })
  const useTop = $derived(Math.max(1, ...useRows.map((r) => r.vpn)))
  const useSince = $derived(use?.since ? new Date(use.since).toLocaleDateString(lang === 'fa' ? 'fa-IR' : undefined, { day: 'numeric', month: lang === 'fa' ? 'long' : 'short' }) : '')

  async function openLogs() {
    view = 'logs'
    logLines = (await run(() => Pingo.Logs())) || []
    requestAnimationFrame(() => logBox && (logBox.scrollTop = logBox.scrollHeight))
  }

  function copy(text) {
    ClipboardSetText(text)
    say(t.copied)
  }

  // Formatting

  function sizeParts(n) {
    const u = t.units
    if (!n || n < 1) return { v: num(0), u: u[0] }
    const i = Math.min(Math.floor(Math.log(n) / Math.log(1024)), u.length - 1)
    const v = n / 1024 ** i
    return { v: num(v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)), u: u[i] }
  }

  function bytes(n) {
    const p = sizeParts(n)
    return `${p.v} ${p.u}`
  }

  function speed(n) {
    const p = sizeParts(n)
    return { v: p.v, u: t.perSec(p.u) }
  }

  function since(iso) {
    const s = Math.max(0, Math.floor((now - Date.parse(iso)) / 1000))
    const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), sec = s % 60
    const pad = (x) => String(x).padStart(2, '0')
    return num(h ? `${h}:${pad(m)}:${pad(sec)}` : `${m}:${pad(sec)}`)
  }

  function latency(sv) {
    if (sv.latencyMs > 0) return { text: `${num(sv.latencyMs)} ms`, kind: sv.latencyMs > 800 ? 'slow' : '' }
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
    const frac = i.total ? used / i.total : 0
    const expired = days !== null && days <= 0
    return {
      usage: i.total ? t.quotaOf(bytes(used), bytes(i.total)) : t.quotaUnlimited(bytes(used)),
      left: days === null ? '' : expired ? t.expired : days === 1 && exp - now < 86400000 / 2 ? t.expiresToday : t.daysLeft(num(days)),
      pct: i.total ? Math.min(100, frac * 100) : 0,
      total: i.total || 0,
      level: expired || frac >= 1 ? 'bad' : frac > 0.9 || (days !== null && days <= 3) ? 'low' : '',
    }
  }

  // "🇩🇪 Server One" → flag + "Server One", so names line up whether or not they carry a flag.
  function splitFlag(name) {
    const m = /^((?:\p{Regional_Indicator}{2})|🏴[\u{E0061}-\u{E007A}]+\u{E007F})\s*(.*)$/u.exec(name || '')
    return m ? { flag: m[1], rest: m[2] || name } : { flag: '', rest: name || '' }
  }
</script>

{#snippet icon(name, size = 18)}
  <svg viewBox="0 0 24 24" width={size} height={size} aria-hidden="true" fill="none" stroke="currentColor"
    stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" class="ic {name === 'back' || name === 'chev' || name === 'split' ? 'flip' : ''}">
    {#if name === 'settings'}
      <path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/>
    {:else if name === 'usage'}
      <path d="M5 20V12M12 20V5M19 20v-5" />
    {:else if name === 'plus'}
      <path d="M12 5v14M5 12h14"/>
    {:else if name === 'gauge'}
      <path d="M4.5 16a8 8 0 1 1 15 0"/><path d="M12 13l3.5-4"/><circle cx="12" cy="13.5" r="1" fill="currentColor"/>
    {:else if name === 'refresh'}
      <path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><path d="M19.5 4.5v4h-4"/>
    {:else if name === 'more'}
      <circle cx="6" cy="12" r="1.3" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.3" fill="currentColor" stroke="none"/><circle cx="18" cy="12" r="1.3" fill="currentColor" stroke="none"/>
    {:else if name === 'check'}
      <path d="M6 12.5l4 4 8-9"/>
    {:else if name === 'x'}
      <path d="M7 7l10 10M17 7L7 17"/>
    {:else if name === 'back'}
      <path d="M15 5l-7 7 7 7"/>
    {:else if name === 'bolt'}
      <path d="M13 3L5 13.5h6L10 21l8-10.5h-6z"/>
    {:else if name === 'down'}
      <path d="M12 5v14M6 13l6 6 6-6"/>
    {:else if name === 'up'}
      <path d="M12 19V5M6 11l6-6 6 6"/>
    {:else if name === 'globe'}
      <circle cx="12" cy="12" r="8.5"/><path d="M3.5 12h17M12 3.5c2.4 2.3 3.5 5.2 3.5 8.5s-1.1 6.2-3.5 8.5c-2.4-2.3-3.5-5.2-3.5-8.5S9.6 5.8 12 3.5z"/>
    {:else if name === 'split'}
      <path d="M5 5v5a4 4 0 0 0 4 4h10M15 10l4 4-4 4"/><path d="M5 19v-3"/>
    {:else if name === 'copy'}
      <rect x="8.5" y="8.5" width="11" height="11" rx="2"/><path d="M15.5 8.5V6.5a2 2 0 0 0-2-2h-7a2 2 0 0 0-2 2v7a2 2 0 0 0 2 2h2"/>
    {:else if name === 'trash'}
      <path d="M5 7h14M10 7V5h4v2M7 7l1 12h8l1-12"/>
    {:else if name === 'paste'}
      <rect x="6" y="5" width="12" height="15" rx="2"/><path d="M9.5 5V3.5h5V5M9.5 11h5M9.5 15h5"/>
    {:else if name === 'logs'}
      <path d="M5 6h14M5 10h14M5 14h9M5 18h6"/>
    {:else if name === 'chev'}
      <path d="M9 5l7 7-7 7"/>
    {/if}
  </svg>
{/snippet}

{#snippet name(text)}
  {@const n = splitFlag(text)}
  {#if n.flag}<span class="flag" aria-hidden="true">{n.flag}</span>{/if}<span class="nm" dir="auto">{n.rest}</span>
{/snippet}

{#snippet row(sv)}
  {@const lat = latency(sv)}
  {@const isSel = sv.id === selected}
  {@const isLive = on && sv.profile.name === status.profile}
  {@const n = splitFlag(sv.profile.name)}
  <li class="server" class:selected={isSel} class:live={isLive} class:auto>
    <button class="pick" onclick={() => choose(sv.id)} aria-pressed={isSel}>
      {#if !auto}<span class="radio" aria-hidden="true">{#if isSel || isLive}{@render icon('check', 13)}{/if}</span>{/if}
      {#if n.flag}<span class="flag" aria-hidden="true">{n.flag}</span>{/if}
      <span class="label">
        <span class="title"><span class="nm" dir="auto">{n.rest}</span></span>
        <span class="meta">{protoNames[sv.profile.protocol] || sv.profile.protocol}</span>
      </span>
      {#if isLive && auto}<span class="inuse">{t.inUse}</span>{/if}
      {#if busy === 'test'}
        <span class="lat"><span class="dots" aria-hidden="true"></span></span>
      {:else if lat.text}
        <span class="lat {lat.kind}">{lat.text}</span>
      {/if}
    </button>
    <button class="rm" class:armed={armed === sv.id} onclick={() => remove(sv.id)}
      onblur={() => armed === sv.id && (armed = '')} aria-label={t.removeServer(sv.profile.name)} title={t.remove}>
      {#if armed === sv.id}{t.removeConfirm}{:else}{@render icon('x', 15)}{/if}
    </button>
  </li>
{/snippet}

{#snippet toggleRow(label, hint, checked, onchange)}
  <label class="setting">
    <span class="label"><span class="title">{label}</span><span class="hint">{hint}</span></span>
    <input type="checkbox" class="sw" {checked} onchange={(e) => onchange(e.currentTarget.checked)} />
  </label>
{/snippet}

<main>
  {#if view === 'home'}
    <header class="top">
      <span class="brand"><span class="logo" aria-hidden="true"></span>{t.brand}</span>
      <button class="iconbtn" onclick={openUsage} aria-label={t.usage} title={t.usage}>{@render icon('usage', 20)}</button>
      <button class="iconbtn" onclick={openSettings} aria-label={t.settings} title={t.settings}>{@render icon('settings', 20)}</button>
    </header>

    {#if upd && (upd.ready || !upd.asset)}
      <div class="update" role="status">
        <span dir="auto">{updating ? t.appUpdating : upd.ready ? t.updateReady(upd.version) : t.updateOut(upd.version)}</span>
        {#if upd.ready}
          <button class="chip strong" disabled={updating} onclick={installUpdate}>{t.updateNow}</button>
        {:else}
          <button class="chip strong" onclick={() => BrowserOpenURL(upd.page)}>{t.updateDownload}</button>
        {/if}
      </div>
    {/if}

    <!-- The status card: the one bold thing in the window. -->
    <section class="card {card}" aria-live="polite">
      <div class="headline">
        <div class="what">
          <h1>
            {#if card === 'nosvc'}{t.noServiceTitle}
            {:else if card === 'blocked'}{t.blockedTitle}
            {:else if st === 'connected'}{t.connected}
            {:else if st === 'connecting'}{t.connecting}
            {:else if st === 'disconnecting'}{t.disconnecting}
            {:else}{t.notConnected}{/if}
          </h1>
          <p class="sub">
            {#if card === 'nosvc'}{t.noServiceText}
            {:else if card === 'blocked'}{t.blockedText}
            {:else if on}{@render name(status.profile)}{#if selected === 'auto'}<span class="tag" title={t.autoTagHint}>{t.autoTag}</span>{/if}
            {:else if st === 'connecting'}{#if auto && !status.profile}{t.findingTesting}{:else}{@render name(status.profile || selectedName)}{/if}
            {:else if status.error}<span class="err" title={status.error}>{status.error}</span>
            {:else if selectedName}{@render name(selectedName)}
            {:else if !servers.length}{t.noServerYet}{/if}
          </p>
        </div>
        <button class="power" class:is-on={on || st === 'connecting' || card === 'blocked'} onclick={toggle} disabled={!canToggle}
          role="switch" aria-checked={on} aria-label={on ? t.connected : t.notConnected}>
          <span class="knob"></span>
        </button>
      </div>

      {#if on}
        {@const d = speed(rate.down)}
        {@const u = speed(rate.up)}
        <dl class="stats" title={t.totals(bytes(status.down), bytes(status.up))}>
          <div><dt title={t.down}>{@render icon('down', 13)}{t.downShort}</dt><dd>{d.v}<small>{d.u}</small></dd></div>
          <div><dt title={t.up}>{@render icon('up', 13)}{t.upShort}</dt><dd>{u.v}<small>{u.u}</small></dd></div>
          <div><dt>{t.ping}</dt><dd>{num(Math.round((status.latency || 0) / 1e6))}<small>ms</small></dd></div>
          <div><dt>{t.time}</dt><dd>{since(status.since)}</dd></div>
        </dl>
      {:else if card === 'blocked'}
        <button class="unblock" onclick={() => run(() => Pingo.Disconnect())}>{t.unblock}</button>
      {/if}
      {#if st === 'connecting'}<span class="progress" aria-hidden="true"></span>{/if}
    </section>

    {#if service}
    <div class="route" role="radiogroup" aria-label={t.route}>
      <button role="radio" aria-checked={mode === 'global'} class:active={mode === 'global'} title={t.routeAllHint}
        onclick={() => mode !== 'global' && run(() => Pingo.SetMode('global'))}>
        <span class="route-name">{@render icon('globe', 16)}{t.routeAll}</span><span class="route-sub">{t.routeAllSub}</span></button>
      <button role="radio" aria-checked={mode === 'bypass-iran'} class:active={mode === 'bypass-iran'} title={t.routeIranHint}
        onclick={() => mode !== 'bypass-iran' && run(() => Pingo.SetMode('bypass-iran'))}>
        <span class="route-name">{@render icon('split', 16)}{t.routeIran}</span><span class="route-sub">{t.routeIranSub}</span></button>
    </div>
    {/if}

    {#if servers.length}
      <div class="section-head">
        <h2>{t.servers}</h2>
        <button class="chip" onclick={() => run(() => Pingo.TestAll(), 'test')} disabled={busy === 'test'} title={t.testHint}>
          {@render icon('gauge', 16)}{busy === 'test' ? t.testing : t.test}
        </button>
        <button class="chip strong" onclick={openAdd}>{@render icon('plus', 16)}{t.add}</button>
      </div>

      <div class="scroll">
        {#if servers.length > 1}
          <label class="group setting autobox">
            <span class="label">
              <span class="title">{t.autoTitle}</span>
              <span class="hint">{auto ? t.autoOn : t.autoOff}</span>
            </span>
            <input type="checkbox" class="sw" checked={auto} onchange={(e) => setAuto(e.currentTarget.checked)} />
          </label>
        {/if}

        {#each subs as sub (sub.id)}
          {@const q = quota(sub)}
          {@const list = servers.filter((s) => s.subId === sub.id)}
          <section class="group-wrap">
            <div class="group-head">
              <div class="label">
                <h3 title={sub.name} dir="auto">{sub.name}</h3>
                {#if sub.lastError}
                  <p class="meta bad" title={sub.lastError}>{t.updateFailed}</p>
                {:else if q}
                  <p class="meta {q.level}">{q.usage}{#if q.left}<span class="sep" aria-hidden="true"></span>{q.left}{/if}</p>
                {/if}
              </div>
              <button class="iconbtn sm" class:spin={busy === 'refresh:' + sub.id} disabled={busy === 'refresh:' + sub.id}
                onclick={() => run(() => Pingo.Refresh(sub.id), 'refresh:' + sub.id)} aria-label={t.update} title={t.update}>
                {@render icon('refresh', 17)}
              </button>
              <div class="menu-wrap">
                <button class="iconbtn sm" onclick={() => { menu = menu === sub.id ? '' : sub.id; armed = '' }}
                  aria-label={t.subMenu(sub.name)} aria-expanded={menu === sub.id} aria-haspopup="menu">{@render icon('more', 18)}</button>
                {#if menu === sub.id}
                  <div class="menu" role="menu">
                    <button role="menuitem" onclick={() => { copy(sub.url); menu = '' }}>{@render icon('copy', 16)}{t.copyAddress}</button>
                    <button role="menuitem" class="danger" class:armed={armed === sub.id} onclick={() => remove(sub.id)}>
                      {@render icon('trash', 16)}{armed === sub.id ? t.removeSubConfirm : t.removeSub}
                    </button>
                  </div>
                {/if}
              </div>
            </div>
            {#if q && q.total}
              <div class="meter {q.level}" role="meter" aria-valuenow={Math.round(q.pct)} aria-valuemin="0" aria-valuemax="100" aria-label={q.usage}>
                <span style="inline-size:{q.pct}%"></span>
              </div>
            {/if}
            {#if list.length}
              <ul class="group">
                {#each list as sv (sv.id)}{@render row(sv)}{/each}
              </ul>
            {/if}
          </section>
        {/each}

        {#if manual.length}
          <section class="group-wrap">
            <div class="group-head"><div class="label"><h3>{t.byHand}</h3></div></div>
            <ul class="group">
              {#each manual as sv (sv.id)}{@render row(sv)}{/each}
            </ul>
          </section>
        {/if}
      </div>
    {:else if service}
      <div class="empty">
        <h2>{t.emptyTitle}</h2>
        <p>{t.emptyText}</p>
        <button class="primary" onclick={openAdd}>{@render icon('plus', 18)}{t.emptyAction}</button>
      </div>
    {/if}

  {:else if view === 'add'}
    <header class="top">
      <button class="iconbtn" onclick={() => (view = 'home')} aria-label={t.back} title={t.back}>{@render icon('back', 20)}</button>
      <h1 class="page">{t.addTitle}</h1>
    </header>
    <section class="page-body">
      <p class="lead">{fromLink ? t.addFromLink : t.addHint}</p>
      {#if !fromLink}<p class="lead kinds">{t.addKinds}</p>{/if}
      <div class="input-box">
        <!-- svelte-ignore a11y_autofocus -->
        <textarea dir="ltr" bind:value={addText} rows="7" spellcheck="false" autofocus aria-label={t.addTitle}
          placeholder={t.addPlaceholder}
          onkeydown={(e) => e.key === 'Enter' && (e.ctrlKey || e.metaKey) && addText.trim() && submitAdd()}></textarea>
        <button class="chip inbox" onclick={async () => (addText = ((await ClipboardGetText()) ?? '').trim())}>{@render icon('paste', 15)}{t.paste}</button>
      </div>
      {#if addKind}
        <p class="detect" class:bad={!addKind.ok}>{#if addKind.ok}{@render icon('check', 15)}{/if}{addKind.text}</p>
      {/if}
      <button class="primary wide" onclick={submitAdd} disabled={!addText.trim() || busy === 'add'}>
        {busy === 'add' ? t.adding : t.add}
      </button>
    </section>

  {:else if view === 'settings'}
    <header class="top">
      <button class="iconbtn" onclick={() => (view = 'home')} aria-label={t.back} title={t.back}>{@render icon('back', 20)}</button>
      <h1 class="page">{t.settings}</h1>
    </header>
    <section class="page-body scroll">
      <h2 class="sec">{t.secLanguage}</h2>
      <div class="route seg" role="radiogroup" aria-label={t.secLanguage}>
        <button role="radio" aria-checked={lang === 'en'} class:active={lang === 'en'} onclick={() => chooseLang('en')} lang="en">English</button>
        <button role="radio" aria-checked={lang === 'fa'} class:active={lang === 'fa'} onclick={() => chooseLang('fa')} lang="fa">فارسی</button>
      </div>

      <h2 class="sec">{t.secConnection}</h2>
      <div class="group">
        {@render toggleRow(t.killSwitch, t.killSwitchHint, data.settings?.killSwitch, (v) => run(() => Pingo.SetKillSwitch(v)))}
        {@render toggleRow(t.autoSwitch, t.autoSwitchHint, data.settings?.autoSwitch, (v) => run(() => Pingo.SetAutoSwitch(v)))}
        {@render toggleRow(t.autoConnect, t.autoConnectHint, data.settings?.autoConnect, (v) => run(() => Pingo.SetAutoConnect(v)))}
        {@render toggleRow(t.mux, t.muxHint, data.settings?.mux, (v) => run(() => Pingo.SetMux(v)))}
      </div>

      <h2 class="sec">{t.secIran}</h2>
      <div class="group">
        <label class="setting col">
          <span class="label"><span class="title">{t.iranDns}</span><span class="hint">{t.iranDnsHint}</span></span>
          <input type="text" dir="ltr" bind:value={iranDnsText} placeholder="217.218.155.155, 78.157.42.100" spellcheck="false"
            onblur={saveIranDNS} onkeydown={(e) => e.key === 'Enter' && e.currentTarget.blur()} />
        </label>
        <div class="setting">
          <span class="label"><span class="title">{t.rules}</span><span class="hint">{rulesDate ? t.rulesAt(rulesDate) : t.rulesNone}</span></span>
          <button class="chip" onclick={updateRules} disabled={busy === 'rules'} class:spin={busy === 'rules'}>
            {@render icon('refresh', 15)}{busy === 'rules' ? t.updating : t.update}
          </button>
        </div>
      </div>

      <h2 class="sec">{t.secAdvanced}</h2>
      <div class="group">
        <label class="setting col">
          <span class="label"><span class="title">{t.dns}</span><span class="hint">{t.dnsHint}</span></span>
          <input type="text" dir="ltr" bind:value={dnsText} placeholder={t.dnsDefault} spellcheck="false"
            onblur={saveDNS} onkeydown={(e) => e.key === 'Enter' && e.currentTarget.blur()} />
        </label>
      </div>

      <h2 class="sec">{t.secAbout}</h2>
      <div class="group">
        <button class="setting link-row" onclick={openLogs}>
          <span class="label"><span class="title">{t.logs}</span><span class="hint">{t.logsHint}</span></span>
          {@render icon('chev', 18)}
        </button>
        <div class="setting">
          <span class="label"><span class="title">{t.version(appVersion)}</span><span class="hint">{t.license}</span></span>
          <button class="chip" disabled={busy === 'update'} onclick={checkUpdate}>{busy === 'update' ? t.checking : t.checkUpdates}</button>
        </div>
      </div>
    </section>

  {:else if view === 'usage'}
    <header class="top">
      <button class="iconbtn" onclick={() => (view = 'home')} aria-label={t.back} title={t.back}>{@render icon('back', 20)}</button>
      <h1 class="page">{t.usage}</h1>
    </header>
    <section class="page-body scroll">
      <div class="route seg use-range" role="radiogroup" aria-label={t.usage}>
        {#each t.usageRanges as [n, label] (n)}
          <button role="radio" aria-checked={useDays === n} class:active={useDays === n} onclick={() => setUseDays(n)}>{label}</button>
        {/each}
      </div>
      {#if use}
        {@const total = sizeParts((use.vpnUp || 0) + (use.vpnDown || 0))}
        <div class="use-total">
          <p class="big"><span class="v">{total.v}</span> <span class="u">{total.u}</span> <span class="what">{t.usageTotal}</span></p>
          <p class="sub">{t.usageDownUp(bytes(use.vpnDown), bytes(use.vpnUp))}</p>
          {#if useDays === 0 || useDays > 1}<p class="sub">{t.usageSince(useSince)}</p>{/if}
        </div>
        {#if useRows.length}
          <ul class="group use-list">
            {#each useRows as r (r.key)}
              <li class="use-row">
                <div class="line">
                  <span class="name" title={r.key.startsWith('svc:') || r.key === '?' || r.key === 'pingo' ? r.name : r.key}><span dir="auto">{r.name}</span></span>
                  <span class="amt">{bytes(r.vpn)}</span>
                </div>
                <div class="bar" aria-hidden="true"><span style="inline-size: {(r.vpn / useTop) * 100}%"></span></div>
                {#if r.hint || r.direct}
                  <div class="line small">
                    <span class="hint">{r.hint}</span>
                    {#if r.direct}<span class="direct">{t.usageDirect(bytes(r.direct))}</span>{/if}
                  </div>
                {/if}
              </li>
            {/each}
          </ul>
        {:else}
          <p class="use-empty">{t.usageEmpty}</p>
        {/if}
        <p class="use-note">{t.usageNote}</p>
        <button class="chip use-reset" class:armed={armed === 'usage'} onclick={resetUsage}
          onblur={() => armed === 'usage' && (armed = '')}>{armed === 'usage' ? t.usageResetConfirm : t.usageReset}</button>
      {/if}
    </section>

  {:else}
    <header class="top">
      <button class="iconbtn" onclick={() => (view = 'settings')} aria-label={t.back} title={t.back}>{@render icon('back', 20)}</button>
      <h1 class="page">{t.logs}</h1>
      <button class="iconbtn" onclick={openLogs} aria-label={t.refresh} title={t.refresh}>{@render icon('refresh', 18)}</button>
      <button class="iconbtn" onclick={() => copy(logLines.join('\n'))} aria-label={t.copy} title={t.copy}>{@render icon('copy', 18)}</button>
    </header>
    <div class="logs" dir="ltr" bind:this={logBox}>
      {#if !logLines.length}<p class="none">{t.logsEmpty}</p>{/if}
      {#each logLines as line, i (i)}
        <p class:warn={/\bWARN\b/.test(line)} class:bad={/\bERROR\b/.test(line)}>{line}</p>
      {/each}
    </div>
  {/if}

  {#if news && t.news[news]}
    <div class="news-back" role="presentation" onclick={(e) => e.target === e.currentTarget && closeNews()}>
      <div class="news" role="dialog" aria-modal="true" aria-labelledby="news-title">
        <h2 id="news-title">{t.newsTitle(num(news))}</h2>
        <ul>
          {#each t.news[news] as item, i (i)}<li>{item}</li>{/each}
        </ul>
        <button class="news-ok" onclick={closeNews}>{t.newsOk}</button>
      </div>
    </div>
  {/if}

  {#if toast}
    <div class="toast {toast.kind}" role={toast.kind === 'error' ? 'alert' : 'status'}>
      <span dir="auto">{toast.text}</span>
      <button class="iconbtn sm" onclick={() => (toast = null)} aria-label={t.dismiss}>{@render icon('x', 15)}</button>
    </div>
  {/if}
</main>

<style>
  main {
    position: relative;
    height: 100%;
    display: flex;
    flex-direction: column;
    padding: 10px 16px 0;
  }

  .ic { flex: none; display: block; }
  :global([dir="rtl"]) .flip { transform: scaleX(-1); }
  .seg { margin-top: 0; }
  .sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }

  /* Header */
  .top {
    display: flex;
    align-items: center;
    gap: 6px;
    min-height: 44px;
    margin-bottom: 8px;
    flex: none;
  }
  .brand {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 9px;
    font-size: 18px;
    font-weight: 700;
    letter-spacing: -0.01em;
    padding-inline-start: 2px;
  }
  .logo {
    width: 20px;
    height: 20px;
    border-radius: 6px;
    background: var(--firouzeh);
    background-image: radial-gradient(circle, #fff 0 2.6px, transparent 3px), radial-gradient(circle, transparent 0 4.6px, #fff 5px 6.6px, transparent 7px);
  }
  h1.page { flex: 1; margin: 0; font-size: 17px; font-weight: 650; }
  .iconbtn {
    flex: none;
    display: grid;
    place-items: center;
    width: 36px;
    height: 36px;
    border-radius: 10px;
    color: var(--ink-2);
    transition: background 0.15s, color 0.15s;
  }
  .iconbtn:hover:not(:disabled) { background: var(--surface); color: var(--ink); }
  .iconbtn.sm { width: 32px; height: 32px; border-radius: 8px; }
  .iconbtn:disabled { opacity: 0.6; }

  /* Status card */
  .card {
    position: relative;
    flex: none;
    background: var(--surface);
    border-radius: 18px;
    padding: 18px;
    padding-inline-start: 20px;
    box-shadow: var(--shadow);
    overflow: hidden;
    transition: background 0.4s ease, color 0.4s ease;
  }
  .headline { display: flex; align-items: center; gap: 16px; }
  .what { flex: 1; min-width: 0; }
  .card h1 { margin: 0; font-size: 21px; font-weight: 700; letter-spacing: -0.01em; line-height: 1.25; }
  .card .sub {
    margin: 4px 0 0;
    min-height: 20px;
    font-size: 14px;
    color: var(--ink-2);
    display: flex;
    align-items: center;
    min-width: 0;
  }
  .card .sub .err {
    color: var(--pomegranate);
    display: -webkit-box;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .card.connected, .card.disconnecting { background: var(--on-card); color: var(--on-card-ink); }
  .card.connected .sub, .card.disconnecting .sub { color: var(--on-card-ink-2); }
  .card.blocked { background: var(--saffron-soft); box-shadow: inset 0 0 0 1px var(--saffron-line); }
  .card.blocked .sub, .card.nosvc .sub { display: block; }
  .card.nosvc { box-shadow: inset 0 0 0 1px var(--line); }

  /* The power switch */
  .power {
    position: relative;
    flex: none;
    width: 64px;
    height: 36px;
    border-radius: 18px;
    background: var(--track);
    transition: background 0.3s ease;
  }
  .power .knob {
    position: absolute;
    inset-block-start: 3px;
    inset-inline-start: 3px;
    width: 30px;
    height: 30px;
    border-radius: 50%;
    background: var(--knob);
    box-shadow: 0 1px 3px rgb(0 0 0 / 0.22);
    transition: inset-inline-start 0.3s cubic-bezier(0.3, 0.7, 0.2, 1);
  }
  .power.is-on { background: var(--on-track); }
  .power.is-on .knob { inset-inline-start: 31px; }
  .card.connecting .power { animation: wait 1.1s ease-in-out infinite alternate; }
  @keyframes wait { to { opacity: 0.55; } }
  .card.blocked .power.is-on { background: var(--saffron); }
  .power:disabled { opacity: 0.45; }
  .card.connected .power:focus-visible { outline-color: var(--on-card-ink); }

  .stats {
    display: grid;
    grid-template-columns: 1fr 1fr 0.8fr 1fr;
    gap: 8px;
    margin: 16px 0 0;
    padding-top: 14px;
    border-top: 1px solid rgb(255 255 255 / 0.18);
  }
  .stats div { min-width: 0; }
  .stats dt {
    display: flex;
    align-items: center;
    gap: 2px;
    height: 16px;
    font-size: 12px;
    color: var(--on-card-ink-2);
  }
  .stats dd { margin: 2px 0 0; font-size: 16px; font-weight: 650; white-space: nowrap; }
  .stats small { font-size: 11.5px; font-weight: 500; margin-inline-start: 3px; color: var(--on-card-ink-2); }

  .unblock {
    margin-top: 12px;
    padding: 8px 14px;
    border-radius: 10px;
    font-weight: 600;
    background: var(--surface);
    box-shadow: inset 0 0 0 1px var(--saffron-line);
  }
  .unblock:hover { background: var(--hover); }

  .progress {
    position: absolute;
    inset-inline: 0;
    inset-block-end: 0;
    height: 3px;
    background: linear-gradient(90deg, transparent, var(--firouzeh), transparent) no-repeat;
    background-size: 40% 100%;
    animation: slide 1.3s ease-in-out infinite;
  }
  @keyframes slide { from { background-position: -60% 0; } to { background-position: 160% 0; } }

  /* Route */
  .route {
    flex: none;
    display: grid;
    /* the second choice carries the longer name and explanation */
    grid-template-columns: minmax(0, 1fr) minmax(0, 1.35fr);
    gap: 4px;
    margin-top: 12px;
    padding: 4px;
    border-radius: 13px;
    background: var(--track);
  }
  .route button {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2px;
    padding: 7px 8px;
    border-radius: 10px;
    font-size: 13.5px;
    font-weight: 600;
    color: var(--ink-2);
    transition: background 0.15s, color 0.15s;
  }
  .route button:hover:not(.active) { color: var(--ink); }
  .route-name { display: flex; align-items: center; gap: 7px; }
  /* what the choice means, so neither has to be tried to be understood */
  .route-sub { font-size: 11.5px; font-weight: 500; opacity: 0.75; text-align: center; }
  .route button.active { background: var(--seg); color: var(--ink); box-shadow: 0 1px 2px rgb(0 0 0 / 0.1); }

  /* Server list */
  .section-head {
    flex: none;
    display: flex;
    align-items: center;
    gap: 6px;
    margin: 16px 0 8px;
    padding-inline-start: 4px;
  }
  .section-head h2 { flex: 1; margin: 0; font-size: 15px; font-weight: 700; }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 32px;
    padding: 0 12px;
    border-radius: 9px;
    font-size: 13px;
    font-weight: 600;
    color: var(--ink-2);
    background: var(--surface);
    box-shadow: inset 0 0 0 1px var(--line);
    transition: background 0.15s, color 0.15s;
  }
  .chip:hover:not(:disabled) { color: var(--ink); background: var(--hover); }
  .chip.strong { color: var(--lapis); background: var(--lapis-soft); box-shadow: none; }
  .update {
    display: flex; align-items: center; justify-content: space-between; gap: 12px;
    margin: 0 0 10px; padding: 8px 8px 8px 14px; padding-inline: 14px 8px;
    border-radius: 14px; background: var(--lapis-soft); color: var(--lapis);
    font-weight: 600; font-size: 13.5px;
  }
  .update .chip.strong { background: var(--surface, #fff); }
  .chip.strong:hover { color: var(--lapis); filter: brightness(0.97); }
  .chip:disabled { opacity: 0.75; }

  .scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    margin-inline: -16px;
    padding: 2px 0 20px;
    padding-inline: 16px 6px;
    scrollbar-gutter: stable;
  }

  .group {
    list-style: none;
    margin: 0;
    padding: 0;
    background: var(--surface);
    border-radius: 14px;
    overflow: hidden;
    box-shadow: var(--shadow);
  }
  .group-wrap { margin-top: 18px; }
  .group-wrap:first-child { margin-top: 0; }
  ul.group + .group-wrap { margin-top: 18px; }
  .group-head {
    display: flex;
    align-items: center;
    gap: 2px;
    padding: 0 0 6px;
    padding-inline-start: 4px;
  }
  .group-head .label { flex: 1; min-width: 0; }
  .group-head h3 {
    margin: 0;
    font-size: 13.5px;
    font-weight: 650;
    color: var(--ink);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .meta { margin: 0; font-size: 12.5px; color: var(--ink-3); }
  .meta.low { color: var(--saffron); }
  .meta.bad { color: var(--pomegranate); }
  .sep { display: inline-block; width: 3px; height: 3px; border-radius: 50%; background: currentColor; opacity: 0.6; margin: 0 7px; vertical-align: middle; }

  .meter { height: 4px; border-radius: 2px; background: var(--line); overflow: hidden; margin: 0 4px 8px; }
  .meter span { display: block; height: 100%; border-radius: 2px; background: var(--ink-3); }
  .meter.low span { background: var(--saffron); }
  .meter.bad span { background: var(--pomegranate); }

  .server { position: relative; display: flex; align-items: center; }
  .server + .server::before {
    content: "";
    position: absolute;
    inset-block-start: 0;
    inset-inline: 48px 0;
    border-top: 1px solid var(--line);
  }
  .pick {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 8px 14px;
    min-height: 50px;
    transition: background 0.12s;
  }
  .pick:hover { background: var(--hover); }
  .pick:focus-visible { outline-offset: -2px; }
  .radio {
    flex: none;
    display: grid;
    place-items: center;
    width: 20px;
    height: 20px;
    border-radius: 50%;
    box-shadow: inset 0 0 0 1.6px var(--track);
    color: var(--on-lapis);
  }
  .selected .radio { background: var(--lapis); box-shadow: none; }
  .live .radio { background: var(--firouzeh); box-shadow: none; }
  .label { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  .title {
    display: flex;
    align-items: center;
    min-width: 0;
    font-size: 14.5px;
    font-weight: 500;
    line-height: 1.3;
  }
  .selected .title { font-weight: 650; }
  .nm { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
  .flag {
    flex: none;
    display: inline-grid;
    place-items: center;
    width: 22px;
    margin-inline-end: 7px;
    font-size: 16px;
    line-height: 1;
  }
  .pick .flag { width: 24px; margin-inline: -2px -4px; font-size: 19px; }
  .flag.bolt { color: var(--saffron); }
  .server .meta { margin-top: 1px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .auto .pick { padding-inline-start: 16px; }
  .inuse {
    flex: none;
    padding: 2px 8px;
    border-radius: 6px;
    font-size: 12px;
    font-weight: 650;
    color: var(--firouzeh);
    background: color-mix(in srgb, var(--firouzeh) 13%, transparent);
  }
  .autobox { display: flex; margin-bottom: 4px; }
  .autobox + .group-wrap { margin-top: 18px; }
  .meta strong { font-weight: 600; color: var(--ink-2); }
  .tag {
    flex: none;
    margin-inline-start: 8px;
    padding: 1px 7px;
    border-radius: 6px;
    font-size: 11.5px;
    font-weight: 650;
    background: rgb(255 255 255 / 0.16);
    color: var(--on-card-ink);
  }
  .lat { flex: none; font-size: 13px; color: var(--ink-2); text-align: end; min-width: 56px; }
  .lat.slow { color: var(--saffron); }
  .lat.bad { color: var(--pomegranate); }
  .dots { display: inline-block; width: 26px; height: 6px; border-radius: 3px; background: var(--track); animation: pulse 1s ease-in-out infinite alternate; }
  @keyframes pulse { to { opacity: 0.35; } }

  .rm {
    flex: none;
    display: grid;
    place-items: center;
    width: 0;
    height: 32px;
    margin-inline-end: 0;
    border-radius: 8px;
    color: var(--ink-3);
    opacity: 0;
    overflow: hidden;
    white-space: nowrap;
    font-size: 12.5px;
    font-weight: 600;
    transition: opacity 0.12s;
  }
  .server:hover .rm, .rm:focus-visible, .rm.armed { opacity: 1; width: 32px; margin-inline-end: 8px; }
  .rm:hover { color: var(--pomegranate); background: var(--pomegranate-soft); }
  .rm.armed { width: auto; padding: 0 10px; color: #fff; background: var(--pomegranate); }

  .menu-wrap { position: relative; }
  .menu {
    position: absolute;
    z-index: 5;
    inset-inline-end: 0;
    inset-block-start: 36px;
    min-width: 230px;
    padding: 5px;
    border-radius: 12px;
    background: var(--surface);
    box-shadow: 0 0 0 1px var(--line), 0 8px 28px rgb(0 0 0 / 0.16);
  }
  .menu button {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 10px;
    border-radius: 8px;
    font-size: 13.5px;
  }
  .menu button:hover { background: var(--hover); }
  .menu .danger { color: var(--pomegranate); }
  .menu .danger.armed { background: var(--pomegranate); color: #fff; font-weight: 600; }

  .spin :global(.ic) { animation: spin 0.9s linear infinite; }
  @keyframes spin { to { transform: rotate(360deg); } }

  .empty {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    text-align: center;
    padding: 0 20px 60px;
  }
  .empty h2 { margin: 0; font-size: 17px; font-weight: 700; }
  .empty p { margin: 6px 0 18px; color: var(--ink-2); max-width: 30ch; }

  .primary {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    height: 42px;
    padding: 0 20px;
    border-radius: 11px;
    background: var(--lapis);
    color: #fff;
    font-weight: 650;
    transition: filter 0.15s;
  }
  @media (prefers-color-scheme: dark) { .primary { color: #10172a; } }
  .primary:hover:not(:disabled) { filter: brightness(1.08); }
  .primary:disabled { opacity: 0.4; }
  .primary.wide { width: 100%; margin-top: 16px; }

  /* Add & settings pages */
  .lead.kinds { margin-top: -6px; font-size: 12px; opacity: 0.8; }
  .page-body { flex: 1; min-height: 0; display: flex; flex-direction: column; padding-bottom: 20px; }
  .page-body.scroll { display: block; }
  .lead { margin: 0 4px 12px; color: var(--ink-2); font-size: 13.5px; }
  .input-box { position: relative; }
  textarea, .setting input[type="text"] {
    width: 100%;
    background: var(--surface);
    border: 0;
    box-shadow: inset 0 0 0 1px var(--line);
    border-radius: 12px;
    padding: 12px 14px;
    font-size: 13px;
    line-height: 1.5;
    resize: none;
    user-select: text;
    outline: none;
    transition: box-shadow 0.15s;
  }
  textarea { padding-bottom: 48px; font-family: "Cascadia Mono", Consolas, "Vazirmatn", monospace; font-size: 12.5px; word-break: break-all; }
  textarea:focus, .setting input[type="text"]:focus { box-shadow: inset 0 0 0 2px var(--lapis); }
  textarea::placeholder, input::placeholder { color: var(--ink-3); opacity: 1; }
  .chip.inbox { position: absolute; inset-inline-end: 8px; inset-block-end: 8px; }
  .detect { display: flex; align-items: center; gap: 6px; margin: 10px 4px 0; font-size: 13px; color: var(--ink-2); }
  .detect :global(.ic) { color: var(--lapis); }
  .detect.bad { color: var(--saffron); }

  .use-range { margin-bottom: 14px; grid-template-columns: repeat(4, minmax(0, 1fr)); }

  .news-back {
    position: absolute;
    inset: 0;
    z-index: 20;
    display: grid;
    place-items: center;
    padding: 20px;
    background: rgb(0 0 0 / 0.35);
  }
  .news {
    width: 100%;
    max-height: 100%;
    overflow-y: auto;
    padding: 22px 22px 18px;
    border-radius: 18px;
    background: var(--surface);
    box-shadow: var(--shadow);
  }
  .news h2 { margin: 0 0 12px; font-size: 18px; font-weight: 700; }
  .news ul { margin: 0; padding-inline-start: 20px; display: grid; gap: 10px; line-height: 1.5; color: var(--ink-2); }
  .news-ok {
    display: block;
    width: 100%;
    margin-top: 20px;
    padding: 11px;
    border-radius: 12px;
    text-align: center;
    font-weight: 650;
    color: #fff;
    background: var(--lapis);
  }
  .use-total { padding: 6px 4px 18px; }
  .use-total .big { margin: 0; display: flex; align-items: baseline; gap: 6px; flex-wrap: wrap; }
  .use-total .v { font-size: 34px; font-weight: 700; letter-spacing: -0.02em; font-variant-numeric: tabular-nums; }
  .use-total .u { font-size: 17px; font-weight: 600; }
  .use-total .what { font-size: 14px; color: var(--ink-2); }
  .use-total .sub { margin: 4px 0 0; font-size: 12.5px; color: var(--ink-3); line-height: 1.45; }
  .use-row { position: relative; padding: 12px 16px; }
  .use-row + .use-row::before {
    content: "";
    position: absolute;
    inset-block-start: 0;
    inset-inline: 16px 0;
    border-top: 1px solid var(--line);
  }
  .use-row .line { display: flex; align-items: baseline; gap: 12px; }
  .use-row .name { flex: 1; min-width: 0; display: flex; font-weight: 550; }
  .use-row .name span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .use-row .amt { flex: none; font-weight: 600; font-variant-numeric: tabular-nums; }
  .use-row .bar { margin-top: 7px; height: 4px; border-radius: 2px; background: var(--track); overflow: hidden; }
  .use-row .bar span { display: block; height: 100%; border-radius: 2px; background: var(--lapis); }
  .use-row .small { margin-top: 5px; font-size: 12px; }
  .use-row .hint { flex: 1; min-width: 0; color: var(--ink-3); }
  .use-row .direct { flex: none; color: var(--ink-3); font-variant-numeric: tabular-nums; }
  .use-empty { margin: 8px 4px; color: var(--ink-2); line-height: 1.5; }
  .use-note { margin: 14px 4px 12px; font-size: 12.5px; color: var(--ink-3); line-height: 1.5; }
  .use-reset { margin-inline-start: 4px; }
  .use-reset.armed { color: #fff; background: var(--pomegranate); }

  h2.sec { margin: 20px 4px 8px; font-size: 13px; font-weight: 650; color: var(--ink-2); }
  h2.sec:first-child { margin-top: 4px; }
  .setting {
    position: relative;
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 13px 16px;
    min-height: 56px;
    width: 100%;
  }
  label.setting { cursor: pointer; }
  .setting + .setting::before {
    content: "";
    position: absolute;
    inset-block-start: 0;
    inset-inline: 16px 0;
    border-top: 1px solid var(--line);
  }
  .setting .title { font-weight: 550; }
  .setting .hint { margin-top: 2px; font-size: 12.5px; color: var(--ink-3); line-height: 1.4; }
  .setting.col { flex-direction: column; align-items: stretch; gap: 10px; cursor: default; }
  .setting.col input { font-size: 13.5px; padding: 9px 12px; }
  .link-row { color: var(--ink); }
  .link-row:hover { background: var(--hover); }
  .link-row :global(.ic) { color: var(--ink-3); }

  .sw {
    appearance: none;
    flex: none;
    position: relative;
    width: 44px;
    height: 26px;
    margin: 0;
    border-radius: 13px;
    background: var(--track);
    cursor: pointer;
    transition: background 0.2s;
  }
  .sw::after {
    content: "";
    position: absolute;
    inset-block-start: 3px;
    inset-inline-start: 3px;
    width: 20px;
    height: 20px;
    border-radius: 50%;
    background: var(--knob);
    box-shadow: 0 1px 2px rgb(0 0 0 / 0.25);
    transition: inset-inline-start 0.2s;
  }
  .sw:checked { background: var(--lapis); }
  .sw:checked::after { inset-inline-start: 21px; }
  .sw:focus-visible { outline: 2px solid var(--lapis); outline-offset: 2px; }

  /* Logs */
  .logs {
    flex: 1;
    min-height: 0;
    overflow: auto;
    background: var(--surface);
    border-radius: 14px;
    padding: 12px 14px;
    margin-bottom: 16px;
    user-select: text;
    box-shadow: var(--shadow);
  }
  .logs p {
    margin: 0 0 7px;
    font-family: "Cascadia Mono", Consolas, monospace;
    font-size: 11.5px;
    line-height: 1.5;
    color: var(--ink-2);
    overflow-wrap: anywhere;
  }
  .logs p.warn { color: var(--saffron); }
  .logs p.bad { color: var(--pomegranate); }
  .logs .none { font-family: inherit; font-size: 13px; }

  /* Toast */
  .toast {
    position: absolute;
    z-index: 10;
    inset-inline: 16px;
    inset-block-end: 16px;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px;
    padding-inline-start: 14px;
    border-radius: 12px;
    background: var(--toast);
    color: var(--toast-ink);
    font-size: 13.5px;
    box-shadow: 0 8px 28px rgb(0 0 0 / 0.22);
    animation: rise 0.2s ease-out;
  }
  .toast span { flex: 1; min-width: 0; overflow-wrap: anywhere; }
  .toast.error { background: var(--pomegranate); color: #fff; }
  .toast .iconbtn { color: inherit; opacity: 0.8; }
  .toast .iconbtn:hover { background: rgb(255 255 255 / 0.15); color: inherit; opacity: 1; }
  @keyframes rise { from { transform: translateY(8px); opacity: 0; } }

  /* Short windows: give the server list more room. */
  @media (max-height: 620px) {
    .top { min-height: 38px; margin-bottom: 4px; }
    .card { padding: 14px 16px; }
    .stats { margin-top: 10px; padding-top: 10px; }
    .route { margin-top: 8px; }
    .section-head { margin: 10px 0 6px; }
  }
</style>
