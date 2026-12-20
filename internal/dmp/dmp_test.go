package dmp

import (
	"testing"
	"unicode/utf16"
)

func u(s string) []uint16 { return utf16.Encode([]rune(s)) }

func TestURIEscapes(t *testing.T) {
	enc, err := encodeURI(u("a b#c%d😀é"))
	if err != nil || enc != "a%20b#c%25d%F0%9F%98%80%C3%A9" {
		t.Fatalf("encodeURI = %q, %v", enc, err)
	}
	if _, err := encodeURI([]uint16{'a', 0xD800}); err == nil {
		t.Fatal("a lone surrogate must not encode")
	}
	dec, err := decodeURI(u("%23%41%f0%9f%98%80%2F"))
	if err != nil || string(utf16.Decode(dec)) != "%23A😀%2F" {
		t.Fatalf("decodeURI = %q, %v", string(utf16.Decode(dec)), err)
	}
	for _, bad := range []string{"%", "%G0", "%C3", "%ED%A0%80", "%80"} {
		if _, err := decodeURI(u(bad)); err == nil {
			t.Errorf("decodeURI(%q) should fail", bad)
		}
	}
}

func TestPatchRoundTrip(t *testing.T) {
	d := New()
	a := u("The quick brown fox jumps over the lazy dog, again and again and again.")
	b := u("The quick red fox jumped over the lazy dog, again and again!")
	text, err := d.PatchToText(d.PatchMake(a, b))
	if err != nil {
		t.Fatal(err)
	}
	patches, err := d.PatchFromText(text)
	if err != nil {
		t.Fatal(err)
	}
	out, ok := d.PatchApply(patches, a)
	for _, x := range ok {
		if !x {
			t.Fatal("a hunk did not apply")
		}
	}
	if string(utf16.Decode(out)) != string(utf16.Decode(b)) {
		t.Fatalf("got %q", string(utf16.Decode(out)))
	}
	if _, err := d.PatchFromText(u("@@ -1,2 +1,2 @@\n*x\n")); err == nil {
		t.Fatal("expected an invalid patch mode error")
	}
	if _, err := d.PatchFromText(u("not a header")); err == nil {
		t.Fatal("expected an invalid header error")
	}
}
