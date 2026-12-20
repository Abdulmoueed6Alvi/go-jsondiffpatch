package jsondiffpatch

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The cross-language tests run jsondiffpatch itself (testdata/js, Node). Without
// Node or `npm ci` there they are skipped, unless JSONDIFFPATCH_REQUIRE_JS=1.

func nodeAvailable(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err == nil {
		_, err = os.Stat(filepath.Join("testdata", "js", "node_modules", "jsondiffpatch"))
	}
	if err != nil {
		if os.Getenv("JSONDIFFPATCH_REQUIRE_JS") == "1" {
			t.Fatalf("node and testdata/js/node_modules are required: %v", err)
		}
		t.Skip("node or jsondiffpatch not installed in testdata/js (run npm ci there)")
	}
	return node
}

type scenario struct {
	left, right  any
	options      *Object
	foreignDelta any
}

func (s scenario) opt(name string) any {
	if s.options == nil {
		return nil
	}
	v, _ := s.options.Get(name)
	return v
}

// runJS runs scenarios in JavaScript. jsondiffpatch caches its text-diff
// engine once any instance uses it, so scenarios with text diffs run apart.
func runJS(t *testing.T, scenarios []scenario) []*Object {
	t.Helper()
	node := nodeAvailable(t)
	results := make([]*Object, len(scenarios))
	for _, withText := range []bool{false, true} {
		var idx []int
		var list []any
		for i, s := range scenarios {
			if truthy(s.opt("text_diff")) == withText {
				o := NewObject("left", s.left, "right", s.right)
				if s.options != nil {
					o.Set("options", s.options)
				}
				if s.foreignDelta != nil {
					o.Set("foreign_delta", s.foreignDelta)
				}
				idx = append(idx, i)
				list = append(list, o)
			}
		}
		if len(list) == 0 {
			continue
		}
		input, err := Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(node, "compat.mjs")
		cmd.Dir = filepath.Join("testdata", "js")
		cmd.Stdin = bytes.NewReader(input)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("node: %v\n%s", err, stderr.String())
		}
		parsed, err := ParseJSON(out)
		if err != nil {
			t.Fatalf("node output: %v", err)
		}
		for k, r := range parsed.([]any) {
			results[idx[k]] = r.(*Object)
		}
	}
	return results
}

func makePatcher(s scenario) *DiffPatcher {
	var o Options
	if key, ok := s.opt("object_hash_key").(string); ok {
		o.ObjectHash = func(item any, _ int) any {
			obj, ok := item.(*Object)
			if !ok {
				return nil
			}
			v, _ := obj.Get(key)
			return v
		}
	}
	if truthy(s.opt("object_hash_index")) {
		o.ObjectHash = func(_ any, index int) any { return "$$index:" + strconv.Itoa(index) }
	}
	if b, ok := s.opt("match_by_position").(bool); ok {
		o.MatchByPosition = &b
	}
	if b, ok := s.opt("detect_move").(bool); ok {
		o.NoMoveDetection = !b
	}
	o.IncludeValueOnMove = truthy(s.opt("include_value_on_move"))
	o.TextDiff = truthy(s.opt("text_diff"))
	if n, ok := number(s.opt("text_diff_min_length")); ok {
		o.TextDiffMinLength = int(n)
	}
	if names, ok := s.opt("exclude").([]any); ok {
		o.PropertyFilter = func(name string, _ *Context) bool {
			for _, n := range names {
				if n == name {
					return false
				}
			}
			return true
		}
	}
	o.OmitRemovedValues = truthy(s.opt("omit_removed_values"))
	return New(o)
}

