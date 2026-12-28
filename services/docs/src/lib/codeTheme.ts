import type { PrismTheme } from 'prism-react-renderer'

/** Code sits on the dark panel in both themes, as it does on bossanova.dev. */
export const codeTheme: PrismTheme = {
  plain: { color: 'var(--panel-text)', backgroundColor: 'var(--panel)' },
  styles: [
    {
      types: ['comment', 'prolog', 'cdata'],
      style: { color: 'var(--panel-comment)', fontStyle: 'normal' },
    },
    { types: ['string', 'attr-value', 'char'], style: { color: '#9adcb4' } },
    { types: ['property', 'attr-name', 'variable'], style: { color: '#93c2ff' } },
    { types: ['keyword', 'boolean', 'number', 'constant'], style: { color: '#ffc58a' } },
    { types: ['function', 'builtin', 'tag'], style: { color: '#6aaaff' } },
    { types: ['parameter', 'operator', 'punctuation'], style: { color: '#b9bec9' } },
  ],
}
