package jsondiffpatch

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"time"
)

// Delta is a change in jsondiffpatch's format: nil for no change, a []any for
// a change to one value ([new], [old, new], [old, 0, 0] for a removal,
// [text diff, 0, 2], ["", index, 3] for an array move), or an *Object for
// changes inside an object or array (array deltas have "_t": "a").
type Delta = any

const (
	arrayMove  = 3
	textDiff   = 2
	defaultMin = 60
)

// PatchError is returned when a delta cannot be applied or reversed.
type PatchError struct{ msg string }

func (e *PatchError) Error() string { return "jsondiffpatch: " + e.msg }

func patchErr(format string, args ...any) error {
	return &PatchError{msg: fmt.Sprintf(format, args...)}
}

// Context is what a PropertyFilter receives besides the property name.
type Context struct {
	// Left and Right are the objects being compared.
	Left, Right any
	// Parent is the context of the enclosing object or array, nil at the top.
	Parent *Context
	// ChildName is this object's property name (string) or index (int) in its
	// parent, nil at the top.
	ChildName any
}

// Options changes how deltas are made. The zero value is jsondiffpatch's
// default: no object hash, move detection on, no text diffs.
type Options struct {
	// ObjectHash returns a key that identifies an object inside an array (for
	// example its "id"), so moved or edited items are matched instead of
	// replaced. Return nil when an item has no key. Keys are compared with
	// JavaScript's === (strings, numbers, booleans by value).
	ObjectHash func(item any, index int) any
	// MatchByPosition, when ObjectHash is nil, matches objects in arrays by
	// position. Nil decides per array, as jsondiffpatch does.
	MatchByPosition *bool
	// NoMoveDetection turns off the detection of items that moved inside arrays.
	NoMoveDetection bool
	// IncludeValueOnMove keeps the moved item's value in move deltas.
	IncludeValueOnMove bool
	// TextDiff makes diff-match-patch text diffs for long strings, like
	// jsondiffpatch/with-text-diffs. The diffs are the same text jsondiffpatch
	// makes, so they can be applied on either side.
	TextDiff bool
	// TextDiffMinLength: strings shorter than this (in UTF-16 units, as
	// JavaScript counts) are replaced whole. 0 means 60.
	TextDiffMinLength int
	// PropertyFilter returns false for object properties to leave out.
	PropertyFilter func(name string, ctx *Context) bool
	// CloneDiffValues copies the values put in a delta, so later changes to the
	// inputs do not change it. CloneFunc replaces the copy function (Clone).
	CloneDiffValues bool
	CloneFunc       func(any) any
	// OmitRemovedValues leaves old values out of the delta (0 in their place).
	// Deltas get smaller but cannot be reversed or unpatched.
	OmitRemovedValues bool
}

// DiffPatcher makes and applies deltas. It holds no state between calls and
// can be used from several goroutines.
type DiffPatcher struct {
	opts Options
}

// New makes a DiffPatcher with these options.
func New(opts Options) *DiffPatcher {
	if opts.TextDiffMinLength <= 0 {
		opts.TextDiffMinLength = defaultMin
	}
	return &DiffPatcher{opts: opts}
}

var defaultPatcher = New(Options{})

// Diff returns the delta that turns left into right, or nil when they are equal.
func Diff(left, right any) Delta { return defaultPatcher.Diff(left, right) }

// Patch applies a delta to left and returns the result. Objects inside left
// are changed in place; arrays may be replaced, so use the returned value.
// Pass Clone(left) to keep the original.
func Patch(left any, delta Delta) (any, error) { return defaultPatcher.Patch(left, delta) }

// Unpatch undoes a delta on right (changing it like Patch does).
func Unpatch(right any, delta Delta) (any, error) { return defaultPatcher.Unpatch(right, delta) }

// Reverse returns the delta that undoes delta.
func Reverse(delta Delta) (Delta, error) { return defaultPatcher.Reverse(delta) }

// missingT stands for JavaScript's undefined: a key that is not there.
type missingT struct{}

func isMissing(v any) bool { _, ok := v.(missingT); return ok }

