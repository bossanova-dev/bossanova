import assert from 'node:assert/strict'
import test from 'node:test'
import { strayColours } from './check-macos-colours.mjs'

for (const [name, swift, count] of [
  ['a system style', 'Text("a").foregroundStyle(.secondary)', 1],
  ['a SwiftUI colour', 'Image(web: .star).foregroundStyle(Color.yellow)', 1],
  ['a colour made in place', 'Rectangle().fill(Color(red: 1, green: 0, blue: 0))', 1],
  [
    'a system colour wrapped for SwiftUI',
    '.background(Color(nsColor: .controlBackgroundColor))',
    1,
  ],
  ['an AppKit colour', 'layer.backgroundColor = NSColor.labelColor.cgColor', 1],
  ['a material', '.background(Capsule().fill(.regularMaterial))', 1],
  ['a text token without its contrast step', 'Text("a").foregroundStyle(Token.text3)', 1],
  ['the full-strength text token', 'Text("a").foregroundStyle(Token.text)', 0],
  ['a grouped form on the system ground', 'Form { }.formStyle(.grouped)', 1],
  ["a form in the web's tokens", 'Form { }.tokenForm()', 0],
  ['a list on the system ground', 'List(items) { i in Text(i) }.listStyle(.inset)', 1],
  ['a sheet on the system ground', 'Text("a").sheet(isPresented: $shown) { Text("b") }', 1],
  ['a sheet on a token ground', 'Text("a").tokenSheet(isPresented: $shown) { Text("b") }', 0],
  ['a list on a token ground', 'List(items) { i in Text(i) }.listStyle(.inset).tokenList()', 0],
  ["a list on the iPhone's token ground", 'List(items) { i in Text(i) }.tokenGround()', 0],
  ['a named colour', 'Text("a").foregroundStyle(.white)', 1],
  ['a hierarchical style on a token-less shape', 'Circle().fill(.tertiary)', 1],
  [
    'tokens and palette roles',
    'Text("a").foregroundStyle(Palette.secondary).background(Token.bg)',
    0,
  ],
  ['a status colour', 'Text("a").foregroundStyle(Color.bossWarning).background(Color.clear)', 0],
  [
    'a label colour picked by an operator',
    'Circle().fill(Color(hex: label.color) ?? Palette.secondary)',
    0,
  ],
  ['comments and strings', '// Color.yellow and .secondary\nText(".secondary Color.red")', 0],
  ['words that only start like a style', 'ToolbarItem(placement: .primaryAction) { }', 0],
]) {
  test(`${name}: ${count}`, () => {
    assert.equal(strayColours(swift).length, count)
  })
}

test('a new hard-coded colour in a Mac view fails', () => {
  const hits = strayColours(
    'struct A: View {\n  var body: some View {\n    Text("x").foregroundStyle(.secondary)\n  }\n}',
  )
  assert.deepEqual(hits, [{ line: 3, rule: 'a system style', text: '.secondary' }])
})
