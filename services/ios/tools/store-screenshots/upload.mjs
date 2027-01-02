// Puts the listing and the drawn pictures into App Store Connect:
//   node upload.mjs --version 1.254.0 [--build 22489] [--out out]
// It fills in the iPhone version that is being prepared, and makes one if there is none, set to go
// public only by hand. It never sends a version for review and never touches the one in the store.
// Safe to run again: a picture that is already in Apple's library is used as it is.
//
// Needs the App Store Connect API key scripts/release/testflight.sh uses: ASC_API_KEY_ID,
// ASC_API_ISSUER_ID and ASC_API_KEY_PATH.
import { createHash, createPrivateKey, sign } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { setTimeout as wait } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'

import { listing } from './listing.mjs'
import { creatives, shots, targets, watchShots } from './shots.config.mjs'

const BUNDLE = 'dev.bossanova.ios'
const EDITABLE = ['PREPARE_FOR_SUBMISSION', 'REJECTED', 'METADATA_REJECTED', 'DEVELOPER_REJECTED']
const LOCALE = 'en-US'
const { values: args } = parseArgs({
  options: {
    version: { type: 'string' },
    build: { type: 'string' },
    out: { type: 'string', default: fileURLToPath(new URL('./out', import.meta.url)) },
  },
})
// make passes its own VERSION, a git description, when nobody names one.
if (!/^\d+(\.\d+){1,2}$/.test(args.version ?? '')) throw new Error('say which version, as in VERSION=1.254.0')
const env = (name) => {
  if (!process.env[name]) throw new Error(`${name} is not set`)
  return process.env[name]
}
const [keyId, issuer] = [env('ASC_API_KEY_ID'), env('ASC_API_ISSUER_ID')]
const key = createPrivateKey(readFileSync(env('ASC_API_KEY_PATH')))

const encode = (value) => Buffer.from(JSON.stringify(value)).toString('base64url')
const token = () => {
  const now = Math.floor(Date.now() / 1000)
  const claims = { iss: issuer, iat: now - 30, exp: now + 600, aud: 'appstoreconnect-v1' }
  const unsigned = `${encode({ alg: 'ES256', kid: keyId, typ: 'JWT' })}.${encode(claims)}`
  return `${unsigned}.${sign('sha256', Buffer.from(unsigned), { key, dsaEncoding: 'ieee-p1363' }).toString('base64url')}`
}
const call = async (method, path, data) => {
  const response = await fetch(`https://api.appstoreconnect.apple.com/v1/${path}`, {
    method,
    headers: { authorization: `Bearer ${token()}`, 'content-type': 'application/json' },
    body: data && JSON.stringify({ data }),
  })
  const text = await response.text()
  const json = text ? JSON.parse(text) : {}
  if (!response.ok) throw new Error(`${method} ${path}: ${json.errors?.map((e) => e.detail).join('; ') ?? response.status}`)
  return json.data
}
const to = (type, id) => ({ data: { type, id } })

const [app] = await call('GET', `apps?filter[bundleId]=${BUNDLE}`)

const findVersion = async () => {
  const open = await call('GET', `apps/${app.id}/appStoreVersions?filter[platform]=IOS&filter[appVersionState]=${EDITABLE}`)
  if (!open.length) {
    console.log(`making version ${args.version}`)
    const attributes = { platform: 'IOS', versionString: args.version, releaseType: 'MANUAL' }
    return call('POST', 'appStoreVersions', { type: 'appStoreVersions', attributes, relationships: { app: to('apps', app.id) } })
  }
  if (open[0].attributes.versionString === args.version) return open[0]
  return call('PATCH', `appStoreVersions/${open[0].id}`, { type: 'appStoreVersions', id: open[0].id, attributes: { versionString: args.version } })
}
const version = await findVersion()

const inLocale = async (path) => {
  const found = (await call('GET', path)).find((l) => l.attributes.locale === LOCALE)
  if (!found) throw new Error(`${path} has no ${LOCALE}`)
  return found
}
const words = await inLocale(`appStoreVersions/${version.id}/appStoreVersionLocalizations`)
const { name, subtitle, ...versionWords } = listing
await call('PATCH', `appStoreVersionLocalizations/${words.id}`, { type: words.type, id: words.id, attributes: versionWords })
const info = (await call('GET', `apps/${app.id}/appInfos`)).find((i) => EDITABLE.includes(i.attributes.state))
if (!info) throw new Error('the name and subtitle cannot be changed now')
const title = await inLocale(`appInfos/${info.id}/appInfoLocalizations`)
await call('PATCH', `appInfoLocalizations/${title.id}`, { type: title.type, id: title.id, attributes: { name, subtitle } })
console.log('the words are in')