func isNumber(v any, n float64) bool {
	if _, isBool := v.(bool); isBool {
		return false
	}
	f, ok := number(v)
	return ok && f == n
}

// Diff returns the delta that turns left into right, or nil when they are equal.
func (dp *DiffPatcher) Diff(left, right any) Delta {
	d := dp.diff(left, right, nil, nil)
	if isMissing(d) {
		return nil
	}
	return d
}

func (dp *DiffPatcher) prepare(result []any) []any {
	if dp.opts.OmitRemovedValues && len(result) > 1 && (len(result) == 2 || isNumber(result[2], 0) || isNumber(result[2], arrayMove)) {
		result[0] = 0
	}
	if dp.opts.CloneDiffValues {
		cp := dp.opts.CloneFunc
		if cp == nil {
			cp = Clone
		}
		for i := 0; i < 2 && i < len(result); i++ {
			if k := kindOf(result[i]); k >= kindArray {
				result[i] = cp(result[i])
			}
		}
	}
	return result
}

func (dp *DiffPatcher) diff(left, right any, parent *Context, name any) Delta {
	if !isMissing(left) && !isMissing(right) && strictEqual(left, right) {
		return missingT{}
	}
	if isMissing(left) {
		if isMissing(right) {
			return missingT{}
		}
		return dp.prepare([]any{right})
	}
	if isMissing(right) {
		return dp.prepare([]any{left, 0, 0})
	}
	lk, rk := kindOf(left), kindOf(right)
	lt, rt := typeOf(lk), typeOf(rk)
	if lt != rt || lt == "boolean" || lt == "number" {
		return dp.prepare([]any{left, right})
	}
	if lt == "null" {
		return missingT{}
	}
	if (lk == kindArray) != (rk == kindArray) {
		return dp.prepare([]any{left, right})
	}
	if lk == kindDate || rk == kindDate {
		if lk == kindDate && rk == kindDate && left.(time.Time).Equal(right.(time.Time)) {
			return missingT{}
		}
		return dp.prepare([]any{left, right})
	}
	if lt == "string" {
		l, r := left.(string), right.(string)
		if !dp.opts.TextDiff || jsLength(l) < dp.opts.TextDiffMinLength || jsLength(r) < dp.opts.TextDiffMinLength {
			return dp.prepare([]any{left, right})
		}
		if text, ok := makeTextDiff(l, r); ok {
			return dp.prepare([]any{text, 0, textDiff})
		}
		return dp.prepare([]any{left, right})
	}
	if lk == kindOther || rk == kindOther {
		if reflect.DeepEqual(left, right) {
			return missingT{}
		}
		return dp.prepare([]any{left, right})
	}
	ctx := &Context{Left: left, Right: right, Parent: parent, ChildName: name}
	if lk == kindObject {
		lo, _ := asObject(left)
		ro, _ := asObject(right)
		return dp.diffObjects(lo, ro, ctx)
	}
	la, _ := asSlice(left)
	ra, _ := asSlice(right)
	return dp.diffArrays(la, ra, ctx)
}

type child struct {
	name        any // string for objects, int for arrays
	left, right any
}

func (dp *DiffPatcher) diffObjects(left, right objView, ctx *Context) Delta {
	var children []child
	filter := dp.opts.PropertyFilter
	for _, name := range left.keys() {
		if filter != nil && !filter(name, ctx) {
			continue
		}
		lv, _ := left.get(name)
		rv, ok := right.get(name)
		if !ok {
			rv = missingT{}
		}
		children = append(children, child{name, lv, rv})
	}
	for _, name := range right.keys() {
		if filter != nil && !filter(name, ctx) {
			continue
		}
		if _, ok := left.get(name); !ok {
			rv, _ := right.get(name)
			children = append(children, child{name, missingT{}, rv})
		}
	}
	var result *Object
	for _, c := range children {
		d := dp.diff(c.left, c.right, ctx, c.name)
		if isMissing(d) {
			continue
		}
		if result == nil {
			result = &Object{values: map[string]any{}}
		}
		result.Set(c.name.(string), d)
	}
	if result == nil {
		return missingT{}
	}
	return result
}

