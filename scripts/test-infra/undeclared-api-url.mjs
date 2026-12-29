import { readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

import { tempDir } from './test-tmpdir.mjs'

// Import for its effect, in tests that send fake requests to Linear. They run beside a copy of this
// repository's `.boss-skills.json` that declares no `apiUrl`, with no LINEAR_API_ENDPOINT, so where
// the repository's own tickets live never decides whether they pass.
const CONFIG = '.boss-skills.json'
const config = JSON.parse(
  readFileSync(fileURLToPath(new URL(`../../${CONFIG}`, import.meta.url)), 'utf8'),
)
delete config.trackerConfig?.linear?.apiUrl
const dir = tempDir('undeclared-api-url-')
writeFileSync(join(dir, CONFIG), JSON.stringify(config))
process.chdir(dir)
delete process.env.LINEAR_API_ENDPOINT