const library = await call('GET', `apps/${app.id}/assetLibrary`)
const known = new Map((await call('GET', `appAssetLibraries/${library.id}/images?limit=200`)).map((i) => [i.attributes.referenceName, i]))
const READY = new Set(['PREPARE_FOR_SUBMISSION', 'READY_FOR_REVIEW', 'WAITING_FOR_REVIEW', 'IN_REVIEW', 'APPROVED'])

const picture = async (file, category) => {
  const bytes = readFileSync(join(args.out, file))
  const referenceName = `${file} ${createHash('sha256').update(bytes).digest('hex').slice(0, 8)}`
  let image = known.get(referenceName)
  if (!image || !READY.has(image.attributes.state)) {
    image = await call('POST', 'appAssetLibraryImages', {
      type: 'appAssetLibraryImages',
      attributes: { fileName: file.replaceAll('/', '-'), fileSize: bytes.length, category, referenceName },
      relationships: { assetLibrary: to('appAssetLibraries', library.id) },
    })
    for (const { method, url, offset, length, requestHeaders } of image.attributes.uploadOperations) {
      const headers = Object.fromEntries(requestHeaders.map((h) => [h.name, h.value]))
      const sent = await fetch(url, { method, headers, body: bytes.subarray(offset, offset + length) })
      if (!sent.ok) throw new Error(`${file}: the upload failed with ${sent.status}`)
    }
    await call('PATCH', `appAssetLibraryImages/${image.id}`, { type: image.type, id: image.id, attributes: { uploaded: true } })
  }
  for (let tries = 0; !READY.has(image.attributes.state); tries++) {
    if (image.attributes.state === 'FAILED' || tries === 100) throw new Error(`${file}: ${JSON.stringify(image.attributes.stateDetails ?? image.attributes.state)}`)
    await wait(3000)
    image = await call('GET', `appAssetLibraryImages/${image.id}`)
  }
  return image
}

const numbered = (folder, names) => names.map((n, i) => `${folder}/${i + 1}-${n}.png`)
const ids = shots.map((s) => s.id)
const screenshots = { placementType: 'APP_SCREENSHOT', category: 'APP_SCREENSHOTS_AND_PREVIEWS' }
const creative = { placementGroup: 'DEFAULT_PROFILE', category: 'CREATIVE_ASSETS' }
const places = [
  ...targets.map((t) => ({ ...screenshots, placementGroup: t.appleGroup, files: numbered(t.id, ids) })),
  { ...screenshots, placementGroup: 'WATCH_ULTRA_PROFILE', files: numbered('watch', watchShots) },
  ...creatives.map((c) => ({ ...creative, placementType: c.appleType, files: [`creative/${c.id}.png`] })),
]
const placed = await call('GET', `appStoreVersionLocalizations/${words.id}/placements?limit=200`)
for (const { placementType, placementGroup, category, files } of places) {
  const images = await Promise.all(files.map((file) => picture(file, category)))
  // The new version starts with the old one's pictures, and a slot holds ten at most.
  const old = placed.filter(({ attributes: a }) => a.placementType === placementType && a.placementGroup === placementGroup)
  for (const { id } of old) await call('DELETE', `appAssetLibraryPlacements/${id}`)
  const order = []
  for (const image of images) {
    const made = await call('POST', 'appAssetLibraryPlacements', {
      type: 'appAssetLibraryPlacements',
      attributes: { placementType, placementGroup },
      relationships: { image: to(image.type, image.id), appStoreVersionLocalization: to(words.type, words.id) },
    })
    order.push({ type: made.type, id: made.id })
  }
  if (order.length > 1) {
    await call('POST', 'appAssetLibraryPlacementOrderingRequests', {
      type: 'appAssetLibraryPlacementOrderingRequests',
      attributes: { placementGroup },
      relationships: { orderedPlacements: { data: order }, appStoreVersionLocalization: to(words.type, words.id) },
    })
  }
  console.log(`${placementType} ${placementGroup}: ${files.length}`)
}

if (args.build) {
  const [build] = await call('GET', `builds?filter[app]=${app.id}&filter[version]=${args.build}&filter[processingState]=VALID`)
  if (!build) throw new Error(`build ${args.build} is not ready`)
  await call('PATCH', `appStoreVersions/${version.id}/relationships/build`, { type: 'builds', id: build.id })
  console.log(`build ${args.build} is chosen`)
}
console.log(`version ${args.version} is filled in, and not sent for review`)