type matchContext struct {
	objectHash      func(any, int) any
	matchByPosition *bool
	hash1, hash2    map[int]any
}

func arraysHaveMatchByRef(a1, a2 []any) bool {
	for i1, v1 := range a1 {
		for i2, v2 := range a2 {
			if i1 != i2 && strictEqual(v1, v2) {
				return true
			}
		}
	}
	return false
}

// jsTypeOf is typeof with null as "object".
func jsTypeOf(v any) string {
	k := kindOf(v)
	if k == kindNull {
		return "object"
	}
	return typeOf(k)
}

func matchItems(a1, a2 []any, i1, i2 int, mc *matchContext) bool {
	v1, v2 := a1[i1], a2[i2]
	if strictEqual(v1, v2) {
		return true
	}
	if jsTypeOf(v1) != "object" || jsTypeOf(v2) != "object" {
		return false
	}
	if mc.objectHash == nil {
		return mc.matchByPosition != nil && *mc.matchByPosition && i1 == i2
	}
	h1, ok := mc.hash1[i1]
	if !ok {
		h1 = mc.objectHash(v1, i1)
		mc.hash1[i1] = h1
	}
	if h1 == nil {
		return false
	}
	h2, ok := mc.hash2[i2]
	if !ok {
		h2 = mc.objectHash(v2, i2)
		mc.hash2[i2] = h2
	}
	if h2 == nil {
		return false
	}
	return strictEqual(h1, h2)
}

func (dp *DiffPatcher) diffArrays(a1, a2 []any, ctx *Context) Delta {
	mc := &matchContext{objectHash: dp.opts.ObjectHash, matchByPosition: dp.opts.MatchByPosition, hash1: map[int]any{}, hash2: map[int]any{}}
	len1, len2 := len(a1), len(a2)
	var children []child
	if len1 > 0 && len2 > 0 && mc.objectHash == nil && mc.matchByPosition == nil {
		b := !arraysHaveMatchByRef(a1, a2)
		mc.matchByPosition = &b
	}
	head := 0
	for head < len1 && head < len2 && matchItems(a1, a2, head, head, mc) {
		children = append(children, child{head, a1[head], a2[head]})
		head++
	}
	tail := 0
	for tail+head < len1 && tail+head < len2 && matchItems(a1, a2, len1-1-tail, len2-1-tail, mc) {
		i1, i2 := len1-1-tail, len2-1-tail
		children = append(children, child{i2, a1[i1], a2[i2]})
		tail++
	}
	var result *Object
	newArrayDelta := func() *Object { return NewObject("_t", "a") }
	if head+tail == len1 {
		if len1 != len2 {
			result = newArrayDelta()
			for i := head; i < len2-tail; i++ {
				result.Set(strconv.Itoa(i), dp.prepare([]any{a2[i]}))
			}
		}
		return dp.collectArray(result, children, ctx)
	}
	if head+tail == len2 {
		result = newArrayDelta()
		for i := head; i < len1-tail; i++ {
			result.Set("_"+strconv.Itoa(i), dp.prepare([]any{a1[i], 0, 0}))
		}
		return dp.collectArray(result, children, ctx)
	}
	mc.hash1 = map[int]any{}
	mc.hash2 = map[int]any{}
	trimmed1 := a1[head : len1-tail]
	trimmed2 := a2[head : len2-tail]
	idx1, idx2 := lcs(trimmed1, trimmed2, mc)
	inSeq1 := make(map[int]bool, len(idx1))
	for _, v := range idx1 {
		inSeq1[v] = true
	}
	posInSeq2 := make(map[int]int, len(idx2))
	for i, v := range idx2 {
		posInSeq2[v] = i
	}
	var removed []int
	result = newArrayDelta()
	for i := head; i < len1-tail; i++ {
		if !inSeq1[i-head] {
			result.Set("_"+strconv.Itoa(i), dp.prepare([]any{a1[i], 0, 0}))
			removed = append(removed, i)
		}
	}
	for i := head; i < len2-tail; i++ {
		seqPos, ok := posInSeq2[i-head]
		if !ok {
			isMove := false
			if !dp.opts.NoMoveDetection && len(removed) > 0 {
				for k, index1 := range removed {
					itemValue, _ := result.Get("_" + strconv.Itoa(index1))
					item, _ := itemValue.([]any)
					if len(item) == 3 && matchItems(trimmed1, trimmed2, index1-head, i-head, mc) {
						item[1] = i
						item[2] = arrayMove
						if !dp.opts.IncludeValueOnMove {
							item[0] = ""
						}
						children = append(children, child{i, a1[index1], a2[i]})
						removed = append(removed[:k:k], removed[k+1:]...)
						isMove = true
						break
					}
				}
			}
			if !isMove {
				result.Set(strconv.Itoa(i), dp.prepare([]any{a2[i]}))
			}
		} else {
			i1 := idx1[seqPos] + head
			i2 := idx2[seqPos] + head
			children = append(children, child{i2, a1[i1], a2[i2]})
		}
	}
	return dp.collectArray(result, children, ctx)
}

