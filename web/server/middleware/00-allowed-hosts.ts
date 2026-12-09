// Host check for the console's own pages (standalone Node server only).
//
// The SPA shell inlines the public runtime config, including the preset
// connections from NUXT_PUBLIC_SERVERS, and `servers.json` holds presets
// too. A website that DNS-rebinds its own name to the console's address
// becomes same-origin and could read them. Requests that can return presets
// therefore need a Host (and, behind a proxy, X-Forwarded-Host / Forwarded
// host) the attacker cannot control: an IP address, localhost, a name that
// cannot exist in public DNS (single label, .local, .internal, .home.arpa,
// .lan, …) or a name listed in GOS3_UI_ALLOWED_HOSTS ("*" accepts any).
// Other hosts get 421 Misdirected Request. Without presets the shell holds
// nothing server-side worth reading, so any Host is served.
//
// The /api/discovery/* routes apply their own, stricter check
// (../utils/discovery/http.ts rejectForeignRequest).
//
// The servers.json route repeats the check (refuseForeignConsoleHost), so a
// path the router sends there cannot skip it even if isPresetsFilePath
// missed it.
import { hasConfiguredPresets, isPresetsFilePath, refuseForeignConsoleHost } from '../utils/discovery/http'

export default defineEventHandler((event) => {
  if (!isPresetsFilePath(event.path ?? '') && !hasConfiguredPresets(useRuntimeConfig(event).public?.servers)) return
  return refuseForeignConsoleHost(event)
})
