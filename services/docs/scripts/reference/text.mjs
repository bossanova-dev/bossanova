// Text helpers shared by the generated reference pages.

// Ticket ids, repo paths and server internals leak into code comments. A reader
// of the public docs cannot follow any of them, so a sentence that leans on one
// is dropped rather than printed.
const INTERNAL =
  /\bBOS-\d+|\bbosso\b|docs\/structure|Unimplemented|\bRPC\b|FindSession|reverse stream|in-lockstep|DaemonService\.|\bplaintext\b|\bseal(s|ed|ing)?\b|WorkOS|buf breaking/i

export function sentences(text) {
  return text
    .replace(/\s+/g, ' ')
    .trim()
    .split(/(?<=[.!?])\s+(?=[A-Z`"])/)
    .filter(Boolean)
}

/** Drops the sentences only a Bossanova contributor could use. */
export function publicText(text = '') {
  return sentences(text.replace(/\s*\((?:see )?BOS-\d+[^)]*\)/g, ''))
    .filter((sentence) => !INTERNAL.test(sentence))
    .join(' ')
    .replace(/\s—\s/g, ': ')
    .replace(/^[a-z](?=[a-z]* )/, (letter) => letter.toUpperCase())
}

/** Escapes MDX syntax outside code spans. */
export function mdx(text = '') {
  return text
    .split(/(`[^`]*`)/)
    .map((part, index) => (index % 2 ? part : part.replace(/([{}<])/g, '\\$1')))
    .join('')
}

/** The same, for a table cell. */
export function cell(text = '') {
  return mdx(text)
    .replace(/\s*\n\s*/g, ' ')
    .replace(/(?<!\\)\|/g, '\\|')
}

export function table(headers, rows) {
  if (rows.length === 0) return ''
  const line = (cells) => `| ${cells.join(' | ')} |`
  return [line(headers), line(headers.map(() => '---')), ...rows.map(line)].join('\n')
}

export function frontmatter(fields) {
  const lines = Object.entries(fields)
    .filter(([, value]) => value !== undefined)
    .map(([key, value]) => `${key}: ${JSON.stringify(value)}`)
  return `---\n${lines.join('\n')}\n---\n`
}

export function fence(language, body) {
  return `\`\`\`${language}\n${body.trimEnd()}\n\`\`\``
}

/** `boss session serve start` → `boss-session-serve-start`, the id Docusaurus would also derive. */
export function anchor(text) {
  return text
    .toLowerCase()
    .replace(/[^a-z0-9_]+/g, '-')
    .replace(/^-|-$/g, '')
}