func mustJSON(v any) string {
	b, err := Marshal(v)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

// goResults computes what compat.mjs computes, as JSON text per field.
func goResults(s scenario) map[string]string {
	dp := makePatcher(s)
	res := map[string]string{}
	delta := dp.Diff(Clone(s.left), Clone(s.right))
	res["delta"] = mustJSON(delta)
	if delta != nil {
		if !truthy(s.opt("omit_removed_values")) {
			rev, err := dp.Reverse(Clone(delta))
			if err != nil {
				return map[string]string{"error": err.Error()}
			}
			res["reverse"] = mustJSON(rev)
			un, err := dp.Unpatch(Clone(s.right), Clone(delta))
			if err != nil {
				return map[string]string{"error": err.Error(), "delta": res["delta"]}
			}
			res["unpatched"] = mustJSON(un)
		}
		p, err := dp.Patch(Clone(s.left), Clone(delta))
		if err != nil {
			return map[string]string{"error": err.Error(), "delta": res["delta"]}
		}
		res["patched"] = mustJSON(p)
		ops, err := JSONPatch(Clone(delta))
		if err != nil {
			res["jsonpatch_error"] = "true"
		} else {
			res["jsonpatch"] = mustJSON(ops)
		}
	}
	return res
}

// sortedJSON writes a value with every object's keys sorted.
func sortedJSON(v any) string {
	var plain func(any) any
	plain = func(v any) any {
		switch x := v.(type) {
		case *Object:
			m := map[string]any{}
			for k, item := range x.values {
				m[k] = plain(item)
			}
			return m
		case []any:
			out := make([]any, len(x))
			for i, item := range x {
				out[i] = plain(item)
			}
			return out
		}
		return v
	}
	return mustJSON(plain(v))
}

func jsResults(o *Object) map[string]string {
	res := map[string]string{}
	for _, k := range o.Keys() {
		v, _ := o.Get(k)
		if k == "delta_json" {
			continue
		}
		res[k] = mustJSON(v)
	}
	return res
}

var compareKeys = []string{"delta", "reverse", "patched", "unpatched", "jsonpatch", "jsonpatch_error"}

func check(t *testing.T, scenarios []scenario) {
	t.Helper()
	js := runJS(t, scenarios)
	var mismatches []string
	fixed := 0
	for i, s := range scenarios {
		g := goResults(s)
		j := jsResults(js[i])
		leftJSON := mustJSON(s.left)
		leftSorted := sortedJSON(s.left)
		unpatchedOK := func(r map[string]string) bool {
			v, err := ParseJSON([]byte(r["unpatched"]))
			return err == nil && sortedJSON(v) == leftSorted
		}
		report := func(what, mine, theirs string) {
			mismatches = append(mismatches, fmt.Sprintf("scenario %d (%s)\nleft:  %s\nright: %s\noptions: %s\ngo: %s\njs: %s",
				i, what, leftJSON, mustJSON(s.right), mustJSON(s.options), mine, theirs))
		}
		_, jsErr := j["error"]
		_, goErr := g["error"]
		if jsErr && !goErr && unpatchedOK(g) {
			// jsondiffpatch failed to unpatch (wrong reversed index); this port did not.
			if g["delta"] != j["delta"] {
				report("delta", g["delta"], j["delta"])
			}
			fixed++
			continue
		}
		if jsErr && goErr && g["delta"] == j["delta"] && g["delta"] != "" {
			// Same delta, and both refuse to apply it (diff-match-patch can fail
			// on repeated text): the same behaviour.
			continue
		}
		if jsErr || goErr {
			report("error", g["error"], j["error"])
			continue
		}
		// The JSON text must be identical, key order included.
		if d, _ := js[i].Get("delta_json"); d != nil && d.(string) != g["delta"] {
			report("delta text", g["delta"], d.(string))
			continue
		}
		for _, k := range compareKeys {
			if g[k] == j[k] {
				continue
			}
			if (k == "reverse" || k == "unpatched") && !unpatchedOK(j) && unpatchedOK(g) {
				// jsondiffpatch reversed this array delta wrongly; this port fixes it.
				fixed++
				break
			}
			report(k, g[k], j[k])
			break
		}
	}
	if len(mismatches) > 0 {
		n := min(3, len(mismatches))
		t.Fatalf("%d of %d scenarios differ from jsondiffpatch:\n\n%s", len(mismatches), len(scenarios), strings.Join(mismatches[:n], "\n\n"))
	}
	if limit := max(2, len(scenarios)/10); fixed > limit {
		t.Fatalf("%d scenarios hit the jsondiffpatch reverse bug (more than %d)", fixed, limit)
	}
}

// ---------------------------------------------------------------- random data

var words = []string{"alpha", "beta", "gamma", "δέλτα", "東京", "café", "naïve", "x", "", "a/b", "c~d", "10", "2", "_t", "id", "😀 smile", "𝒳"}

// keys: jsondiffpatch cannot patch objects with a "_t" key (it marks array
// deltas), so that key is left out here.
var keys = func() []string {
	var out []string
	for _, w := range words {
		if w != "_t" {
			out = append(out, w)
		}
	}
	return append(out, "k1", "k2", "k3", "nested")
}()

const longText = "The quick brown fox jumps over the lazy dog. Pack my box with five dozen liquor jugs. " +
	"How vexingly quick daft zebras jump! Sphinx of black quartz, judge my vow. Ünïcödé 😀 ok. "

type gen struct {
	r      *rand.Rand
	nextID int
}

func (g *gen) scalar() any {
	r := g.r.Float64()
	switch {
	case r < 0.2:
		return float64(g.r.Intn(56) - 5)
	case r < 0.3:
		f, _ := strconv.ParseFloat(strconv.FormatFloat(g.r.Float64()*20-10, 'f', 3, 64), 64)
		return f
	case r < 0.4:
		return g.r.Intn(2) == 0
	case r < 0.45:
		return nil
	case r < 0.55:
		u := toUTF16(longText)
		return fromUTF16(u[:40+g.r.Intn(len(u)-40)])
	}
	return words[g.r.Intn(len(words))]
}

func (g *gen) value(depth int) any {
	r := g.r.Float64()
	if depth > 3 || r < 0.5 {
		return g.scalar()
	}
	if r < 0.75 {
		n := g.r.Intn(8)
		out := make([]any, n)
		for i := range out {
			out[i] = g.value(depth + 1)
		}
		return out
	}
	if r < 0.85 {
		n := g.r.Intn(7)
		out := make([]any, n)
		for i := range out {
			g.nextID++
			out[i] = NewObject("id", float64(g.nextID), "name", words[g.r.Intn(len(words))], "v", g.scalar())
		}
		return out
	}
	o := NewObject()
	for i, n := 0, g.r.Intn(7); i < n; i++ {
		o.Set(keys[g.r.Intn(len(keys))], g.value(depth+1))
	}
	return o
}

func (g *gen) mutate(v any, depth int) any {
	switch x := v.(type) {
	case *Object:
		out := NewObject()
		for _, k := range x.keys {
			item := x.values[k]
			r := g.r.Float64()
			switch {
			case r < 0.15:
			case r < 0.5:
				out.Set(k, g.mutate(item, depth+1))
			default:
				out.Set(k, item)
			}
		}
		if g.r.Float64() < 0.4 {
			names := append(append([]string(nil), keys...), "new1", "new2")
			out.Set(names[g.r.Intn(len(names))], g.value(depth+1))
		}
		return out
	case []any:
		items := make([]any, len(x))
		for i, item := range x {
			if g.r.Float64() < 0.3 {
				items[i] = g.mutate(item, depth+1)
			} else {
				items[i] = item
			}
		}
		for n := g.r.Intn(4); n > 0; n-- {
			op := g.r.Float64()
			switch {
			case op < 0.3 && len(items) > 0:
				i := g.r.Intn(len(items))
				items = append(items[:i:i], items[i+1:]...)
			case op < 0.6:
				i := g.r.Intn(len(items) + 1)
				items = append(items[:i:i], append([]any{g.value(depth + 1)}, items[i:]...)...)
			case len(items) > 0:
				i := g.r.Intn(len(items))
				item := items[i]
				items = append(items[:i:i], items[i+1:]...)
				j := g.r.Intn(len(items) + 1)
				items = append(items[:j:j], append([]any{item}, items[j:]...)...)
			}
		}
		return items
	case string:
		u := toUTF16(x)
		if len(u) > 30 && g.r.Float64() < 0.7 {
			cut := g.r.Intn(len(u))
			end := min(len(u), cut+5)
			ins := []string{" brave new ", "", "!", " lazy ", "ä😀"}[g.r.Intn(5)]
			return fromUTF16(append(append(append([]uint16(nil), u[:cut]...), toUTF16(ins)...), u[end:]...))
		}
	}
	if g.r.Float64() < 0.6 {
		return g.scalar()
	}
	return v
}

func optionSets() []*Object {
	return []*Object{
		nil,
		NewObject("object_hash_key", "id"),
		NewObject("object_hash_key", "id", "include_value_on_move", true),
		NewObject("detect_move", false),
		NewObject("object_hash_key", "id", "detect_move", false),
		NewObject("match_by_position", true),
		NewObject("match_by_position", false),
		NewObject("object_hash_index", true),
		NewObject("exclude", []any{"k2", "_t"}),
		NewObject("omit_removed_values", true, "object_hash_key", "id"),
		NewObject("text_diff", true),
		NewObject("text_diff", true, "text_diff_min_length", float64(20), "object_hash_key", "id"),
	}
}

func makeScenarios(count int, seed int64) []scenario {
	g := &gen{r: rand.New(rand.NewSource(seed))}
	sets := optionSets()
	out := make([]scenario, count)
	for i := range out {
		g.nextID = 0
		left := g.value(0)
		if g.r.Float64() < 0.7 {
			left = NewObject("root", left, "list", g.value(2), "objs", g.value(3))
		}
		right := g.mutate(Clone(left), 0)
		out[i] = scenario{left: left, right: right, options: sets[i%len(sets)]}
	}
	return out
}

func randomCount() int {
	if n, err := strconv.Atoi(os.Getenv("JSONDIFFPATCH_CASES")); err == nil && n > 0 {
		return n
	}
	return 360
}

func randomSeeds() []int64 {
	text := os.Getenv("JSONDIFFPATCH_SEEDS")
	if text == "" {
		return []int64{1, 2, 3}
	}
	var seeds []int64
	// A comma-separated list of seeds or ranges: "1,2,3" or "1-50".
	for _, s := range strings.Split(text, ",") {
		s = strings.TrimSpace(s)
		first, last, isRange := strings.Cut(s, "-")
		a, err := strconv.ParseInt(first, 10, 64)
		if err != nil {
			continue
		}
		b := a
		if isRange {
			if b, err = strconv.ParseInt(last, 10, 64); err != nil {
				continue
			}
		}
		for n := a; n <= b; n++ {
			seeds = append(seeds, n)
		}
	}
	return seeds
}

func parse(t *testing.T, text string) any {
	t.Helper()
	v, err := ParseJSON([]byte(text))
	if err != nil {
		t.Fatalf("parse %s: %v", text, err)
	}
	return v
}

func handpicked(t *testing.T) []scenario {
	long := strings.Repeat(longText, 3)
	pairs := []struct{ left, right, options string }{
		{`[1,2,3,4,5]`, `[5,1,2,3,4]`, ``},
		{`[1,2,3,4,5,6,7]`, `[7,3,1,6,2,5,4]`, ``},
		{`["a","b","c","d"]`, `["d","c","b","a"]`, ``},
		{`[1,2,3]`, `[1,2,3,4,5]`, ``},
		{`[1,2,3,4,5]`, `[1,5]`, ``},
		{`[{"id":1,"v":1},{"id":2,"v":2},{"id":3}]`, `[{"id":3},{"id":1,"v":9}]`, `{"object_hash_key":"id"}`},
		{`[{"a":1},{"b":2}]`, `[{"a":2},{"b":2},{"c":3}]`, ``},
		{`[null,{"a":1}]`, `[{"b":1},{"a":1}]`, ``},
		{`{"a/b":1,"c~d":[1,2]}`, `{"a/b":2,"c~d":[2,1]}`, ``},
		{`{"10":1,"2":2,"b":3,"a":4}`, `{"10":0,"2":0,"b":0,"a":0,"1":9}`, ``},
		{`1`, `"1"`, ``},
		{`true`, `1`, ``},
		{`[]`, `{}`, ``},
		{`null`, `{"a":null}`, ``},
		{`{"x":[1,[2,[3,4]]]}`, `{"x":[1,[2,[4,3,5]]]}`, ``},
		{`0.1`, `1e21`, ``},
		{`{"n":1e-7}`, `{"n":123456789012345680000}`, ``},
		{quote(longText), quote(strings.Replace(longText, "lazy", "sleepy", 1)), `{"text_diff":true}`},
		{`{"t":` + quote(long) + `}`, `{"t":` + quote(strings.ReplaceAll(long, "box", "crate")) + `}`, `{"text_diff":true}`},
		{quote(long), quote(strings.ReplaceAll(long, "😀", "😁")), `{"text_diff":true}`},
		{quote(long), quote("%20 # ; / ? 100% & = + $ , " + long + "\n\nend\r\n"), `{"text_diff":true}`},
		{`"short"`, `"shorter"`, `{"text_diff":true}`},
	}
	out := make([]scenario, len(pairs))
	for i, p := range pairs {
		s := scenario{left: parse(t, p.left), right: parse(t, p.right)}
		if p.options != "" {
			s.options = parse(t, p.options).(*Object)
		}
		out[i] = s
	}
	return out
}

func quote(s string) string {
	b, _ := Marshal(s)
	return string(b)
}

func TestHandpickedMatchJavaScript(t *testing.T) { check(t, handpicked(t)) }

func TestRandomDocumentsMatchJavaScript(t *testing.T) {
	for _, seed := range randomSeeds() {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { check(t, makeScenarios(randomCount(), seed)) })
	}
}

