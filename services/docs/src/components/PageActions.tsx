import React, { useEffect, useState } from 'react'
import { useLocation } from '@docusaurus/router'
import { markdownPath } from '../lib/markdownPath'

async function copyMarkdown(path: string): Promise<void> {
  const text = fetch(path).then((response) => {
    if (!response.ok) throw new Error(`could not read ${path}`)
    return response.text()
  })
  // Safari only allows a copy that starts inside the click, so it is handed the
  // promise. Other browsers may lack ClipboardItem for text.
  if (typeof ClipboardItem === 'undefined') {
    await navigator.clipboard.writeText(await text)
    return
  }
  const blob = text.then((body) => new Blob([body], { type: 'text/plain' }))
  await navigator.clipboard.write([new ClipboardItem({ 'text/plain': blob })])
}

const LABELS = { ready: 'Copy page', copied: 'Copied', failed: 'Could not copy' }

/** Copy a page for an agent, or open it as Markdown. */
export default function PageActions(): React.ReactElement {
  const path = markdownPath(useLocation().pathname)
  const [state, setState] = useState<keyof typeof LABELS>('ready')

  useEffect(() => {
    if (state === 'ready') return undefined
    const timer = setTimeout(() => setState('ready'), 2000)
    return () => clearTimeout(timer)
  }, [state])

  return (
    <div className="pageActions">
      <button
        type="button"
        aria-live="polite"
        onClick={() => {
          copyMarkdown(path).then(
            () => setState('copied'),
            () => setState('failed'),
          )
        }}
      >
        {LABELS[state]}
      </button>
      <a href={path}>View as Markdown</a>
    </div>
  )
}
