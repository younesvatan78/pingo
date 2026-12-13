// Dev-only stand-in for the Wails bindings, so the window can be previewed in a browser:
//   npm run dev, then open /preview.html?s=on (scenarios: off on connecting empty error blocking nosvc)
// Add &v=settings|add|logs to open another view, and &dark=1 for the dark theme.
const q = new URLSearchParams(location.search)
localStorage.setItem('pingo.lang', q.get('lang') || 'en')
const scen = q.get('s') || 'off'
const iso = (msAgo) => new Date(Date.now() - msAgo).toISOString()
const day = 86400000

const sv = (id, subId, name, protocol, latencyMs) => ({ id, subId, profile: { name, protocol, address: 'example.net', port: 443 }, latencyMs })
let data = {
  version: 1,
  servers: scen === 'empty' ? [] : [
    sv('a1', 's1', '🇩🇪 Server One', 'vless', 182),
    sv('a2', 's1', '🇳🇱 Server Two', 'vless', 211),
    sv('a3', 's1', '🇫🇮 Server Three', 'trojan', 264),
    sv('a4', 's1', '🇹🇷 Server Four', 'vmess', 943),
    sv('a5', 's1', '🇺🇸 Server Five, with a long name (backup)', 'hysteria2', -1),
    sv('b1', 's2', 'Work server', 'shadowsocks', 0),
    sv('b2', 's2', 'Work server 2', 'vless', 0),
    sv('m1', '', 'سرور خودم', 'wireguard', 158),
  ],
  subscriptions: scen === 'empty' ? [] : [
    { id: 's1', name: 'My VPN', url: 'https://sub.example.net/abc', updatedAt: iso(3600e3),
      info: { upload: 2.1e9, download: 31.4e9, total: 50e9, expire: new Date(Date.now() + 23 * day).toISOString() } },
    { id: 's2', name: 'sub.example.org', url: 'https://sub.example.org/x', updatedAt: iso(9 * day),
      info: { upload: 0.4e9, download: 47.8e9, total: 50e9, expire: new Date(Date.now() + 2 * day).toISOString() },
      lastError: scen === 'error' ? 'Get "https://sub.example.org/x": dial tcp: i/o timeout' : '' },
  ],
  settings: { selectedId: scen === 'empty' ? '' : (q.get('sel') || 'a1'), mux: false, autoConnect: true, mode: 'bypass-iran',
    autoSwitch: true, killSwitch: scen === 'blocking', seenVersion: q.get('seen') ?? '0.2.3' },
}
let status = { state: 'disconnected', ipv6: false, up: 0, down: 0 }
if (scen === 'on') status = { state: 'connected', profile: '🇩🇪 Server One', serverIp: '203.0.113.24', ipv6: true,
  latency: 184e6, since: iso(4023e3), interface: 'Ethernet', up: 84.2e6, down: 1.37e9, mode: 'bypass-iran' }
if (scen === 'connecting') status = { state: 'connecting', profile: '🇩🇪 Server One', up: 0, down: 0 }
if (scen === 'error') status = { state: 'disconnected', error: 'Could not reach the server: connection timed out', up: 0, down: 0 }

const handlers = {}
const emit = (ev, d) => (handlers[ev] || []).forEach((f) => f(d))
const wait = (ms) => new Promise((r) => setTimeout(r, ms))
// upd=ready: an update downloaded and ready; upd=manual: one the user must download.
const updQ = q.get('upd')
let update = updQ ? { version: '0.2.0', page: 'https://example.com/releases/tag/v0.2.0',
  asset: updQ === 'ready' ? 'PingoSetup-0.2.0.exe' : '', ready: updQ === 'ready' } : null
const state = () => ({ status, data: structuredClone(data), rulesUpdatedAt: iso(2 * day), blocking: scen === 'blocking', update })
const setS = (k) => async (v) => { data.settings[k] = v; emit('data', structuredClone(data)) }