func TestGoDeltasApplyInJavaScript(t *testing.T) {
	nodeAvailable(t)
	scenarios := makeScenarios(160, 9)
	for i := range scenarios {
		scenarios[i].foreignDelta = makePatcher(scenarios[i]).Diff(scenarios[i].left, scenarios[i].right)
	}
	js := runJS(t, scenarios)
	for i, s := range scenarios {
		if s.foreignDelta == nil || s.opt("exclude") != nil {
			continue // a filtered delta does not give the whole right side
		}
		patched, _ := js[i].Get("foreign_patched")
		// Key order may differ here (a key put back goes last), so compare sorted.
		if !truthy(s.opt("omit_removed_values")) && sortedJSON(patched) != sortedJSON(s.right) {
			t.Fatalf("scenario %d: jsondiffpatch applied our delta and got %s, want %s", i, mustJSON(patched), mustJSON(s.right))
		}
		if un, ok := js[i].Get("foreign_unpatched"); ok && sortedJSON(un) != sortedJSON(s.left) {
			t.Fatalf("scenario %d: jsondiffpatch unpatched our delta and got %s, want %s", i, mustJSON(un), mustJSON(s.left))
		}
	}
}

// ---------------------------------------------------------------- text diffs

var textPieces = []string{
	"The quick brown fox", " jumps over", " the lazy dog.", "\n", "\n\n", "Ünïcödé ", "😀", "𝒳𝒴", "東京は", " 100% sure", " #tag", " a/b?c=d&e", "\r\n",
	"Lorem ipsum dolor sit amet, consectetur adipiscing elit. ", "x", " ", "-- ", "'quoted' ", "\"q\" ", "\t",
}

