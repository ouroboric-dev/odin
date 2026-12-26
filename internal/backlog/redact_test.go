package backlog

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode"

	"github.com/ouroboric-dev/gungnir"
)

// bared is s without what redact drops in its bare copy.
func bared(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, s)
}

// eachText calls f for every text of v, through its structs, pointers and lists, and makes what is missing.
func eachText(v reflect.Value, path string, f func(string, reflect.Value)) {
	switch v.Kind() {
	case reflect.String:
		f(path, v)
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		eachText(v.Elem(), path, f)
	case reflect.Struct:
		for i := range v.NumField() {
			eachText(v.Field(i), path+"."+v.Type().Field(i).Name, f)
		}
	case reflect.Slice:
		if v.Len() == 0 {
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		}
		for i := range v.Len() {
			eachText(v.Index(i), fmt.Sprintf("%s[%d]", path, i), f)
		}
	default:
		panic("an item holds a " + v.Kind().String() + " at " + path + ": say here how it is filled")
	}
}

// A field that the protocol gains is filled here too, so it cannot be forgotten.
func TestEveryTextOfAnItemIsRedacted(t *testing.T) {
	t.Parallel()
	for name, mark := range map[string]string{"as written": "", "split by a format character": "\u200e", "split by a mark": "\u0301"} {
		for _, op := range []gungnir.TrackerOp{gungnir.TrackerOpGet, gungnir.TrackerOpList} {
			t.Run(name+", "+string(op), func(t *testing.T) {
				t.Parallel()
				var item gungnir.TrackerWireItem
				texts := 0
				eachText(reflect.ValueOf(&item).Elem(), "item", func(path string, v reflect.Value) {
					texts++
					v.SetString("a " + fakeToken[:4] + mark + fakeToken[4:])
					if path == "item.Approved.At" {
						v.SetString("2026-12-22T10:30:00Z") // the protocol takes only a time here
					}
				})
				raw, err := json.Marshal(item)
				if err != nil {
					t.Fatal(err)
				}
				answer := `{"version":1,"op":"get","item":` + string(raw) + `}`
				if op == gungnir.TrackerOpList {
					answer = `{"version":1,"op":"list","items":[` + string(raw) + `]}`
				}
				c, _ := opAdapter(t, describeOne, answer)
				ans, err := doRetry(c, context.Background(), gungnir.TrackerRequest{Op: op, Key: "K-1"})
				if err != nil {
					t.Fatal(err)
				}
				got := ans.Item
				if op == gungnir.TrackerOpList {
					got = &ans.Items[0]
				}
				checked := 0
				eachText(reflect.ValueOf(got).Elem(), "item", func(path string, v reflect.Value) {
					checked++
					if strings.Contains(bared(v.String()), fakeToken) {
						t.Errorf("%s holds the token: %q", path, v.String())
					}
				})
				if texts < 10 || checked != texts {
					t.Errorf("%d texts filled, %d read", texts, checked)
				}
			})
		}
	}
}

func TestRedactFindsATokenBehindMarksAndKeepsTheRest(t *testing.T) {
	t.Parallel()
	split := func(mark string) string { return fakeToken[:4] + mark + fakeToken[4:] }
	for name, mark := range map[string]string{
		"a combining accent": "\u0301", "a variation selector": "\ufe0f", "a zero width non-joiner": "\u200c",
		"a vowel separator": "\u180e", "a tag": "\U000e0041", "several": "\u0301\u200b\u0650",
	} {
		if got := redact("a "+split(mark)+" b", fakeToken); got != "a [REDACTED] b" {
			t.Errorf("%s: %q", name, got)
		}
	}
	// Marks that are part of a letter, and the joiner of an emoji, are ordinary text.
	const hindi, arabic, more = "हिन्दी", "العَرَبِيَّة", "cafe\u0301 👩\u200d💻"
	for _, s := range []string{hindi, arabic, more, ""} {
		if got := redact(s, fakeToken); got != s {
			t.Errorf("a text with no token changed: %q to %q", s, got)
		}
	}
	in := hindi + " " + split("\u0301") + " " + arabic + " " + fakeToken + " " + split("\u200e") + " " + more
	want := hindi + " [REDACTED] " + arabic + " [REDACTED] [REDACTED] " + more
	if got := redact(in, fakeToken); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := redact("\xff "+split("\u0301")+" \xfe", fakeToken); got != "\xff [REDACTED] \xfe" {
		t.Errorf("bytes that are no UTF-8: %q", got)
	}
}
