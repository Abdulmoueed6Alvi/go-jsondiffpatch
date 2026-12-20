package jsondiffpatch

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func js(t *testing.T, v any) string {
	t.Helper()
	b, err := Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// roundtrip checks patch, unpatch and reverse for left and right given as JSON
// text, and returns the delta as JSON text.
func roundtrip(t *testing.T, dp *DiffPatcher, left, right string) string {
	t.Helper()
	delta := dp.Diff(parse(t, left), parse(t, right))
	got, err := dp.Patch(parse(t, left), delta)
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if sortedJSON(got) != sortedJSON(parse(t, right)) {
		t.Fatalf("patch gave %s, want %s", js(t, got), right)
	}
	back, err := dp.Unpatch(parse(t, right), delta)
	if err != nil {
		t.Fatalf("unpatch: %v", err)
	}
	if sortedJSON(back) != sortedJSON(parse(t, left)) {
		t.Fatalf("unpatch gave %s, want %s", js(t, back), left)
	}
	rev, err := dp.Reverse(delta)
	if err != nil {
		t.Fatal(err)
	}
	rev2, err := dp.Reverse(rev)
	if err != nil {
		t.Fatal(err)
	}
	if js(t, rev2) != js(t, delta) {
		t.Fatalf("reverse(reverse(delta)) = %s, want %s", js(t, rev2), js(t, delta))
	}
	return js(t, delta)
}

func TestDeltaFormat(t *testing.T) {
	dp := New(Options{})
	cases := []struct{ left, right, want string }{
		{`{"a":[1,{"b":2}]}`, `{"a":[1,{"b":2}]}`, `null`},
		{`{}`, `{"a":1}`, `{"a":[1]}`},
		{`{"a":1}`, `{"a":2}`, `{"a":[1,2]}`},
		{`{"a":1}`, `{}`, `{"a":[1,0,0]}`},
		{`{"a":{"b":{"c":1,"d":[1,2]}}}`, `{"a":{"b":{"c":2,"d":[1,2,3]}}}`, `{"a":{"b":{"c":[1,2],"d":{"2":[3],"_t":"a"}}}}`},
		{`[1,2,3]`, `[1,2,3,4]`, `{"3":[4],"_t":"a"}`},
		{`[1,2,3]`, `[1,3]`, `{"_t":"a","_1":[2,0,0]}`},
		{`[1,2,3]`, `[3,1,2]`, `{"_t":"a","_2":["",0,3]}`},
		{`{"10":1,"2":2,"b":3,"a":4}`, `{"10":0,"2":0,"b":0,"a":0,"1":9}`, `{"1":[9],"2":[2,0],"10":[1,0],"b":[3,0],"a":[4,0]}`},
	}
	for _, c := range cases {
		if got := roundtrip(t, dp, c.left, c.right); got != c.want {
			t.Errorf("diff(%s, %s) = %s, want %s", c.left, c.right, got, c.want)
		}
	}
}

func TestTypesAreNotMixedUp(t *testing.T) {
	cases := []struct {
		left, right any
		want        string
	}{
		{true, 1, `[true,1]`},
		{0, false, `[0,false]`},
		{nil, map[string]any{}, `[null,{}]`},
		{[]any{}, map[string]any{}, `[[],{}]`},
		{"1", 1, `["1",1]`},
		{1, 1.0, `null`},
		{int64(3), float64(3), `null`},
	}
	for _, c := range cases {
		if got := js(t, Diff(c.left, c.right)); got != c.want {
			t.Errorf("Diff(%#v, %#v) = %s, want %s", c.left, c.right, got, c.want)
		}
	}
}

func TestGoMapsAndSlices(t *testing.T) {
	left := map[string]any{"name": "Ada", "langs": []string{"en", "fr"}, "age": 36}
	right := map[string]any{"name": "Ada Lovelace", "langs": []string{"en", "fr", "it"}, "age": 36}
	delta := Diff(left, right)
	if got := js(t, delta); got != `{"langs":{"2":["it"],"_t":"a"},"name":["Ada","Ada Lovelace"]}` {
		t.Fatalf("delta = %s", got)
	}
	patched, err := Patch(Clone(left), delta)
	if err != nil {
		t.Fatal(err)
	}
	if js(t, patched) != js(t, right) {
		t.Fatalf("patched = %s", js(t, patched))
	}
	// A delta read back with encoding/json works too.
	var decoded any
	text, _ := json.Marshal(delta)
	if err := json.Unmarshal(text, &decoded); err != nil {
		t.Fatal(err)
	}
	back, err := Unpatch(patched, decoded)
	if err != nil {
		t.Fatal(err)
	}
	if js(t, back) != js(t, left) {
		t.Fatalf("unpatched = %s", js(t, back))
	}
}

func TestObjectHashAndMoves(t *testing.T) {
	dp := New(Options{ObjectHash: func(item any, _ int) any {
		if o, ok := item.(*Object); ok {
			v, _ := o.Get("id")
			return v
		}
		return nil
	}})
	got := roundtrip(t, dp, `[{"id":1,"v":1},{"id":2,"v":2},{"id":3}]`, `[{"id":3},{"id":1,"v":9}]`)
	want := `{"1":{"v":[1,9]},"_t":"a","_1":[{"id":2,"v":2},0,0],"_2":["",0,3]}` // as jsondiffpatch gives
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	noMoves := New(Options{NoMoveDetection: true})
	if got := roundtrip(t, noMoves, `[1,2,3]`, `[3,1,2]`); got != `{"0":[3],"_t":"a","_2":[3,0,0]}` {
		t.Fatalf("without moves: %s", got)
	}
	withValue := New(Options{IncludeValueOnMove: true})
	if got := roundtrip(t, withValue, `[1,2,3]`, `[3,1,2]`); got != `{"_t":"a","_2":[3,0,3]}` {
		t.Fatalf("with value: %s", got)
	}
}

func TestPropertyFilterAndContext(t *testing.T) {
	var seen []string
	dp := New(Options{PropertyFilter: func(name string, ctx *Context) bool {
		if ctx.Parent != nil {
			seen = append(seen, ctx.ChildName.(string)+"."+name)
		}
		return name != "secret"
	}})
	delta := dp.Diff(parse(t, `{"a":{"secret":1,"x":1}}`), parse(t, `{"a":{"secret":2,"x":2}}`))
	if got := js(t, delta); got != `{"a":{"x":[1,2]}}` {
		t.Fatalf("delta = %s", got)
	}
	if strings.Join(seen, ",") != "a.secret,a.x,a.secret,a.x" {
		t.Fatalf("seen = %v", seen)
	}
}

func TestOmitRemovedValuesAndClone(t *testing.T) {
	dp := New(Options{OmitRemovedValues: true})
	if got := js(t, dp.Diff(parse(t, `{"a":"long old value","b":[1,2]}`), parse(t, `{"b":[1]}`))); got != `{"a":[0,0,0],"b":{"_t":"a","_1":[0,0,0]}}` {
		t.Fatalf("delta = %s", got)
	}
	src := map[string]any{"a": []any{1.0}}
	cloning := New(Options{CloneDiffValues: true})
	delta := cloning.Diff(map[string]any{}, src)
	src["a"].([]any)[0] = 2.0
	if got := js(t, delta); got != `{"a":[[1]]}` {
		t.Fatalf("delta changed with its input: %s", got)
	}
}

func TestTextDiff(t *testing.T) {
	dp := New(Options{TextDiff: true})
	left := `"` + longText + `"`
	right := `"` + strings.Replace(longText, "lazy", "sleepy", 1) + `"`
	got := roundtrip(t, dp, left, right)
	want := `["@@ -32,11 +32,13 @@\n the \n-laz\n+sleep\n y do\n",0,2]` // as jsondiffpatch gives
	if got != want {
		t.Fatalf("text diff = %s, want %s", got, want)
	}
	if _, err := JSONPatch(dp.Diff(parse(t, left), parse(t, right))); !errors.Is(err, ErrTextDiffInJSONPatch) {
		t.Fatalf("JSONPatch error = %v", err)
	}
	short := New(Options{TextDiff: true, TextDiffMinLength: 100})
	if got := js(t, short.Diff(longText[:90]+"a", longText[:90]+"b")); !strings.HasPrefix(got, `["The quick`) {
		t.Fatalf("short text should be replaced whole: %s", got)
	}
	if _, err := dp.Patch("something else entirely, not the text that the patch was made for", dp.Diff(longText, strings.ToUpper(longText))); err == nil {
		t.Fatal("expected a failed text patch")
	}
}

func TestJSONPatchFormatter(t *testing.T) {
	delta := Diff(parse(t, `{"a":1,"tags":["x"],"s/l":{"~":1},"list":[1,2,3,4]}`), parse(t, `{"a":2,"tags":["x","y"],"s/l":{"~":2},"list":[4,1,2]}`))
	ops, err := JSONPatch(delta)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"op":"replace","path":"/a","value":2},{"op":"add","path":"/tags/1","value":"y"},{"op":"replace","path":"/s~1l/~0","value":2},{"op":"remove","path":"/list/2"},{"op":"move","from":"/list/2","path":"/list/0"}]`
	if got := js(t, ops); got != want {
		t.Fatalf("ops = %s\nwant %s", got, want)
	}
	text, _ := json.Marshal(ops)
	if string(text) != want {
		t.Fatalf("encoding/json gives %s", text)
	}
}

func TestDates(t *testing.T) {
	a := time.Date(2024, 5, 1, 10, 30, 0, 0, time.UTC)
	b := a.Add(time.Hour)
	if d := Diff(map[string]any{"at": a}, map[string]any{"at": a.In(time.FixedZone("x", 3600))}); d != nil {
		t.Fatalf("same instant should have no delta: %s", js(t, d))
	}
	if got := js(t, Diff(map[string]any{"at": a}, map[string]any{"at": b})); got != `{"at":["2024-05-01T10:30:00.000Z","2024-05-01T11:30:00.000Z"]}` {
		t.Fatalf("delta = %s", got)
	}
}

func TestPatchErrors(t *testing.T) {
	var pe *PatchError
	if _, err := Patch(parse(t, `{"a":1}`), parse(t, `{"_t":"a","0":[1]}`)); !errors.As(err, &pe) {
		t.Fatalf("array delta on an object: %v", err)
	}
	if _, err := Patch(parse(t, `[1]`), parse(t, `{"_t":"a","_0":[1,2]}`)); err == nil {
		t.Fatal("expected an error for a change at an original index")
	}
	if _, err := Reverse([]any{1, 2, 3, 4}); err == nil {
		t.Fatal("expected an error for an invalid delta")
	}
	if _, err := Patch(parse(t, `{"a":1}`), parse(t, `{"_t":"x"}`)); err == nil {
		t.Fatal("expected an error for an unknown delta type")
	}
}

func TestMarshalLikeJavaScript(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{1e21, `1e+21`},
		{0.000001, `0.000001`},
		{1e-7, `1e-7`},
		{-0.0, `0`},
		{123456789012345680000.0, `123456789012345680000`},
		{"<\u2028>\x01", `"<` + "\u2028" + `>\u0001"`},
		{map[string]any{"b": 1, "10": 2, "2": 3, "a": 4}, `{"2":3,"10":2,"a":4,"b":1}`},
		{NewObject("b", 1, "10", 2, "a", 3), `{"10":2,"b":1,"a":3}`},
		{[]string{"x"}, `["x"]`},
	}
	for _, c := range cases {
		if got := js(t, c.in); got != c.want {
			t.Errorf("Marshal(%#v) = %s, want %s", c.in, got, c.want)
		}
	}
	var o Object
	if err := json.Unmarshal([]byte(`{"z":1,"a":[{"y":2,"b":3}]}`), &o); err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(&o); string(got) != `{"z":1,"a":[{"y":2,"b":3}]}` {
		t.Fatalf("round trip lost the order: %s", got)
	}
}

func TestObjectAPI(t *testing.T) {
	o := NewObject("a", 1, "b", 2)
	o.Set("1", 0)
	o.Delete("a")
	if strings.Join(o.Keys(), ",") != "1,b" || o.Len() != 2 {
		t.Fatalf("keys = %v", o.Keys())
	}
	if v, ok := o.Get("b"); !ok || v != 2 {
		t.Fatalf("get = %v %v", v, ok)
	}
	if !reflect.DeepEqual(o.Map(), map[string]any{"1": 0, "b": 2}) {
		t.Fatalf("map = %v", o.Map())
	}
}

func TestRoundtripProperty(t *testing.T) {
	for _, s := range makeScenarios(400, 42) {
		if s.opt("exclude") != nil {
			continue
		}
		dp := makePatcher(s)
		delta := dp.Diff(s.left, s.right)
		got, err := dp.Patch(Clone(s.left), Clone(delta))
		if err != nil {
			t.Fatal(err)
		}
		if truthy(s.opt("omit_removed_values")) {
			continue
		}
		if sortedJSON(got) != sortedJSON(s.right) {
			t.Fatalf("patch(left, diff) = %s, want %s", js(t, got), js(t, s.right))
		}
		back, err := dp.Unpatch(Clone(s.right), Clone(delta))
		if err != nil {
			t.Fatal(err)
		}
		if sortedJSON(back) != sortedJSON(s.left) {
			t.Fatalf("unpatch = %s, want %s", js(t, back), js(t, s.left))
		}
	}
}

func TestConcurrentUse(t *testing.T) {
	dp := New(Options{TextDiff: true})
	scenarios := makeScenarios(64, 7)
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, s := range scenarios {
				if _, err := dp.Patch(Clone(s.left), dp.Diff(s.left, s.right)); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
