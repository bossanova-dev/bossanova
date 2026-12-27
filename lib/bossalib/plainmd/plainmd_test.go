package plainmd

import "testing"

// TestWords: the markers a terminal would show raw are gone, bullets
// read as "•", and the words stay in order.
func TestWords(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"**Keep** the `cache`?", "Keep the cache?"},
		{"## Next steps\n\n1. **Keep it**\n   - one review\n   * two merges\n2. Split", "1. Keep it • one review • two merges 2. Split"},
		{"> quoted\n\n---\n\n```go\nx := 1\n```\nupdate `__init__.py` and __bold__", "quoted update __init__.py and bold"},
		{"## Done", "Done"},
		{"a **b** `c", "a b c"},
		{"plain words\nacross lines", "plain words across lines"},
	} {
		if got := Words(tt.in); got != tt.want {
			t.Errorf("Words(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestWordsEdgeCases: emphasis goes only where it is emphasis, fences
// of either kind go, an unclosed fence hides only its own line, and a table
// reads as its cells.
func TestWordsEdgeCases(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"update __init__.py and __bold__.", "update __init__.py and bold."},
		{"an *italic* word, ***both*** and *.go files", "an italic word, both and *.go files"},
		{"**bold *nested* text** and 5 * 3 * 2", "bold nested text and 5 * 3 * 2"},
		{"~~~\ncode\n~~~\nafter", "after"},
		{"before\n\n````md\n```\nstill code\n````\nafter", "before after"},
		{"| Option | Cost |\n|---|:---:|\n| Retry | low |", "• Option, Cost • Retry, low"},
		{"text\n```go\nx := 1\n\nShould I push it?", "text x := 1 Should I push it?"},
		{"```\n```", ""},
		{"****", ""},
		{"**`config.yaml`** is `**raw**`", "config.yaml is **raw**"},
		{"Run `make  test` now", "Run make test now"},
		{"Run` make test `now and tell me if it passes.", "Run make test now and tell me if it passes."},
		{"keep` `apart and `x` and ` y`.", "keep apart and x and y."},
		{"# Status ##\n\n## Done ###", "Status Done"},
		{"“Done.\n## Should I open the PR? ##”", "“Done. Should I open the PR?”"},
		{"Run *` make test `* now", "Run make test now"},
		{"Use __` x `__ here", "Use x here"},
	} {
		if got := Words(tt.in); got != tt.want {
			t.Errorf("Words(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
