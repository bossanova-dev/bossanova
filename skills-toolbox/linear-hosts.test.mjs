import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  bareUploadUrlPattern,
  isUploadHostname,
  uploadOrigin,
  uploadUrls,
} from './linear-hosts.mjs'

test('the upload origin swaps the leading api of the API host for uploads', () => {
  const cases = {
    'https://api.linear.app/graphql': 'https://uploads.linear.app',
    'https://api-staging.issues.so/graphql': 'https://uploads-staging.issues.so',
    'https://api.issues.so/graphql': 'https://uploads.issues.so',
    'https://api.tracker.example:8443/graphql': 'https://uploads.tracker.example:8443',
    'http://api.tracker.example/graphql': 'http://uploads.tracker.example',
    'https://API.Tracker.Example/graphql': 'https://uploads.tracker.example',
  }
  for (const [endpoint, origin] of Object.entries(cases))
    assert.equal(uploadOrigin(endpoint), origin, endpoint)
})

test('any other API URL has no upload origin', () => {
  for (const endpoint of [
    'https://api-foo.com/graphql',
    'https://api.localhost/graphql',
    'https://api.example./graphql',
    'https://tracker.example.com/graphql',
    'https://apis.example.com/graphql',
    'https://v2.api.example.com/graphql',
    'https://127.0.0.1/graphql',
    'http://[::1]:8080/graphql',
    'foo://api.tracker.example/graphql',
    'api.linear.app',
    'not a url',
    '',
    undefined,
  ])
    assert.equal(uploadOrigin(endpoint), null, String(endpoint))
})

test("upload URLs are Linear's plus the one for LINEAR_API_ENDPOINT", () => {
  const origins = (env) => uploadUrls(env).map((url) => url.origin)
  assert.deepEqual(origins({}), ['https://uploads.linear.app'])
  assert.deepEqual(origins({ LINEAR_API_ENDPOINT: 'https://api.linear.app/graphql' }), [
    'https://uploads.linear.app',
  ])
  assert.deepEqual(origins({ LINEAR_API_ENDPOINT: 'https://tracker.example/graphql' }), [
    'https://uploads.linear.app',
  ])
  assert.deepEqual(origins({ LINEAR_API_ENDPOINT: 'https://api-staging.issues.so/graphql' }), [
    'https://uploads.linear.app',
    'https://uploads-staging.issues.so',
  ])
})

test("an upload hostname is Linear's, or the one for LINEAR_API_ENDPOINT", () => {
  const env = { LINEAR_API_ENDPOINT: 'https://api.issues.so/graphql' }
  assert.equal(isUploadHostname('Uploads.Linear.app', {}), true)
  assert.equal(isUploadHostname('uploads.issues.so', {}), false)
  assert.equal(isUploadHostname('uploads.linear.app', env), true)
  assert.equal(isUploadHostname('uploads.issues.so', env), true)
  assert.equal(isUploadHostname('uploads.issues.so.evil.example', env), false)
})

test('the bare upload URL pattern matches the upload hosts literally', () => {
  const env = { LINEAR_API_ENDPOINT: 'https://api.tracker.example:8443/graphql' }
  const text = [
    'https://uploads.linear.app/a',
    'https://uploads.tracker.example:8443/b',
    'https://uploadsXtracker.example:8443/c',
    'https://uploads.tracker.example/d',
  ].join(' ')
  assert.deepEqual(text.match(bareUploadUrlPattern(env)), [
    'https://uploads.linear.app/a',
    'https://uploads.tracker.example:8443/b',
  ])
})
