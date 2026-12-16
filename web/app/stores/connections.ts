// Connections store: the list of S3 servers the UI manages, which one is
// active, their credentials and a cached online/identity status.
//
// Persistence rules
// - Connection definitions (and accessKeyId) live in localStorage
//   ('gos3.connections.v1').
// - secretAccessKey is written to localStorage only when remember = true;
//   otherwise it is kept in sessionStorage ('gos3.secrets.v1') and is gone
//   when the browser session ends. A session secret is stored with the
//   access key, endpoint and fallback relay it was entered for, and is only
//   used again with the same access key and endpoint and the same relay or
//   none (secretFits).
// - Presets (runtime config NUXT_PUBLIC_SERVERS and `${baseURL}servers.json`)
//   are merged in on every start; removing a preset hides it permanently.
// - The "default server" (opened first: dashboard/server list order, sidebar
//   fallback when no server is active) is persisted with the definitions as
//   `defaultId`. It replaces the former 'gos3.defaultServer.v1' key, which is
//   migrated on hydrate.
// - In embedded mode the hosting gos3 server is added as 'This server'.
// - Imports never point a stored secret at another endpoint, never change
//   embedded/preset connections and never set `remember`
//   (planConnectionImport in ~/utils/connections).
// - A fallback relay ID (proxyConnectionId) always names a stored connection
//   (or a reserved ID that no import can claim): removing a relay clears it
//   on its dependents, hydrate and syncFromStorage drop dangling ones, and an
//   import never takes an ID another connection names as its relay. Otherwise
//   a connection added under a deleted relay's ID would receive the
//   dependents' signed requests and presigned URLs.
// - Other tabs of the console share localStorage: their writes are merged in
//   through the 'storage' event (syncFromStorage), so a tab never writes back
//   a stale list over another tab's changes. The active server and secrets
//   kept for the session stay per tab.
//
// The store is written with explicit imports (no Nuxt auto-imports) so it can
// be unit-tested with plain Vitest + Pinia. Nuxt wiring lives in
// app/plugins/connections.client.ts.
import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import type { Capabilities, Info } from '~/types/admin'
import type { Connection, ConnectionInput, ConnectionsExport, ConnectionStatus } from '~/types/connection'
import { AdminError, fetchInfo, probeServer, type FetchLike } from '~/utils/admin/client'
import { clearClientCache, getAdminClient, getS3Client } from '~/utils/clients'
import {
  completeConnection,
  EMBEDDED_CONNECTION_ID,
  endpointSlug,
  hasCredentials,
  type ImportPlan,
  parseConnectionList,
  planConnectionImport,
  pruneDanglingRelays,
  sameEndpoint
} from '~/utils/connections'
import { configureTransports, getTransport } from '~/utils/transport'
import { S3Error } from '~/utils/s3/errors'

export const LOCAL_STORAGE_KEY = 'gos3.connections.v1'
export const SESSION_STORAGE_KEY = 'gos3.secrets.v1'
/** Former separate localStorage key of the default-server preference (migrated). */
export const LEGACY_DEFAULT_SERVER_KEY = 'gos3.defaultServer.v1'

/** Capabilities of identities without admin access (and of generic S3 servers). */
export const NO_CAPABILITIES: Capabilities = Object.freeze({
  admin: false,
  proxy: false,
  viewInfo: false,
  viewStats: false,
  manageConfig: false,
  manageUsers: false,
  listUsers: false,
  managePolicies: false,
  manageBuckets: false,
  viewStorage: false,
  manageStorage: false,
  discovery: false,
  scan: false,
  probe: false,
  createOwnKeys: false,
  manageCompression: false,
  browseRemote: false,
  createRemote: false,
  adoptRemote: false,
  manageContainers: false,
  viewJobs: false,
  manageJobs: false,
  manageSnapshots: false,
  revealResticCredentials: false,
  updateJobs: false,
  runSnapshots: false,
  restoreSnapshots: false
})

/**
 * ConnectionStatus.errorCode when the server answers its public /_gos3/info
 * but the browser blocks the signed API requests: the server's CORS settings
 * do not allow this console's origin.
 */
export const CORS_BLOCKED = 'CorsBlocked'

/** Explanation for CORS_BLOCKED, naming the origin to allow. */
export function corsBlockedMessage(endpoint: string): string {
  let host = endpoint
  try {
    host = new URL(endpoint).host
  } catch {
    // keep the raw endpoint
  }
  const origin = globalThis.location?.origin
  const allow = origin && origin !== 'null' ? `add ${origin} to its CORS allowed origins` : 'allow this console\'s origin in its CORS settings'
  return `${host} is reachable, but the browser blocked the request (CORS): ${allow}.`
}

