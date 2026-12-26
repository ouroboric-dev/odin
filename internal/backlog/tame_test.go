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
		"\u0600\u0661 \u06dd\u0662": "\u0600\u0661 \u06dd\u0662", // signs that are seen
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
