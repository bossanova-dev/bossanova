export type BoldPart = { at: number; text: string; isBold: boolean }

/** Splits `Open **Settings**` into plain and bold parts. */
export function boldParts(text: string): BoldPart[] {
  let at = 0
  return text
    .split(/(\*\*[^*]+\*\*)/)
    .filter(Boolean)
    .map((part) => {
      const isBold = part.startsWith('**')
      const found = { at, text: isBold ? part.slice(2, -2) : part, isBold }
      at += part.length
      return found
    })
}
