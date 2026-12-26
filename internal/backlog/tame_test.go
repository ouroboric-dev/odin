package backlog

import (
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
)

func TestTameDropsWhatIsNotSeenAndKeepsWhatWritingNeeds(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"a\x1b[31mb\tc\nd\u2028e":                         "a [31mb c d e",
		"a\u200eb\u202ec\u2066d\u061ce":                   "abcde",
		"a\u200bb\ufeffc\u00add\u2060e\u180ef\U000e0041g": "abcdefg",
		"👩\u200d💻 می\u200cروم हिन्दी العَرَبِيَّة cafe\u0301": "👩\u200d💻 می\u200cروم हिन्दी العَرَبِيَّة cafe\u0301",
		"a\u115fb\u1160c\u3164d\uffa0ef\u034fg":               "abcdefg",
		"✉\ufe0f":                                             "✉\ufe0f",                   // the selector belongs to the sign
		"\u0600\u0661 \u06dd\u0662":                           "\u0600\u0661 \u06dd\u0662", // signs that are seen
	} {
		if got := Tame(in); got != want {
			t.Errorf("Tame(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTameLinesKeepsTheLinesAndTheirLength(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", lineLimit+100)
	got := TameLines("one\r\n\ttwo\x1b\u202e\rthree\u200b\n" + long + "\n")
	if want := "one\n\ttwo  three\n" + long + "\n"; got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestASchemaFaultHoldsNoTextThatRedactionTakesOut(t *testing.T) {
	t.Parallel()
	const item = `"item":{"ref":"r","key":"K-1","title":"t","body":"","state":"open"`
	for name, mark := range map[string]string{"a direction mark": `\u200e`, "a combining accent": `\u0301`} {
		split := fakeToken[:4] + mark + fakeToken[4:]
		for where, answer := range map[string]string{
			"a member of the answer": `{"version":1,"op":"get",` + item + `},"` + split + `":1}`,
			"a member of the item":   `{"version":1,"op":"get",` + item + `,"` + split + `":1}}`,
			"a member given twice":   `{"version":1,"op":"get",` + item + `},"` + split + `":1,"` + split + `":2}`,
			"a value":                `{"version":1,"op":"` + split + `"}`,
			"a text that is no JSON": `{"` + split + `":1,"` + split + `":2,`,
		} {
			t.Run(name+" in "+where, func(t *testing.T) {
				t.Parallel()
				c, _ := opAdapter(t, describeBoth, answer)
				_, err := doRetry(c, t.Context(), getRequest())
				if err == nil {
					t.Fatal("no error")
				}
				if s := err.Error(); strings.Contains(s, fakeToken[:4]) || strings.Contains(s, fakeToken[4:]) {
					t.Errorf("the error holds a part of the token: %s", s)
				}
			})
		}
	}
}

func getRequest() gungnir.TrackerRequest {
	return gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: "K-1"}
}

func TestRedactFindsATokenBehindCharactersNotSeen(t *testing.T) {
	t.Parallel()
	for _, mark := range []string{"\u115f", "\u1160", "\u3164", "\uffa0", "\u2800", "\U000e0002"} {
		if got := redact("a "+fakeToken[:4]+mark+fakeToken[4:]+" b", fakeToken); got != "a [REDACTED] b" {
			t.Errorf("%+q: %q", mark, got)
		}
	}
}

func TestARefusedAnswerSaysWhatTheAdaptersAuthorCanActOn(t *testing.T) {
	t.Parallel()
	const ok = `{"version":1,"op":"get","item":{"ref":"r","key":"K-1","title":"t","body":"","state":"open"}}`
	for name, tc := range map[string]struct{ answer, want string }{
		"a name twice":          {`{"version":1,"op":"get","op":"get"}`, "a name appears twice in one object"},
		"a name twice, deeper":  {strings.Replace(ok, `"ref":"r"`, `"ref":"r","ref":"r"`, 1), "a name appears twice in one object"},
		"text after the value":  {ok + ` {}`, "there is text after the JSON value"},
		"no JSON after a value": {ok + ` nonsense`, "there is text after the JSON value"},
		// The schema quotes a value that breaks a pattern.
		"a value": {`{"version":1,"op":"get","not_sent":"a\n` + fakeToken[:4] + `\u200e` + fakeToken[4:] + `"}`, "[REDACTED]"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, _ := opAdapter(t, describeBoth, tc.answer)
			_, err := doRetry(c, t.Context(), getRequest())
			if err == nil {
				t.Fatal("no error")
			}
			s := err.Error()
			if !strings.Contains(s, tc.want) || strings.Contains(s, fakeToken[4:]) {
				t.Errorf("error %q, want %q in it", s, tc.want)
			}
		})
	}
}

func TestABrailleBlankInATitleKeepsTheWordsApart(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"\u281e\u2800\u2801": "\u281e \u2801", "\u2800a\u2800": "a", "\u2800\u2800": ""} {
		if got := Title(in); got != want {
			t.Errorf("Title(%+q) = %+q, want %+q", in, got, want)
		}
	}
}