func (dp *DiffPatcher) collectArray(result *Object, children []child, ctx *Context) Delta {
	for _, c := range children {
		d := dp.diff(c.left, c.right, ctx, c.name)
		if isMissing(d) {
			continue
		}
		if result == nil {
			result = &Object{values: map[string]any{}}
		}
		result.Set(strconv.Itoa(c.name.(int)), d)
	}
	if result == nil {
		return missingT{}
	}
	result.Set("_t", "a")
	return result
}

// ---------------------------------------------------------------- patch

// Patch applies a delta to left and returns the result. Objects inside left
// are changed in place; arrays may be replaced, so use the returned value.
func (dp *DiffPatcher) Patch(left any, delta Delta) (any, error) {
	if delta == nil {
		return left, nil
	}
	r, err := dp.patch(left, delta)
	if err != nil {
		return nil, err
	}
	if isMissing(r) {
		return nil, nil
	}
	return r, nil
}

// Unpatch undoes a delta on right (changing it like Patch does).
func (dp *DiffPatcher) Unpatch(right any, delta Delta) (any, error) {
	rev, err := dp.Reverse(delta)
	if err != nil {
		return nil, err
	}
	return dp.Patch(right, rev)
}

func (dp *DiffPatcher) patch(left any, delta Delta) (any, error) {
	if delta == nil || isMissing(delta) {
		return left, nil
	}
	if d, ok := delta.([]any); ok {
		switch {
		case len(d) == 1:
			return d[0], nil
		case len(d) == 2:
			return d[1], nil
		case len(d) == 3 && isNumber(d[2], 0):
			return missingT{}, nil
		case len(d) == 3 && isNumber(d[2], textDiff):
			text, ok := left.(string)
			if !ok {
				return nil, patchErr("a text diff can only be applied to a string")
			}
			p, ok := d[0].(string)
			if !ok {
				return nil, patchErr("invalid text diff")
			}
			return applyTextDiff(text, p)
		}
		return nil, patchErr("cannot apply delta %v", d)
	}
	obj, ok := asObject(delta)
	if !ok {
		return nil, patchErr("invalid delta of type %T", delta)
	}
	if t, ok := obj.get("_t"); ok {
		if t == "a" {
			return dp.patchArray(left, obj)
		}
		if truthy(t) {
			return nil, patchErr("unknown delta type %v", t)
		}
	}
	return dp.patchObject(left, obj)
}

func (dp *DiffPatcher) patchObject(left any, delta objView) (any, error) {
	target, isObj := asObject(left)
	type result struct {
		name  string
		value any
	}
	var results []result
	for _, name := range delta.keys() {
		if name == "__proto__" {
			continue
		}
		lv := any(missingT{})
		if isObj {
			if v, ok := target.get(name); ok {
				lv = v
			}
		}
		d, _ := delta.get(name)
		v, err := dp.patch(lv, d)
		if err != nil {
			return nil, err
		}
		results = append(results, result{name, v})
	}
	if len(results) == 0 || !isObj {
		return left, nil
	}
	for _, r := range results {
		if isMissing(r.value) {
			target.del(r.name)
			continue
		}
		if cur, ok := target.get(r.name); !ok || !strictEqual(cur, r.value) {
			target.set(r.name, r.value)
		}
	}
	return left, nil
}