func (g *gen) text(minUnits int) string {
	var b strings.Builder
	for len(toUTF16(b.String())) < minUnits {
		b.WriteString(textPieces[g.r.Intn(len(textPieces))])
	}
	return b.String()
}

// editText changes a few places of s (never splitting a surrogate pair:
// jsondiffpatch throws on text with a lone surrogate).
func (g *gen) editText(s string) string {
	u := toUTF16(s)
	whole := func(i int) int {
		if i > 0 && i < len(u) && u[i] >= 0xDC00 && u[i] <= 0xDFFF {
			return i + 1
		}
		return i
	}
	for n := 1 + g.r.Intn(4); n > 0; n-- {
		at := whole(g.r.Intn(len(u) + 1))
		switch g.r.Intn(3) {
		case 0:
			u = append(u[:at:at], append(toUTF16(textPieces[g.r.Intn(len(textPieces))]), u[at:]...)...)
		case 1:
			end := whole(min(len(u), at+1+g.r.Intn(20)))
			u = append(u[:at:at], u[end:]...)
		default:
			end := whole(min(len(u), at+g.r.Intn(10)))
			u = append(u[:at:at], append(toUTF16(strings.ToUpper(fromUTF16(u[at:end]))), u[end:]...)...)
		}
	}
	return fromUTF16(u)
}

