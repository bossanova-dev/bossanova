const LINEAR_UPLOAD_ORIGIN = 'https://uploads.linear.app'

/**
 * The API URL's origin with the leading `api` of its host changed to `uploads`. Only a host of
 * three or more labels whose first is `api` or starts with `api-` has one.
 *
 * @param {string | undefined} endpoint the GraphQL URL
 * @returns {string | null}
 */
export function uploadOrigin(endpoint) {
  let url
  try {
    url = new URL(endpoint ?? '')
  } catch {
    return null
  }
  if (url.protocol !== 'https:' && url.protocol !== 'http:') return null
  const labels = url.hostname.split('.').filter(Boolean)
  if (labels.length < 3 || !/^api(-|$)/.test(labels[0])) return null
  url.hostname = `uploads${url.hostname.slice('api'.length)}`
  return url.origin
}

/**
 * Where an uploaded file may be: Linear's host, and the one for `LINEAR_API_ENDPOINT`. For
 * recognising uploads only; the API key goes to `uploadOrigin` of the request's own endpoint.
 *
 * @param {NodeJS.ProcessEnv} [env]
 * @returns {URL[]}
 */
export function uploadUrls(env = process.env) {
  const origins = new Set([LINEAR_UPLOAD_ORIGIN, uploadOrigin(env.LINEAR_API_ENDPOINT)])
  return [...origins].filter((origin) => origin !== null).map((origin) => new URL(origin))
}

/**
 * Whether a parsed URL's `hostname` is an upload host.
 *
 * @param {string} hostname
 * @param {NodeJS.ProcessEnv} [env]
 * @returns {boolean}
 */
export function isUploadHostname(hostname, env = process.env) {
  return uploadUrls(env).some((upload) => upload.hostname === hostname.toLowerCase())
}

/**
 * Bare upload URLs in prose. A match stops at whitespace and at the quote and bracket characters
 * that fence markdown and HTML; parentheses can belong to an asset path, so they are kept.
 *
 * @param {NodeJS.ProcessEnv} [env]
 * @returns {RegExp}
 */
export function bareUploadUrlPattern(env = process.env) {
  const hosts = uploadUrls(env).map(({ host }) => host.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
  return new RegExp(`https?://(?:${hosts.join('|')})/[^\\s<>\\]"']*`, 'gi')
}