interface PersistedState {
  version: 1
  activeId: string | null
  /** Default server (absent in state written by older versions). */
  defaultId?: string | null
  connections: Connection[]
  dismissedPresets: string[]
}

/**
 * Secrets kept for the session, by connection ID, each with the access key,
 * endpoint and fallback relay it was entered for. Entries without an endpoint
 * (written by older versions) are not used.
 */
const REVOKE_PREFIX = 'gos3.disconnect.v1.'
type SessionSecret = { secretAccessKey: string, epoch?: string } & Partial<Pick<Connection, 'accessKeyId' | 'endpoint' | 'proxyConnectionId'>>
type SecretMap = Record<string, SessionSecret>

/**
 * True when a session secret entered for `bound` may sign for `c`: same
 * access key, same endpoint, and the same fallback relay or none (without
 * one, requests go straight to the endpoint the key was entered for).
 * Connection IDs alone do not tell: another tab may move a preset to a new
 * endpoint under the same ID (applyPresets), and derived preset IDs collide.
 */
function secretFits(c: Connection, bound: SessionSecret | Connection): boolean {
  return !!bound.endpoint
    && bound.accessKeyId === c.accessKeyId
    && sameEndpoint(bound.endpoint, c.endpoint)
    && (!c.proxyConnectionId || c.proxyConnectionId === bound.proxyConnectionId)
}

export interface InitOptions {
  /** runtimeConfig.public.servers (JSON string or already-parsed value). */
  presets?: unknown
  /** app.baseURL, e.g. '/' or '/_gos3/ui/'. */
  baseURL?: string
  /** runtimeConfig.public.embedded */
  embedded?: boolean | string
  /** location.origin (default globalThis.location.origin). */
  origin?: string
  /** Fetch used for servers.json and /_gos3/info (tests). */
  fetch?: FetchLike
  /** Skip loading `${baseURL}servers.json`. */
  skipServersJson?: boolean
}

function storage(kind: 'local' | 'session'): Storage | undefined {
  try {
    const s = kind === 'local' ? globalThis.localStorage : globalThis.sessionStorage
    return s ?? undefined
  } catch {
    return undefined
  }
}

function readJson<T>(s: Storage | undefined, key: string): T | undefined {
  try {
    const v = s?.getItem(key)
    return v ? (JSON.parse(v) as T) : undefined
  } catch {
    return undefined
  }
}

function writeJson(s: Storage | undefined, key: string, value: unknown): void {
  try {
    s?.setItem(key, JSON.stringify(value))
  } catch {
    // quota / privacy mode: ignore
  }
}