// Text diffs: the same patch text as jsondiffpatch, and the same result when a
// patch is applied to text that has changed since (fuzzy matching).
func TestTextDiffsMatchJavaScript(t *testing.T) {
	for _, seed := range randomSeeds() {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { checkTextDiffs(t, seed) })
	}
}

func checkTextDiffs(t *testing.T, seed int64) {
	g := &gen{r: rand.New(rand.NewSource(seed + 1000))}
	opts := NewObject("text_diff", true)
	var scenarios []scenario
	for i := 0; i < 240; i++ {
		a := g.text(60 + g.r.Intn(1500))
		b := g.editText(a)
		if i%3 == 0 {
			// a lot of lines, for diff-match-patch's line mode
			a = strings.Repeat(a+"\n", 1+g.r.Intn(4))
			b = g.editText(strings.Repeat(b+"\n", 1+g.r.Intn(4)))
		}
		scenarios = append(scenarios, scenario{left: a, right: b, options: opts})
	}
	check(t, scenarios)

	// Apply each delta to a changed copy of the original.
	var foreign []scenario
	var mine []any
	for _, s := range scenarios {
		dp := makePatcher(s)
		delta := dp.Diff(s.left, s.right)
		changed := g.editText(s.left.(string))
		foreign = append(foreign, scenario{left: changed, right: s.right, options: opts, foreignDelta: delta})
		got, err := dp.Patch(changed, delta)
		if err != nil {
			got = "<error>"
		}
		mine = append(mine, got)
	}
	jsOut := runJS(t, foreign)
	failed := 0
	for i := range foreign {
		if foreign[i].foreignDelta == nil {
			continue // no change: nothing to apply
		}
		want, ok := jsOut[i].Get("foreign_patched")
		if !ok {
			want = "<error>"
		}
		if mine[i] != want {
			failed++
			if failed <= 2 {
				t.Errorf("fuzzy patch %d: go %q\njs %q", i, mine[i], want)
			}
		}
	}
	if failed > 0 {
		t.Fatalf("%d of %d fuzzy patches differ", failed, len(foreign))
	}
}