func arrayIndex(key string) (int, error) {
	n, err := strconv.Atoi(key)
	if err != nil || n < 0 {
		return 0, patchErr("invalid array index %q", key)
	}
	return n, nil
}

type indexed struct {
	index int
	value any
}

func (dp *DiffPatcher) patchArray(left any, delta objView) (any, error) {
	array, ok := asSlice(left)
	if !ok {
		return nil, patchErr("an array delta can only be applied to an array")
	}
	var toRemove []int
	var toInsert, toModify []indexed
	for _, key := range delta.keys() {
		if key == "_t" {
			continue
		}
		item, _ := delta.get(key)
		leaf, isLeaf := item.([]any)
		if key[0] == '_' {
			if isLeaf && len(leaf) == 3 && (isNumber(leaf[2], 0) || isNumber(leaf[2], arrayMove)) {
				i, err := arrayIndex(key[1:])
				if err != nil {
					return nil, err
				}
				toRemove = append(toRemove, i)
				continue
			}
			var kind any
			if isLeaf && len(leaf) > 2 {
				kind = leaf[2]
			}
			return nil, patchErr("only removal or move can be applied at original array indices, invalid diff type: %v", kind)
		}
		i, err := arrayIndex(key)
		if err != nil {
			return nil, err
		}
		if isLeaf && len(leaf) == 1 {
			toInsert = append(toInsert, indexed{i, leaf[0]})
		} else {
			toModify = append(toModify, indexed{i, item})
		}
	}
	sortInts(toRemove)
	for k := len(toRemove) - 1; k >= 0; k-- {
		i := toRemove[k]
		itemValue, _ := delta.get("_" + strconv.Itoa(i))
		item, _ := itemValue.([]any)
		var removedValue any = missingT{}
		if i < len(array) {
			removedValue = array[i]
			array = append(array[:i:i], array[i+1:]...)
		}
		if len(item) == 3 && isNumber(item[2], arrayMove) {
			to, ok := number(item[1])
			if !ok {
				return nil, patchErr("invalid move target %v", item[1])
			}
			toInsert = append(toInsert, indexed{int(to), removedValue})
		}
	}
	sortIndexed(toInsert)
	for _, ins := range toInsert {
		v := ins.value
		if isMissing(v) {
			v = nil
		}
		i := ins.index
		if i > len(array) {
			i = len(array)
		}
		if i < 0 {
			i = 0
		}
		array = append(array, nil)
		copy(array[i+1:], array[i:])
		array[i] = v
	}
	for _, mod := range toModify {
		var cur any = missingT{}
		if mod.index < len(array) {
			cur = array[mod.index]
		}
		v, err := dp.patch(cur, mod.value)
		if err != nil {
			return nil, err
		}
		for len(array) <= mod.index {
			array = append(array, nil)
		}
		if isMissing(v) {
			v = nil
		}
		array[mod.index] = v
	}
	return array, nil
}

// ---------------------------------------------------------------- reverse

// Reverse returns the delta that undoes delta.
func (dp *DiffPatcher) Reverse(delta Delta) (Delta, error) {
	if delta == nil {
		return nil, nil
	}
	r, err := dp.reverse(delta, "")
	if err != nil {
		return nil, err
	}
	if isMissing(r) {
		return nil, nil
	}
	return r, nil
}

