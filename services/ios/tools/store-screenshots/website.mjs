// The browser and the font are the website's, so this folder needs no packages of its own:
//   pnpm install --filter ./services/marketing
import { createRequire } from 'node:module'
import { pathToFileURL } from 'node:url'

const website = createRequire(new URL('../../../marketing/package.json', import.meta.url))
export const { chromium } = website('@playwright/test')
export const fontUrl = pathToFileURL(website.resolve('@fontsource-variable/inter/files/inter-latin-opsz-normal.woff2')).href
