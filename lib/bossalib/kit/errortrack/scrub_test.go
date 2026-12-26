package errortrack

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/getsentry/sentry-go"
)

func TestScrub_TableDriven(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "github pat",
			in:   "token ghp_AbCdEf0123456789AbCdEf0123456789AbCd is leaked",
			want: "token [REDACTED] is leaked",
		},
		{
			name: "github ghs",
			in:   "Authorization: token ghs_AbCdEf0123456789AbCdEf0123456789AbCd",
			want: "Authorization: token [REDACTED]",
		},
		{
			name: "jwt",
			in:   "bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.dGhpc2lzbm90YXNpZ25hdHVyZWJ1dGl0c2xvbmdlbm91Z2g",
			want: "bearer [REDACTED]",
		},
		{
			name: "email",
			in:   "user person@example.invalid hit an error",
			want: "user [REDACTED] hit an error",
		},
		{
			name: "github fine grained pat",
			in:   "token github_pat_11EXAMPLE0abcdefghijklmnopqrstuvwxyz1234567890ABCDEFGHIJKLMNOPQRSTUVWXYZ leaked",
			want: "token [REDACTED] leaked",
		},
		{
			name: "authorization bearer",
			in:   "Authorization: Bearer abcdefghijklmnopqrstuvwxyz123456",
			want: "Authorization: Bearer [REDACTED]",
		},
		{
			name: "bearer opaque",
			in:   "Bearer abcdefghijklmnopqrstuvwxyz123456 failed",
			want: "Bearer [REDACTED] failed",
		},
		{
			name: "authorization basic",
			in:   "Authorization: Basic dXNlcjpwYXNzd29yZA== failed",
			want: "Authorization: Basic [REDACTED] failed",
		},
		{
			name: "authorization token lowercase",
			in:   "authorization: token abc123secret extra",
			want: "authorization: token [REDACTED] extra",
		},
		{
			name: "authorization digest with spaced commas",
			in:   `Authorization: Digest username="u", realm="r", nonce="n", response="r1"`,
			want: "Authorization: Digest [REDACTED]",
		},
		{
			name: "authorization digest preserves later lines",
			in:   "Authorization: Digest username=\"u\", realm=\"r\", response=\"r1\"\nnext line",
			want: "Authorization: Digest [REDACTED]\nnext line",
		},
		{
			name: "authorization mac with spaced commas",
			in:   `Authorization: MAC id="h480djs93hd8", ts="1336363200", nonce="dj83hs9s", mac="bhCQXTVyfj5cmA9uKkPFx1zeOXM="`,
			want: "Authorization: MAC [REDACTED]",
		},
		{
			name: "authorization aws4 with spaced commas",
			in:   `Authorization: AWS4-HMAC-SHA256 Credential=AKIAEXAMPLE/20211231/us-east-1/s3/aws4_request, SignedHeaders=host;x-amz-date, Signature=abc123`,
			want: "Authorization: AWS4-HMAC-SHA256 [REDACTED]",
		},
		{
			name: "env secret",
			in:   "API_KEY=sk_live_abcdef123 failed",
			want: "API_KEY=[REDACTED] failed",
		},
		{
			name: "env secret with a suffixed key name",
			in:   "APP_LINEAR_API_KEY_WEB_2=hunter2 failed",
			want: "APP_LINEAR_API_KEY_WEB_2=[REDACTED] failed",
		},
		{
			name: "colon secret",
			in:   "password: hunter2 was wrong",
			want: "password: [REDACTED] was wrong",
		},
		{
			name: "innocuous",
			in:   "ordinary error with no secrets",
			want: "ordinary error with no secrets",
		},
		{
			name: "empty",
			in:   "",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := scrub(tt.in, ""); got != tt.want {
				t.Fatalf("scrub(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestScrub_HomePathNormalized(t *testing.T) {
	got := scrub("open /Users/example/.bossanova/config", "/Users/example")
	want := "open ~/.bossanova/config"
	if got != want {
		t.Fatalf("scrub home = %q, want %q", got, want)
	}
}

// TestCapMessage_Boundary exercises the exact messageCap boundary in
// scrub.go:104 (len(s) <= messageCap). Kills CONDITIONALS_BOUNDARY: a string of
// exactly messageCap bytes must be returned untouched; only one byte more is
// truncated. Swapping <= for < would wrongly truncate the at-cap case.
func TestCapMessage_Boundary(t *testing.T) {
	tests := []struct {
		name         string
		length       int
		wantTruncate bool
	}{
		{name: "below cap", length: messageCap - 1, wantTruncate: false},
		{name: "exactly cap", length: messageCap, wantTruncate: false},
		{name: "one over cap", length: messageCap + 1, wantTruncate: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := strings.Repeat("a", tt.length)
			got := capMessage(in)
			if tt.wantTruncate {
				if !strings.HasSuffix(got, truncMarker) {
					t.Fatalf("capMessage(len=%d) = %q, want truncated", tt.length, got)
				}
				if got != in[:messageCap]+truncMarker {
					t.Fatalf("capMessage(len=%d) truncated incorrectly", tt.length)
				}
			} else if got != in {
				t.Fatalf("capMessage(len=%d) modified an at-or-below-cap string", tt.length)
			}
		})
	}
}

// TestCapMessage_UTF8Boundary ensures truncation never splits a multi-byte rune.
// Slicing at a fixed byte offset (scrub.go:107) can cut mid-rune when the message
// contains non-ASCII text, emitting invalid UTF-8 as the Sentry message. The cut
// must back up to a rune boundary so the result stays valid UTF-8.
func TestCapMessage_UTF8Boundary(t *testing.T) {
	// Place a 3-byte rune (€, U+20AC) straddling the cap so byte messageCap lands
	// in the middle of the rune. A naive s[:messageCap] would leave a dangling
	// continuation byte.
	in := strings.Repeat("a", messageCap-1) + "€" + strings.Repeat("b", 10)
	got := capMessage(in)

	if !utf8.ValidString(got) {
		t.Fatalf("capMessage produced invalid UTF-8: %q", got[len(got)-len(truncMarker)-4:])
	}
	if !strings.HasSuffix(got, truncMarker) {
		t.Fatalf("capMessage = %q, want %s suffix", got, truncMarker)
	}
	// The whole € rune must be dropped (it started at messageCap-1 and would not
	// fit within the cap), leaving only the ASCII prefix before it.
	if want := strings.Repeat("a", messageCap-1) + truncMarker; got != want {
		t.Fatalf("capMessage truncated incorrectly: got %d-byte body, want cut before the rune", len(got)-len(truncMarker))
	}
}

func TestBeforeSend_StripsRequestBodyAndCookies(t *testing.T) {
	event := &sentry.Event{
		Message: "user person@example.invalid failed",
		Request: &sentry.Request{
			Data:        `{"password":"hunter2"}`,
			Cookies:     "session=abc123",
			Headers:     map[string]string{"Authorization": "token ghp_AbCdEf0123456789AbCdEf0123456789AbCd"},
			QueryString: "email=person@example.invalid&token=ghp_AbCdEf0123456789AbCdEf0123456789AbCd",
		},
	}

	got := beforeSend("test")(event, nil)
	if got.Request.Data != "" {
		t.Fatalf("request data = %q, want empty", got.Request.Data)
	}
	if got.Request.Cookies != "" {
		t.Fatalf("request cookies = %q, want empty", got.Request.Cookies)
	}
	if len(got.Request.Headers) != 0 {
		t.Fatalf("request headers = %#v, want empty", got.Request.Headers)
	}
	if strings.Contains(got.Request.QueryString, "person@example.invalid") || strings.Contains(got.Request.QueryString, "ghp_") {
		t.Fatalf("request query string not scrubbed: %q", got.Request.QueryString)
	}
}

func TestBeforeSend_TruncatesGiantMessages(t *testing.T) {
	event := &sentry.Event{Message: strings.Repeat("a", 5001)}

	got := beforeSend("test")(event, nil)
	if len(got.Message) > 2100 {
		t.Fatalf("message length = %d, want capped around 2000", len(got.Message))
	}
	if !strings.HasSuffix(got.Message, "[truncated]") {
		t.Fatalf("message suffix = %q, want [truncated]", got.Message[len(got.Message)-20:])
	}
}

func TestBeforeSend_ScrubsStacktraces(t *testing.T) {
	home := testHome(t)
	event := &sentry.Event{
		Exception: []sentry.Exception{{
			Type:  "token github_pat_11EXAMPLE0abcdefghijklmnopqrstuvwxyz1234567890ABCDEFGHIJKLMNOPQRSTUVWXYZ",
			Value: "Authorization: Bearer abcdefghijklmnopqrstuvwxyz123456",
			Stacktrace: &sentry.Stacktrace{Frames: []sentry.Frame{{
				Filename:    home + "/project/main.go",
				AbsPath:     home + "/project/main.go",
				Function:    "run ghp_AbCdEf0123456789AbCdEf0123456789AbCd",
				Module:      "person@example.invalid/module",
				Package:     "pkg github_pat_11EXAMPLE0abcdefghijklmnopqrstuvwxyz1234567890ABCDEFGHIJKLMNOPQRSTUVWXYZ",
				ContextLine: "Authorization: Bearer abcdefghijklmnopqrstuvwxyz123456",
				PreContext:  []string{"email person@example.invalid"},
				PostContext: []string{"token ghp_AbCdEf0123456789AbCdEf0123456789AbCd"},
				Vars:        map[string]interface{}{"secret": "ghp_AbCdEf0123456789AbCdEf0123456789AbCd"},
			}}},
		}},
		Threads: []sentry.Thread{{
			Stacktrace: &sentry.Stacktrace{Frames: []sentry.Frame{{
				AbsPath:     home + "/thread.go",
				ContextLine: "person@example.invalid",
			}}},
		}},
	}

	got := beforeSend("test")(event, nil)
	frame := got.Exception[0].Stacktrace.Frames[0]
	for _, value := range []string{
		got.Exception[0].Type,
		got.Exception[0].Value,
		frame.Filename,
		frame.AbsPath,
		frame.Function,
		frame.Module,
		frame.Package,
		frame.ContextLine,
		strings.Join(frame.PreContext, " "),
		strings.Join(frame.PostContext, " "),
		got.Threads[0].Stacktrace.Frames[0].AbsPath,
		got.Threads[0].Stacktrace.Frames[0].ContextLine,
	} {
		assertNoPII(t, value)
	}
	if len(frame.Vars) != 0 {
		t.Fatalf("frame vars = %#v, want cleared", frame.Vars)
	}
	assertEventNoPII(t, got)
}

func TestBeforeSend_ClearsUserAndRequestEnvScrubsURL(t *testing.T) {
	event := &sentry.Event{
		User: sentry.User{
			ID:    "123",
			Email: "person@example.invalid",
			Name:  "Example User",
		},
		Request: &sentry.Request{
			URL:         "https://example.invalid/path/person@example.invalid?token=github_pat_11EXAMPLE0abcdefghijklmnopqrstuvwxyz1234567890ABCDEFGHIJKLMNOPQRSTUVWXYZ",
			QueryString: "Authorization: Bearer abcdefghijklmnopqrstuvwxyz123456",
			Env:         map[string]string{"API_KEY": "sk_live_example"},
		},
	}

	got := beforeSend("test")(event, nil)
	if !got.User.IsEmpty() {
		t.Fatalf("user = %#v, want empty", got.User)
	}
	if len(got.Request.Env) != 0 {
		t.Fatalf("request env = %#v, want empty", got.Request.Env)
	}
	assertNoPII(t, got.Request.URL)
	assertNoPII(t, got.Request.QueryString)
	assertEventNoPII(t, got)
}

func TestBeforeSend_ScrubsNestedEventData(t *testing.T) {
	home := testHome(t)
	event := &sentry.Event{
		Transaction: "GET /users/person@example.invalid",
		ServerName:  "host-person@example.invalid",
		Fingerprint: []string{
			"github_pat_11EXAMPLE0abcdefghijklmnopqrstuvwxyz1234567890ABCDEFGHIJKLMNOPQRSTUVWXYZ",
		},
		Tags: map[string]string{
			"auth":                   "Authorization: Bearer abcdefghijklmnopqrstuvwxyz123456",
			"person@example.invalid": "tag-key",
		},
		Contexts: map[string]sentry.Context{
			"custom": {
				"nested": map[string]interface{}{
					"email": "person@example.invalid",
					"list": []interface{}{
						"ghp_AbCdEf0123456789AbCdEf0123456789AbCd",
						map[string]interface{}{"path": home + "/project"},
					},
				},
			},
			"person@example.invalid": {
				"key": "context-key",
			},
		},
		Breadcrumbs: []*sentry.Breadcrumb{{
			Message: "github_pat_11EXAMPLE0abcdefghijklmnopqrstuvwxyz1234567890ABCDEFGHIJKLMNOPQRSTUVWXYZ",
			Data: map[string]interface{}{
				"nested": map[string]interface{}{
					"bearer": "Bearer abcdefghijklmnopqrstuvwxyz123456",
				},
				"slice": []interface{}{"person@example.invalid"},
			},
		}},
	}

	got := beforeSend("test")(event, nil)
	for _, value := range []string{
		got.Transaction,
		got.ServerName,
		strings.Join(got.Fingerprint, " "),
		got.Tags["auth"],
		got.Breadcrumbs[0].Message,
		got.Contexts["custom"]["nested"].(map[string]interface{})["email"].(string),
		got.Contexts["custom"]["nested"].(map[string]interface{})["list"].([]interface{})[0].(string),
		got.Contexts["custom"]["nested"].(map[string]interface{})["list"].([]interface{})[1].(map[string]interface{})["path"].(string),
		got.Breadcrumbs[0].Data["nested"].(map[string]interface{})["bearer"].(string),
		got.Breadcrumbs[0].Data["slice"].([]interface{})[0].(string),
	} {
		assertNoPII(t, value)
	}
	assertEventNoPII(t, got)
}

func assertNoPII(t *testing.T, value string) {
	t.Helper()
	home, _ := os.UserHomeDir()
	for _, leaked := range []string{
		"person@example.invalid",
		"github_pat_",
		"ghp_",
		"abcdefghijklmnopqrstuvwxyz123456",
		"/Users/example",
		home,
	} {
		if leaked != "" && strings.Contains(value, leaked) {
			t.Fatalf("%q still contains %q", value, leaked)
		}
	}
}

func assertEventNoPII(t *testing.T, event *sentry.Event) {
	t.Helper()
	payload, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	assertNoPII(t, string(payload))
}

func testHome(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("user home unavailable")
	}
	return home
}

// TestCapMessageInvalidUTF8NoPanic feeds capMessage a run of UTF-8 continuation
// bytes (each byte fails utf8.RuneStart) longer than messageCap. The rune-boundary
// backup must stop at cut==0; if the loop guard let cut go negative it would slice
// s[:-1] and panic. The whole prefix is dropped, leaving just the truncation marker.
func TestCapMessageInvalidUTF8NoPanic(t *testing.T) {
	s := strings.Repeat("\x80", messageCap+1)
	got := capMessage(s)
	if got != truncMarker {
		t.Fatalf("capMessage(invalid utf8) = %q, want %q", got, truncMarker)
	}
}