export const useConnectionsStore = defineStore('connections', () => {
  const connections = ref<Connection[]>([])
  const activeId = ref<string | null>(null)
  /**
   * Default server preference. May name a preset that is merged in later by
   * init(), so it is not checked against `connections` on hydrate; use
   * `defaultConnection` / `ordered`, which ignore a dangling ID.
   */
  const defaultId = ref<string | null>(null)
  const statuses = ref<Record<string, ConnectionStatus>>({})
  const dismissedPresets = ref<string[]>([])
  /** Info of the gos3 server hosting the UI (embedded mode), if detected. */
  const embeddedInfo = ref<Info | null>(null)
  const initialized = ref(false)
  let initPromise: Promise<void> | null = null
  let hydrated = false
  const inflight = new Map<string, Promise<ConnectionStatus>>()
  /**
   * Bumped whenever a connection's signing-relevant fields change: a status
   * check started before is stale and must not write its result.
   */
  const generations = new Map<string, number>()
  const generation = (id: string) => generations.get(id) ?? 0
  function invalidate(id: string): void {
    generations.set(id, generation(id) + 1)
    inflight.delete(id)
    delete statuses.value[id]
    clearClientCache(id)
    invalidateDependents(id)
  }
  function invalidateDependents(id: string): void {
    for (const c of connections.value) {
      if (c.proxyConnectionId === id) {
        generations.set(c.id, generation(c.id) + 1)
        inflight.delete(c.id)
        delete statuses.value[c.id]
        clearClientCache(c.id)
      }
    }
  }
  /** True when the endpoint, credentials, region or kind differ. */
  function signingChanged(a: Connection, b: Connection): boolean {
    return a.endpoint !== b.endpoint
      || a.accessKeyId !== b.accessKeyId
      || a.secretAccessKey !== b.secretAccessKey
      || a.region !== b.region
      || a.kind !== b.kind
      || a.forcePathStyle !== b.forcePathStyle
      || a.proxyConnectionId !== b.proxyConnectionId
  }

  configureTransports(id => byId(id), (id, relayId) => {
    if (byId(id)) setStatus(id, { proxyConnectionId: relayId })
  })

  /** Throws unless `c`'s fallback relay (looked up with `lookup`) is a different, direct gos3 connection. */
  function validateRelay(c: Connection, lookup: (id: string) => Connection | undefined = byId): void {
    if (!c.proxyConnectionId) return
    const relay = lookup(c.proxyConnectionId)
    if (c.proxyConnectionId === c.id || (relay && (relay.endpoint === c.endpoint || relay.kind !== 'gos3' || relay.proxyConnectionId))) {
      throw new Error('Choose a different gos3 server that connects directly as the fallback relay')
    }
  }

  // -- getters -------------------------------------------------------------

  const active = computed(() => connections.value.find(c => c.id === activeId.value))
  const sorted = computed(() =>
    [...connections.value].sort((a, b) => {
      if (a.source === 'embedded' && b.source !== 'embedded') return -1
      if (b.source === 'embedded' && a.source !== 'embedded') return 1
      return a.name.localeCompare(b.name)
    })
  )

  const defaultConnection = computed(() => (defaultId.value ? connections.value.find(c => c.id === defaultId.value) : undefined))
  /** `sorted` with the default server first. */
  const ordered = computed(() => {
    const d = defaultConnection.value
    return d ? [d, ...sorted.value.filter(c => c !== d)] : sorted.value
  })

  function byId(id: string | null | undefined): Connection | undefined {
    if (!id) return undefined
    return connections.value.find(c => c.id === id)
  }

  function findByEndpoint(endpoint: string): Connection | undefined {
    return connections.value.find(c => sameEndpoint(c.endpoint, endpoint))
  }

  function findByServerId(serverId: string): Connection | undefined {
    return connections.value.find(c => c.serverId === serverId)
  }

  function statusOf(id: string): ConnectionStatus {
    return statuses.value[id] ?? { state: 'unknown', info: null, whoami: null }
  }

  /** Capabilities of the active identity on a connection (none for generic S3). */
  function capabilitiesOf(id: string): Capabilities {
    const c = byId(id)
    if (!c || c.kind !== 'gos3') return NO_CAPABILITIES
    return statuses.value[id]?.whoami?.capabilities ?? NO_CAPABILITIES
  }

  // -- persistence -----------------------------------------------------------

  // Keep revocations outside the shared definitions. A stale tab saving
  // its own definitions cannot roll back another tab's disconnect.
  const epochs = new Map<string, string | undefined>()
  // A form can outlive the connection object from which it was filled.
  // Capture the in-memory epoch and check storage again just before use.
  function credentialGuard(id: string) {
    const opened = epochs.get(id)
    return () => opened === readJson<string>(storage('local'), REVOKE_PREFIX + id)
  }

  function reconcileEpoch(c: Connection): void {
    const epoch = readJson<string>(storage('local'), REVOKE_PREFIX + c.id)
    if (epochs.has(c.id) && epochs.get(c.id) !== epoch) {
      c.secretAccessKey = ''
      invalidate(c.id)
      if (activeId.value === c.id) activeId.value = null
      const secrets = readJson<SecretMap>(storage('session'), SESSION_STORAGE_KEY)
      if (secrets?.[c.id]) {
        delete secrets[c.id]
        writeJson(storage('session'), SESSION_STORAGE_KEY, secrets)
      }
    }
    epochs.set(c.id, epoch)
  }

  function persist(): void {
    const secrets: SecretMap = {}
    const stored: Connection[] = connections.value.map((c) => {
      reconcileEpoch(c)
      if (c.remember) return { ...c }
      if (c.secretAccessKey) {
        secrets[c.id] = { epoch: epochs.get(c.id), secretAccessKey: c.secretAccessKey, accessKeyId: c.accessKeyId, endpoint: c.endpoint, proxyConnectionId: c.proxyConnectionId }
      }
      return { ...c, secretAccessKey: '' }
    })
    const state: PersistedState = {
      version: 1,
      activeId: activeId.value,
      defaultId: defaultId.value,
      connections: stored,
      dismissedPresets: dismissedPresets.value
    }
    writeJson(storage('local'), LOCAL_STORAGE_KEY, state)
    writeJson(storage('session'), SESSION_STORAGE_KEY, secrets)
  }

  /** Loads persisted state (idempotent). */
  function hydrate(): void {
    if (hydrated) return
    hydrated = true
    const state = readJson<PersistedState>(storage('local'), LOCAL_STORAGE_KEY)
    const secrets = readJson<SecretMap>(storage('session'), SESSION_STORAGE_KEY) ?? {}
    if (state && Array.isArray(state.connections)) {
      const list: Connection[] = []
      for (const raw of state.connections) {
        try {
          const c = completeConnection(raw)
          reconcileEpoch(c)
          if (!c.remember) {
            const s = secrets[c.id]
            c.secretAccessKey = s && s.epoch === epochs.get(c.id) && secretFits(c, s) ? s.secretAccessKey : ''
            if (s && s.epoch !== epochs.get(c.id)) {
              delete secrets[c.id]
              writeJson(storage('session'), SESSION_STORAGE_KEY, secrets)
            }
          }
          list.push(c)
        } catch {
          // skip corrupt entries
        }
      }
      // Relay IDs left behind by a deleted relay (older versions kept them)
      // are dropped for good, so no later connection can inherit the role.
      const pruned = pruneDanglingRelays(list)
      connections.value = list
      activeId.value = state.activeId && list.some(c => c.id === state.activeId) ? state.activeId : null
      dismissedPresets.value = Array.isArray(state.dismissedPresets) ? state.dismissedPresets : []
      if (typeof state.defaultId === 'string' && state.defaultId) defaultId.value = state.defaultId
      if (pruned) persist()
    }
    migrateLegacyDefault(state?.defaultId === undefined)
  }

  /** Adopts (when `adopt`) and removes the pre-store default-server key. */
  function migrateLegacyDefault(adopt: boolean): void {
    const ls = storage('local')
    let legacy: string | null = null
    try {
      legacy = ls?.getItem(LEGACY_DEFAULT_SERVER_KEY) ?? null
      if (legacy !== null) ls?.removeItem(LEGACY_DEFAULT_SERVER_KEY)
    } catch {
      return
    }
    if (legacy === null) return
    if (adopt && legacy) defaultId.value = legacy
    persist()
  }

  /**
   * Merges the state another tab persisted (the 'storage' event of
   * LOCAL_STORAGE_KEY; `raw` is the new value, read from storage when
   * omitted). Definitions, the default server and dismissed presets are
   * adopted; this tab keeps its active server and the secrets it holds for
   * the session (sessionStorage is per tab) while the access key, endpoint
   * and fallback relay still fit them (secretFits).
   * Dangling relay IDs are dropped as on hydrate, but only in memory: writing
   * back here would answer every 'storage' event with another one, and the
   * next change this tab persists stores the pruned list anyway.
   */
  function syncFromStorage(raw?: string | null): void {
    let state: PersistedState | undefined
    try {
      state = raw === undefined ? readJson<PersistedState>(storage('local'), LOCAL_STORAGE_KEY) : raw ? (JSON.parse(raw) as PersistedState) : undefined
    } catch {
      return
    }
    if (!state || !Array.isArray(state.connections)) return
    const mine = new Map(connections.value.map(c => [c.id, c]))
    const list: Connection[] = []
    for (const stored of state.connections) {
      try {
        list.push(completeConnection(stored))
      } catch {
        // skip corrupt entries
      }
    }
    pruneDanglingRelays(list)
    for (const c of list) {
      const own = mine.get(c.id)
      reconcileEpoch(own ?? c)
      if (!c.remember && own && secretFits(c, own)) c.secretAccessKey = own.secretAccessKey
      if (own && signingChanged(own, c)) invalidate(c.id)
    }
    for (const id of mine.keys()) {
      if (list.some(c => c.id === id)) continue
      invalidate(id)
      // As in remove(): connection objects this tab already handed out stop
      // naming the removed relay.
      for (const own of mine.values()) if (own.proxyConnectionId === id) delete own.proxyConnectionId
    }
    connections.value = list
    if (activeId.value && !list.some(c => c.id === activeId.value)) activeId.value = null
    defaultId.value = typeof state.defaultId === 'string' && state.defaultId ? state.defaultId : null
    dismissedPresets.value = Array.isArray(state.dismissedPresets) ? state.dismissedPresets : []
  }

  let listening = false
  /** Starts merging other tabs' changes (once; browsers only). */
  function listenForOtherTabs(): void {
    if (listening || typeof globalThis.addEventListener !== 'function') return
    listening = true
    globalThis.addEventListener('storage', (e: Event) => {
      const ev = e as StorageEvent
      if (ev.key === LOCAL_STORAGE_KEY) syncFromStorage(ev.newValue)
      else if (ev.key?.startsWith(REVOKE_PREFIX)) {
        const c = byId(ev.key.slice(REVOKE_PREFIX.length))
        if (c) reconcileEpoch(c)
      }
      else if (ev.key === null) syncFromStorage() // storage cleared
    })
  }

  // -- CRUD -----------------------------------------------------------------

  /** Adds a connection (endpoint is normalised; id generated if missing). */
  function add(input: ConnectionInput): Connection {
    const c = completeConnection(input)
    validateRelay(c)
    if (byId(c.id)) throw new Error(`A connection with id "${c.id}" already exists`)
    connections.value.push(c)
    persist()
    return c
  }

  /** Updates fields of a connection. Changing endpoint/credentials resets its status. */
  function update(id: string, patch: Partial<Omit<Connection, 'id'>>): Connection {
    const idx = connections.value.findIndex(c => c.id === id)
    if (idx < 0) throw new Error(`Unknown connection "${id}"`)
    const prev = connections.value[idx]!
    reconcileEpoch(prev)
    const next = completeConnection({ ...prev, ...patch, id })
    validateRelay(next)
    if (next.proxyConnectionId && connections.value.some(c => c.proxyConnectionId === id)) throw new Error('A relay must connect directly')
    connections.value[idx] = next
    if (signingChanged(prev, next)) invalidate(id)
    persist()
    return next
  }

  /**
   * Removes a connection. Connections that used it as their fallback relay
   * connect directly from now on: a relay ID left behind would make whatever
   * connection is later added under that ID (an import keeps the file's IDs)
   * their relay.
   */
  function remove(id: string): void {
    const c = byId(id)
    if (!c) return
    connections.value = connections.value.filter(x => x.id !== id)
    if (c.source === 'preset' && !dismissedPresets.value.includes(id)) dismissedPresets.value.push(id)
    invalidate(id) // also invalidates the dependents, found by their relay ID
    // In place, so connection objects already handed out (clients, pages)
    // stop naming the removed relay too.
    for (const d of connections.value) if (d.proxyConnectionId === id) delete d.proxyConnectionId
    if (activeId.value === id) activeId.value = null
    if (defaultId.value === id) defaultId.value = null
    persist()
  }

  /** Sets (or with null clears) the default server. Unknown IDs are ignored. */
  function setDefault(id: string | null): void {
    if (id !== null && !byId(id)) return
    defaultId.value = id
    persist()
  }

  function setActive(id: string | null): void {
    if (id !== null && !byId(id)) return
    activeId.value = id
    persist()
  }

  function setCredentials(id: string, creds: { accessKeyId: string, secretAccessKey: string, remember?: boolean }): Connection {
    return update(id, {
      accessKeyId: creds.accessKeyId.trim(),
      secretAccessKey: creds.secretAccessKey,
      ...(creds.remember !== undefined ? { remember: creds.remember } : {})
    })
  }

  /** "Disconnect": forgets the secret key (keeps the definition). */
  function clearCredentials(id: string): void {
    if (!byId(id)) return
    writeJson(storage('local'), REVOKE_PREFIX + id, Date.now() + '-' + Math.random())
    reconcileEpoch(byId(id)!)
    update(id, { secretAccessKey: '' })
    if (activeId.value === id) activeId.value = null
    persist()
  }

  // -- import / export ------------------------------------------------------

  function exportData(opts: { includeSecrets?: boolean, ids?: string[] } = {}): ConnectionsExport {
    const list = connections.value.filter(c => !opts.ids || opts.ids.includes(c.id))
    return {
      type: 'gos3-connections',
      version: 1,
      exportedAt: new Date().toISOString(),
      connections: list.map(c => {
        const out: ConnectionInput = { ...c }
        if (!opts.includeSecrets) {
          delete out.secretAccessKey
          delete out.accessKeyId
        }
        // Embedded connections are environment specific; export as user connections.
        if (out.source === 'embedded' || out.source === 'preset') out.source = 'user'
        return out
      })
    }
  }

  function exportJson(opts: { includeSecrets?: boolean, ids?: string[] } = {}): string {
    return JSON.stringify(exportData(opts), null, 2)
  }

  /**
   * What importJson(json) would do, without changing anything (the import
   * preview). Throws SyntaxError on invalid JSON.
   */
  function planImport(json: string | unknown): ImportPlan {
    return planConnectionImport(connections.value, parseConnectionList(json))
  }

  /**
   * Imports connections from JSON (export file, array, or {servers}). Entries
   * matching an existing connection (same id, or same endpoint + access key)
   * update it, others are added; see planConnectionImport for the rules that
   * keep an import from redirecting stored credentials or changing
   * embedded/preset connections. Throws SyntaxError on invalid JSON.
   *
   * New connections pass the checks of add(), against the list as it will
   * be after the import (a relay may follow its dependents in the file): an
   * unused ID and a valid fallback relay. When one fails, the import throws
   * before changing anything. A relay ID that names no connection, not even
   * one in the file, is dropped.
   */
  function importJson(json: string | unknown): { added: number, updated: number, skipped: number } {
    const plan = planImport(json)
    const added = plan.steps.flatMap(step => (step.action === 'add' ? [completeConnection(step.input)] : []))
    // Updates never change an endpoint, kind or relay, so they cannot affect these checks.
    const after = [...connections.value, ...added]
    for (const c of added) {
      if (after.filter(x => x.id === c.id).length > 1) throw new Error(`A connection with id "${c.id}" already exists`)
      try {
        validateRelay(c, id => after.find(x => x.id === id))
      } catch (e) {
        throw new Error(`Cannot import "${c.name}": ${e instanceof Error ? e.message : String(e)}`)
      }
    }
    pruneDanglingRelays(after)
    connections.value.push(...added)
    for (const step of plan.steps) {
      if (step.action === 'update') update(step.target.id, step.patch)
    }
    persist()
    return { added: plan.added, updated: plan.updated, skipped: plan.skipped }
  }

  // -- presets & embedded ---------------------------------------------------

  /**
   * Merges preset connections (from config / servers.json). Presets are
   * served to every visitor of the UI, so a secret key in one is ignored
   * (with a console warning); an access key ID only prefills the sign-in.
   * When a preset's endpoint changes, the secret the user entered for the
   * old endpoint is dropped instead of being signed for the new host.
   * A preset's fallback relay must be another preset of the same list that
   * the user has not removed, or the embedded server: any other ID may be
   * free (a removed relay's) and later be taken by an imported connection.
   */
  function applyPresets(list: ConnectionInput[]): number {
    const presetId = (p: ConnectionInput) => p.id ?? `preset-${endpointSlug(p.endpoint)}`
    // A user connection under a preset's ID stays as it is (see below), so it
    // is not a preset relay either.
    const relayIds = new Set(list.map(presetId).filter(id => !dismissedPresets.value.includes(id) && (byId(id)?.source ?? 'preset') === 'preset'))
    relayIds.add(EMBEDDED_CONNECTION_ID)
    let n = 0
    for (const raw of list) {
      const { secretAccessKey: presetSecret, proxyConnectionId: presetRelay, ...p } = raw
      const id = presetId(raw)
      if (presetSecret) console.warn(`[gos3] preset "${id}" contains a secret key; ignoring it (anyone who can load the UI can read presets)`)
      if (dismissedPresets.value.includes(id)) continue
      const proxyConnectionId = presetRelay && relayIds.has(presetRelay) ? presetRelay : undefined
      const existing = byId(id)
      if (existing) {
        if (existing.source === 'preset') {
          // Definition comes from the preset; credentials the user entered win
          // while the endpoint stays the same.
          const moved = !sameEndpoint(existing.endpoint, p.endpoint) || proxyConnectionId !== existing.proxyConnectionId
          update(id, {
            name: p.name ?? existing.name,
            endpoint: p.endpoint,
            proxyConnectionId,
            region: p.region ?? existing.region,
            kind: p.kind ?? existing.kind,
            forcePathStyle: p.forcePathStyle ?? existing.forcePathStyle,
            color: p.color ?? existing.color,
            accessKeyId: existing.accessKeyId || p.accessKeyId || '',
            ...(moved ? { secretAccessKey: '' } : {})
          })
        }
      } else {
        connections.value.push(completeConnection({ ...p, id, proxyConnectionId, source: 'preset', remember: p.remember ?? false }))
      }
      n++
    }
    persist()
    return n
  }

  /** Ensures the 'This server' connection for the hosting gos3. */
  function applyEmbedded(info: Info, origin: string): Connection {
    embeddedInfo.value = info
    const existing = byId(EMBEDDED_CONNECTION_ID)
    const def = {
      id: EMBEDDED_CONNECTION_ID,
      name: info.name ? `${info.name} (this server)` : 'This server',
      endpoint: origin,
      region: info.region || 'us-east-1',
      kind: 'gos3' as const,
      forcePathStyle: true,
      source: 'embedded' as const,
      serverId: info.id
    }
    let c: Connection
    if (existing) {
      c = update(EMBEDDED_CONNECTION_ID, { ...def, name: existing.source === 'embedded' && existing.name !== 'This server' && !existing.name.endsWith('(this server)') ? existing.name : def.name })
    } else {
      c = completeConnection(def)
      connections.value.unshift(c)
    }
    statuses.value[c.id] = { ...statusOf(c.id), info }
    if (!activeId.value) activeId.value = c.id
    persist()
    return c
  }

  async function loadServersJson(baseURL: string, doFetch: FetchLike): Promise<ConnectionInput[]> {
    try {
      const base = baseURL.endsWith('/') ? baseURL : `${baseURL}/`
      const res = await doFetch(new Request(new URL(`${base}servers.json`, globalThis.location?.href ?? 'http://localhost/').toString(), { cache: 'no-store' }))
      if (!res.ok) return []
      const ct = res.headers.get('content-type') ?? ''
      const text = await res.text()
      // SPA fallbacks may answer index.html with 200.
      if (ct.includes('text/html') || text.trimStart().startsWith('<')) return []
      return parseConnectionList(text)
    } catch {
      return []
    }
  }

  /**
   * Initialises the store once: hydrate from storage, merge presets, detect
   * the embedding gos3 server. Safe to call repeatedly (returns the same promise).
   */
  function init(opts: InitOptions = {}): Promise<void> {
    if (initPromise) return initPromise
    initPromise = (async () => {
      hydrate()
      listenForOtherTabs()
      const doFetch: FetchLike = opts.fetch ?? (req => globalThis.fetch(req))
      const baseURL = opts.baseURL ?? '/'
      const presets: ConnectionInput[] = []
      if (opts.presets) {
        try {
          presets.push(...parseConnectionList(opts.presets))
        } catch {
          console.warn('[gos3] invalid NUXT_PUBLIC_SERVERS JSON; ignoring')
        }
      }
      const embedded = opts.embedded === true || opts.embedded === 'true' || baseURL.startsWith('/_gos3/ui')
      const origin = opts.origin ?? globalThis.location?.origin
      const [fileList, info] = await Promise.all([
        opts.skipServersJson ? Promise.resolve([]) : loadServersJson(baseURL, doFetch),
        embedded && origin ? fetchInfo(origin, { timeoutMs: 3000, fetch: doFetch }).catch(() => null) : Promise.resolve(null)
      ])
      presets.push(...fileList)
      if (presets.length) applyPresets(presets)
      if (info && origin) applyEmbedded(info, origin)
      initialized.value = true
    })()
    return initPromise
  }

  /** Resolves once init() finished (immediately hydrates when init was never called). */
  function ready(): Promise<void> {
    if (initPromise) return initPromise
    hydrate()
    return Promise.resolve()
  }

  // -- status ---------------------------------------------------------------

  function setStatus(id: string, s: Partial<ConnectionStatus>): ConnectionStatus {
    const next = { ...statusOf(id), ...s }
    statuses.value[id] = next
    if (s.state && ['offline', 'unauthorized', 'error'].includes(s.state)) invalidateDependents(id)
    return next
  }

  async function check(c: Connection): Promise<ConnectionStatus> {
    const transport = getTransport(c)
    const doFetch: FetchLike = req => transport.send(req)
    const t0 = Date.now()
    const gen = generation(c.id)
    const stale = () => gen !== generation(c.id) || !byId(c.id)
    const done = (s: Partial<ConnectionStatus>) => {
      // The connection changed (e.g. new credentials) while this check ran: drop the result.
      if (stale()) return statusOf(c.id)
      return setStatus(c.id, { error: undefined, errorCode: undefined, ...s, proxyConnectionId: transport.proxyConnectionId, checkedAt: Date.now(), latencyMs: Date.now() - t0 })
    }

    if (c.kind === 'gos3') {
      const probe = await probeServer(c.endpoint, { timeoutMs: c.proxyConnectionId ? 15000 : 5000, fetch: doFetch })
      const info = probe.info ?? null
      if (!probe.ok && probe.error?.isNetworkError) {
        return done({ state: 'offline', info: statusOf(c.id).info, whoami: null, error: probe.error.message, errorCode: probe.error.code })
      }
      if (!hasCredentials(c)) {
        // Public info reachable (or protected by auth): the server is up.
        const up = probe.ok || probe.error?.code === 'Unauthenticated'
        return done({ state: up ? 'online' : 'error', info, whoami: null, error: up ? undefined : probe.error?.message, errorCode: up ? undefined : probe.error?.code })
      }
      try {
        const whoami = await getAdminClient(c).whoami()
        if (!stale() && whoami.server?.id && c.serverId !== whoami.server.id) update(c.id, { serverId: whoami.server.id })
        return done({ state: 'online', info: whoami.server ?? info, whoami })
      } catch (e) {
        if (e instanceof AdminError) {
          if (e.status === 401) return done({ state: 'unauthorized', info, whoami: null, error: e.message, errorCode: e.code })
          // /_gos3/info (CORS *) answered, so the server is up: a network error
          // on the signed request is the browser blocking it (CORS).
          if (e.isNetworkError && probe.ok) return done({ state: 'error', info, whoami: null, error: corsBlockedMessage(c.endpoint), errorCode: CORS_BLOCKED })
          if (e.isNetworkError) return done({ state: 'offline', info, whoami: null, error: e.message, errorCode: e.code })
          return done({ state: 'error', info, whoami: null, error: e.message, errorCode: e.code })
        }
        return done({ state: 'error', info, whoami: null, error: String(e) })
      }
    }

    // Generic S3: verify credentials with ListBuckets; opportunistically detect gos3.
    const infoP = probeServer(c.endpoint, { timeoutMs: c.proxyConnectionId ? 15000 : 3000, fetch: doFetch }).then(p => p.info ?? null)
    if (!hasCredentials(c)) return done({ state: 'unknown', info: await infoP, whoami: null })
    try {
      await getS3Client(c).listBuckets()
      return done({ state: 'online', info: await infoP, whoami: null })
    } catch (e) {
      const info = await infoP
      if (e instanceof S3Error) {
        if (e.code === 'NetworkError' && info) return done({ state: 'error', info, whoami: null, error: corsBlockedMessage(c.endpoint), errorCode: CORS_BLOCKED })
        if (e.code === 'NetworkError') return done({ state: 'offline', info, whoami: null, error: e.message, errorCode: e.code })
        if (['InvalidAccessKeyId', 'SignatureDoesNotMatch', 'InvalidToken', 'ExpiredToken', 'Unauthorized'].includes(e.code)) {
          return done({ state: 'unauthorized', info, whoami: null, error: e.message, errorCode: e.code })
        }
        // AccessDenied on ListBuckets: credentials valid but restricted.
        if (e.code === 'AccessDenied') return done({ state: 'online', info, whoami: null, error: e.message, errorCode: e.code })
        return done({ state: 'error', info, whoami: null, error: e.message, errorCode: e.code })
      }
      return done({ state: 'error', info, whoami: null, error: String(e) })
    }
  }

  /** Re-checks a connection (deduplicated while in flight). */
  function refreshStatus(id: string): Promise<ConnectionStatus> {
    const c = byId(id)
    if (!c) return Promise.resolve({ state: 'unknown', info: null, whoami: null })
    const running = inflight.get(id)
    if (running) return running
    setStatus(id, { state: 'checking' })
    const p: Promise<ConnectionStatus> = check(c).finally(() => {
      if (inflight.get(id) === p) inflight.delete(id)
    })
    inflight.set(id, p)
    return p
  }

  /** Returns the cached status if newer than maxAgeMs, else refreshes. */
  async function ensureStatus(id: string, maxAgeMs = 30000): Promise<ConnectionStatus> {
    const s = statuses.value[id]
    if (s?.checkedAt && Date.now() - s.checkedAt < maxAgeMs && s.state !== 'checking') return s
    return refreshStatus(id)
  }

  function retestDirect(id: string): Promise<ConnectionStatus> {
    invalidate(id)
    return refreshStatus(id)
  }

  function refreshAll(): Promise<ConnectionStatus[]> {
    return Promise.all(connections.value.map(c => refreshStatus(c.id)))
  }

  /** Test helper: resets all state (does not touch storage). */
  function resetState(): void {
    clearClientCache()
    connections.value = []
    activeId.value = null
    defaultId.value = null
    statuses.value = {}
    dismissedPresets.value = []
    embeddedInfo.value = null
    initialized.value = false
    initPromise = null
    hydrated = false
    inflight.clear()
    generations.clear()
  }

  return {
    // state
    connections,
    activeId,
    defaultId,
    statuses,
    dismissedPresets,
    embeddedInfo,
    initialized,
    // getters
    active,
    sorted,
    ordered,
    defaultConnection,
    byId,
    findByEndpoint,
    findByServerId,
    statusOf,
    capabilitiesOf,
    hasCredentials,
    // actions
    init,
    ready,
    hydrate,
    persist,
    syncFromStorage,
    credentialGuard,
    add,
    update,
    remove,
    setActive,
    setDefault,
    setCredentials,
    clearCredentials,
    exportData,
    exportJson,
    planImport,
    importJson,
    applyPresets,
    applyEmbedded,
    refreshStatus,
    retestDirect,
    ensureStatus,
    refreshAll,
    resetState
  }
})