func (dp *DiffPatcher) reverse(delta Delta, childName string) (Delta, error) {
	if delta == nil || isMissing(delta) {
		return missingT{}, nil
	}
	if d, ok := delta.([]any); ok {
		switch {
		case len(d) == 1:
			return []any{d[0], 0, 0}, nil
		case len(d) == 2:
			return []any{d[1], d[0]}, nil
		case len(d) == 3 && isNumber(d[2], 0):
			return []any{d[0]}, nil
		case len(d) == 3 && isNumber(d[2], textDiff):
			p, ok := d[0].(string)
			if !ok {
				return nil, patchErr("invalid text diff")
			}
			return []any{reverseTextDelta(p), 0, textDiff}, nil
		case len(d) == 3 && isNumber(d[2], arrayMove) && len(childName) > 1:
			i, err := arrayIndex(childName[1:])
			if err != nil {
				return nil, err
			}
			return []any{d[0], i, arrayMove}, nil
		}
		return nil, patchErr("cannot reverse delta %v", d)
	}
	obj, ok := asObject(delta)
	if !ok {
		return nil, patchErr("invalid delta of type %T", delta)
	}
	if t, _ := obj.get("_t"); t == "a" {
		return dp.reverseArray(obj)
	}
	result := &Object{values: map[string]any{}}
	for _, name := range obj.keys() {
		if name == "__proto__" {
			continue
		}
		d, _ := obj.get(name)
		r, err := dp.reverse(d, "")
		if err != nil {
			return nil, err
		}
		if !isMissing(r) {
			result.Set(name, r)
		}
	}
	return result, nil
}

func (dp *DiffPatcher) reverseArray(delta objView) (Delta, error) {
	result := NewObject("_t", "a")
	for _, name := range delta.keys() {
		if name == "_t" {
			continue
		}
		item, _ := delta.get(name)
		leaf, isLeaf := item.([]any)
		var newName string
		var c any
		if isLeaf && len(leaf) == 3 && isNumber(leaf[2], arrayMove) {
			if name[0] != '_' {
				return nil, patchErr("a move must be at an original index, not %q", name)
			}
			to, ok := number(leaf[1])
			if !ok {
				return nil, patchErr("invalid move target %v", leaf[1])
			}
			from, err := arrayIndex(name[1:])
			if err != nil {
				return nil, err
			}
			newName = "_" + strconv.Itoa(int(to))
			c = []any{leaf[0], from, arrayMove}
		} else {
			r, err := dp.reverse(item, name)
			if err != nil {
				return nil, err
			}
			c = r
			n, err := reverseArrayDeltaIndex(delta, name, c)
			if err != nil {
				return nil, err
			}
			newName = n
		}
		result.Set(newName, c)
	}
	return result, nil
}

// reverseArrayDeltaIndex says where an item of the new array was in the old
// one. jsondiffpatch adjusts the index while walking the delta and can get it
// wrong when several items were inserted before it (its unpatch then fails);
// this computes it directly: items that were not inserted or moved keep their
// order, so the k-th of them in the new array is the k-th old item that was not
// removed or moved away.
func reverseArrayDeltaIndex(delta objView, index string, itemDelta any) (string, error) {
	if index[0] == '_' {
		i, err := arrayIndex(index[1:])
		return strconv.Itoa(i), err
	}
	if leaf, ok := itemDelta.([]any); ok && len(leaf) > 2 && isNumber(leaf[2], 0) {
		return "_" + index, nil
	}
	newIndex, err := arrayIndex(index)
	if err != nil {
		return "", err
	}
	removed := map[int]bool{}
	targets := map[int]bool{}
	for _, key := range delta.keys() {
		if key == "_t" {
			continue
		}
		v, _ := delta.get(key)
		item, ok := v.([]any)
		if !ok {
			continue
		}
		if key[0] == '_' {
			k, err := arrayIndex(key[1:])
			if err != nil {
				return "", err
			}
			if len(item) > 2 && (isNumber(item[2], 0) || isNumber(item[2], arrayMove)) {
				removed[k] = true
			}
			if len(item) > 2 && isNumber(item[2], arrayMove) {
				to, _ := number(item[1])
				if int(to) == newIndex {
					return strconv.Itoa(k), nil
				}
				targets[int(to)] = true
			}
		} else if len(item) == 1 {
			k, err := arrayIndex(key)
			if err != nil {
				return "", err
			}
			targets[k] = true
		}
	}
	remaining := newIndex
	for t := range targets {
		if t < newIndex {
			remaining--
		}
	}
	for old := 0; ; old++ {
		if !removed[old] {
			if remaining == 0 {
				return strconv.Itoa(old), nil
			}
			remaining--
		}
		if old > newIndex+len(removed)+1 {
			return "", errors.New("jsondiffpatch: cannot reverse array delta")
		}
	}
}