window.go = { main: { App: {
  State: async () => { if (scen === 'nosvc') throw new Error('no service'); return state() },
  Version: async () => q.get('ver') || '0.1.0',
  // ?link=<text> opens the window as a pingo:// link would
  TakeLink: async () => new URLSearchParams(location.search).get('link') || '',
  InstallUpdate: async () => { await wait(1500); throw new Error('EOF') },
  CheckUpdate: async () => { await wait(800) },
  Usage: async (days) => {
    const f = days === 1 ? 0.12 : days === 7 ? 0.8 : days === 30 ? 1 : 1.3
    const k = (n) => Math.round(n * f)
    return { since: days === 0 ? iso(41 * day) : new Date(new Date().setHours(0, 0, 0, 0) - ((days || 1) - 1) * day).toISOString(),
      vpnUp: k(0.61e9), vpnDown: k(8.93e9), pingoUp: k(14e6), pingoDown: k(31e6), apps: [
      { key: 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe', name: 'Google Chrome', vpnUp: k(0.31e9), vpnDown: k(5.1e9), directUp: k(21e6), directDown: k(0.64e9) },
      { key: 'win:update', name: 'Windows Update', kind: 'service', vpnUp: k(9e6), vpnDown: k(2.2e9) },
      { key: 'C:\\Users\\x\\AppData\\Roaming\\Telegram Desktop\\Telegram.exe', name: 'Telegram Desktop', vpnUp: k(0.21e9), vpnDown: k(1.02e9) },
      { key: 'svc:wpnservice', name: 'Windows Push Notifications System Service', kind: 'service', vpnUp: k(6e6), vpnDown: k(0.42e9) },
      { key: '?', name: '', vpnUp: k(2e6), vpnDown: k(9e6) },
      { key: 'C:\\Program Files\\Bank\\bank.exe', name: 'bank', vpnUp: 0, vpnDown: 0, directUp: k(3e6), directDown: k(41e6) },
    ] }
  },
  ResetUsage: async () => { await wait(300) },
  Connect: async (id) => {
    const s = data.servers.find((x) => x.id === id)
    status = { state: 'connecting', profile: s?.profile.name || 'Fastest' }; emit('status', status)
    await wait(1500)
    status = { state: 'connected', profile: s?.profile.name || '🇩🇪 Server One', serverIp: '203.0.113.24', latency: 190e6,
      since: new Date().toISOString(), interface: 'Wi-Fi', up: 0, down: 0 }
    emit('status', status)
  },
  Disconnect: async () => { status = { state: 'disconnecting' }; emit('status', status); await wait(600); status = { state: 'disconnected' }; emit('status', status) },
  Select: async (id) => { data.settings.selectedId = id; emit('data', structuredClone(data)) },
  TestAll: async () => { await wait(1500) },
  Add: async () => { await wait(800); return 'Added 3 servers' },
  Delete: async (id) => { data.servers = data.servers.filter((s) => s.id !== id); data.subscriptions = data.subscriptions.filter((s) => s.id !== id); emit('data', structuredClone(data)) },
  Refresh: async () => { await wait(1000) },
  SetMode: setS('mode'), SetMux: setS('mux'), SetAutoConnect: setS('autoConnect'), SetAutoSwitch: setS('autoSwitch'),
  SetKillSwitch: setS('killSwitch'), SetLang: setS('lang'), SetSeenVersion: setS('seenVersion'), SetDoH: setS('doh'), SetIranDNS: async (v) => setS('iranDns')(v ? v.split(/[ ,]+/) : []),
  UpdateRules: async () => { await wait(800) },
  Logs: async () => Array.from({ length: 30 }, (_, i) => `2026-12-04 10:${String(i).padStart(2, '0')}:12 INFO connected server="Server One" ip=203.0.113.24 latency=184ms`),
} } }
window.runtime = {
  EventsOnMultiple: (ev, cb) => { (handlers[ev] ||= []).push(cb); return () => {} },
  EventsOff: () => {},
  ClipboardGetText: async () => '',
  ClipboardSetText: async () => true,
}
if (scen === 'on') setInterval(() => { status = { ...status, down: status.down + 3.1e6, up: status.up + 2e5 }; emit('status', status) }, 1000)
window.__previewView = q.get('v') || ''
window.__previewMenu = q.get('menu') || ''
